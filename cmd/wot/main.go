// Command wot runs the WoT registry and management panel.
package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/netip"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/lsongdev/wot-go/api"
	"github.com/lsongdev/wot-go/web"
)

type config struct {
	Listen   string    `json:"listen"`
	TokenEnv string    `json:"token_env"`
	Sources  []source  `json:"sources"`
	TLS      *tlsFiles `json:"tls"`
}

type source struct {
	ID       string `json:"id"`
	URL      string `json:"url"`
	IP       string `json:"ip"`
	TokenEnv string `json:"token_env"`
	CAFile   string `json:"ca_file"`
}

func loadConfig(filename string) (config, error) {
	c := config{Listen: "127.0.0.1:8080", TokenEnv: "WOT_PANEL_TOKEN"}
	if filename == "" {
		return c, nil
	}
	file, err := os.Open(filename)
	if err != nil {
		return c, err
	}
	defer file.Close()
	dec := json.NewDecoder(io.LimitReader(file, 64<<10+1))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&c); err != nil {
		return c, err
	}
	if dec.Decode(new(any)) != io.EOF || dec.InputOffset() > 64<<10 {
		return c, errors.New("expected a single configuration object of at most 64 KiB")
	}
	return c, nil
}

type tlsFiles struct {
	CertFile string `json:"cert_file"`
	KeyFile  string `json:"key_file"`
}

func (c config) endpoint() (netip.AddrPort, error) {
	addr, err := netip.ParseAddrPort(c.Listen)
	if err != nil || addr.Port() == 0 || addr.Addr().Zone() != "" || addr.Addr().Is4In6() {
		return netip.AddrPort{}, errors.New("listen requires a literal IP and a fixed port")
	}
	if !addr.Addr().IsLoopback() && (c.TLS == nil || !addr.Addr().IsPrivate()) {
		return netip.AddrPort{}, errors.New("listen requires loopback or an explicit private IP with HTTPS")
	}
	return addr, nil
}

func (c config) handler(dir string) (http.Handler, error) {
	addr, err := c.endpoint()
	if err != nil {
		return nil, err
	}
	token := os.Getenv(c.TokenEnv)
	if c.TLS != nil && token == "" {
		return nil, errors.New("HTTPS requires a management token")
	}
	host := c.Listen
	if c.TLS != nil {
		host = addr.String()
		if addr.Port() == 443 {
			host = strings.TrimSuffix(host, ":443")
		}
	}
	var sources []api.Source
	for i, entry := range c.Sources {
		conf := api.Source{ID: entry.ID, URL: entry.URL, IP: entry.IP}
		if entry.TokenEnv != "" {
			conf.Bearer = os.Getenv(entry.TokenEnv)
			if conf.Bearer == "" {
				return nil, fmt.Errorf("source %d: token environment variable is empty", i)
			}
		}
		if entry.CAFile != "" {
			ca := entry.CAFile
			if !filepath.IsAbs(ca) {
				ca = filepath.Join(dir, ca)
			}
			pem, err := os.ReadFile(ca)
			if err != nil {
				return nil, fmt.Errorf("source %d: read CA: %w", i, err)
			}
			conf.Roots = x509.NewCertPool()
			if !conf.Roots.AppendCertsFromPEM(pem) {
				return nil, fmt.Errorf("source %d: CA file has no certificates", i)
			}
		}
		sources = append(sources, conf)
	}
	registry, err := api.New(token, sources)
	if err != nil {
		return nil, err
	}
	panel := web.Handler(registry)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Literal configured Host prevents loopback DNS rebinding.
		if !strings.EqualFold(r.Host, host) || (c.TLS != nil && r.TLS == nil) {
			http.Error(w, "Unexpected Host.", http.StatusForbidden)
			return
		}
		panel.ServeHTTP(w, r)
	}), nil
}

func (c config) tlsConfig(dir string) (*tls.Config, error) {
	if c.TLS == nil {
		return nil, nil
	}
	addr, err := c.endpoint()
	if err != nil {
		return nil, err
	}
	resolve := func(p string) string {
		if filepath.IsAbs(p) {
			return p
		}
		return filepath.Join(dir, p)
	}
	if c.TLS.CertFile == "" || c.TLS.KeyFile == "" {
		return nil, errors.New("HTTPS requires both cert_file and key_file")
	}
	cert, err := tls.LoadX509KeyPair(resolve(c.TLS.CertFile), resolve(c.TLS.KeyFile))
	if err != nil {
		return nil, fmt.Errorf("load HTTPS key pair: %w", err)
	}
	leaf, err := x509.ParseCertificate(cert.Certificate[0])
	if err != nil {
		return nil, err
	}
	if err := leaf.VerifyHostname(addr.Addr().String()); err != nil {
		return nil, fmt.Errorf("HTTPS certificate must contain the listen IP as an IP SAN: %w", err)
	}
	now := time.Now()
	if now.Before(leaf.NotBefore) || now.After(leaf.NotAfter) {
		return nil, errors.New("HTTPS certificate is outside its validity period")
	}
	return &tls.Config{MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{cert}}, nil
}

func serve(srv *http.Server, listener net.Listener) error {
	if srv.TLSConfig != nil {
		return srv.ServeTLS(listener, "", "")
	}
	return srv.Serve(listener)
}

func run(filename string) error {
	c, err := loadConfig(filename)
	if err != nil {
		return err
	}
	dir := filepath.Dir(filename)
	handler, err := c.handler(dir)
	if err != nil {
		return err
	}
	tlsConfig, err := c.tlsConfig(dir)
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	srv := &http.Server{Addr: c.Listen, Handler: handler, TLSConfig: tlsConfig, ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout: 12 * time.Second, WriteTimeout: 15 * time.Second, IdleTimeout: 45 * time.Second,
		BaseContext: func(net.Listener) context.Context { return ctx },
	}
	listener, err := net.Listen("tcp", c.Listen)
	if err != nil {
		return err
	}
	scheme := "http"
	if tlsConfig != nil {
		scheme = "https"
	}
	log.Printf("WoT panel: %s://%s", scheme, c.Listen)
	stopServer := context.AfterFunc(ctx, func() { _ = srv.Close() })
	defer stopServer()
	if err := serve(srv, listener); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

func main() {
	filename := flag.String("config", "", "optional registry JSON configuration")
	flag.Parse()
	if err := run(*filename); err != nil {
		log.Fatal(err)
	}
}
