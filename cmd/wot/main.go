// Command wot runs the WoT registry and management panel.
package main

import (
	"context"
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
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/lsongdev/wot-go/api"
	"github.com/lsongdev/wot-go/web"
)

type config struct {
	Listen           string   `json:"listen"`
	TokenEnv         string   `json:"token_env"`
	Sources          []source `json:"sources"`
	Gateways         []source `json:"gateways"`
	AllowPrivateHTTP bool     `json:"allow_private_http"`
}

type source struct {
	Name     string `json:"name"`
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

func (c config) handler(dir string) (http.Handler, error) {
	h, _, err := c.build(dir)
	return h, err
}

func (c config) build(dir string) (http.Handler, *api.Server, error) {
	host, p, err := net.SplitHostPort(c.Listen)
	ip, ipErr := netip.ParseAddr(host)
	n, portErr := strconv.Atoi(p)
	if err != nil || ipErr != nil || portErr != nil || n < 1 || n > 65535 {
		return nil, nil, errors.New("listen requires a literal IP and a fixed port")
	}
	token := os.Getenv(c.TokenEnv)
	hostHeader := c.Listen
	if !ip.IsLoopback() {
		if !c.AllowPrivateHTTP || !ip.Is4() || !ip.IsPrivate() || p != strconv.Itoa(n) {
			return nil, nil, errors.New("listen requires loopback or an explicit RFC1918 IPv4 address with allow_private_http")
		}
		if token == "" {
			return nil, nil, errors.New("private HTTP requires a management token")
		}
		if n == 80 {
			hostHeader = host
		}
	}
	var sources []api.Source
	var gateways []api.GatewaySource
	for i, entry := range append(append([]source(nil), c.Sources...), c.Gateways...) {
		conf := api.Source{ID: entry.ID, URL: entry.URL, IP: entry.IP}
		if entry.TokenEnv != "" {
			conf.Bearer = os.Getenv(entry.TokenEnv)
			if conf.Bearer == "" {
				return nil, nil, fmt.Errorf("source %d: token environment variable is empty", i)
			}
		}
		if entry.CAFile != "" {
			ca := entry.CAFile
			if !filepath.IsAbs(ca) {
				ca = filepath.Join(dir, ca)
			}
			pem, err := os.ReadFile(ca)
			if err != nil {
				return nil, nil, fmt.Errorf("source %d: read CA: %w", i, err)
			}
			conf.Roots = x509.NewCertPool()
			if !conf.Roots.AppendCertsFromPEM(pem) {
				return nil, nil, fmt.Errorf("source %d: CA file has no certificates", i)
			}
		}
		if i < len(c.Sources) {
			sources = append(sources, conf)
		} else {
			gateways = append(gateways, api.GatewaySource{Name: entry.Name, Source: conf})
		}
	}
	registry, err := api.NewWithGateways(token, sources, gateways)
	if err != nil {
		return nil, nil, err
	}
	panel := web.Handler(registry)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Literal configured Host prevents DNS rebinding.
		if !strings.EqualFold(r.Host, hostHeader) {
			http.Error(w, "Unexpected Host.", http.StatusForbidden)
			return
		}
		panel.ServeHTTP(w, r)
	}), registry, nil
}

func run(filename string) error {
	c, err := loadConfig(filename)
	if err != nil {
		return err
	}
	handler, registry, err := c.build(filepath.Dir(filename))
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	srv := &http.Server{Addr: c.Listen, Handler: handler, ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout: 12 * time.Second, WriteTimeout: 15 * time.Second, IdleTimeout: 45 * time.Second,
		BaseContext: func(net.Listener) context.Context { return ctx },
	}
	listener, err := net.Listen("tcp", c.Listen)
	if err != nil {
		return err
	}
	log.Printf("WoT panel: http://%s", c.Listen)
	syncDone := make(chan struct{})
	go func() {
		defer close(syncDone)
		registry.RunGatewaySync(ctx, 30*time.Second)
	}()
	defer func() { stop(); <-syncDone }()
	stopServer := context.AfterFunc(ctx, func() { _ = srv.Close() })
	defer stopServer()
	if err := srv.Serve(listener); !errors.Is(err, http.ErrServerClosed) {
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
