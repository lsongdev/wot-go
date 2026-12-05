package main

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestLoopbackHost(t *testing.T) {
	c, err := loadConfig("")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv(c.TokenEnv, "")
	handler, err := c.handler("")
	if err != nil {
		t.Fatal(err)
	}
	for host, status := range map[string]int{c.Listen: 200, "unexpected.invalid:8080": 403} {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "http://"+host+"/", nil))
		if rec.Code != status {
			t.Errorf("Host %s: got %d, want %d", host, rec.Code, status)
		}
	}
	c.Listen = "0.0.0.0:8080"
	if _, err := c.handler(""); err == nil {
		t.Fatal("configured a non-loopback listener")
	}
}

func TestPrivateHTTPS(t *testing.T) {
	dir := t.TempDir()
	c := config{
		Listen: "192.168.2.150:18080", TokenEnv: "WOT_PANEL_TEST_TOKEN",
		TLS: &tlsFiles{CertFile: "cert.pem", KeyFile: "key.pem"},
	}
	t.Setenv(c.TokenEnv, "")
	if _, err := c.handler(dir); err == nil {
		t.Fatal("enabled HTTPS without a management token")
	}
	cert := writeTestPair(t, dir)
	mismatch := c
	mismatch.Listen = "192.168.2.151:18080"
	if _, err := mismatch.tlsConfig(dir); err == nil {
		t.Fatal("accepted a certificate for another IP")
	}
	for _, address := range []string{"0.0.0.0:18080", "[::]:18080", "8.8.8.8:18080", "localhost:18080"} {
		bad := c
		bad.Listen = address
		if _, err := bad.endpoint(); err == nil {
			t.Errorf("accepted unsupported listener %s", address)
		}
	}
	clear := c
	clear.TLS = nil
	if _, err := clear.handler(dir); err == nil {
		t.Fatal("enabled cleartext on a private IP")
	}

	t.Setenv(c.TokenEnv, "synthetic-panel-https-token")
	handler, err := c.handler(dir)
	if err != nil {
		t.Fatal(err)
	}
	tlsConfig, err := c.tlsConfig(dir)
	if err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: handler, TLSConfig: tlsConfig}
	done := make(chan error, 1)
	go func() { done <- serve(srv, listener) }()
	t.Cleanup(func() {
		_ = srv.Close()
		if err := <-done; err != http.ErrServerClosed {
			t.Errorf("serve: %v", err)
		}
	})
	roots := x509.NewCertPool()
	roots.AppendCertsFromPEM(cert)
	client := &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{
		TLSClientConfig: &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12},
		DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, network, listener.Addr().String())
		},
	}}

	origin := "https://" + c.Listen
	for _, test := range []struct {
		name, url, host, origin string
		token                   bool
		want                    int
	}{
		{name: "panel", url: origin + "/", want: 200},
		{name: "registry", url: origin + "/things", origin: origin, token: true, want: 200},
		{name: "no token", url: origin + "/things", want: 401},
		{name: "unexpected host", url: origin + "/things", host: "unexpected.invalid", token: true, want: 403},
		{name: "unexpected origin", url: origin + "/things", origin: "https://unexpected.invalid", token: true, want: 403},
		{name: "wrong scheme", url: origin + "/things", origin: "http://" + c.Listen, token: true, want: 403},
		{name: "plaintext", url: "http://" + c.Listen + "/", want: 400},
	} {
		t.Run(test.name, func(t *testing.T) {
			req, err := http.NewRequest(http.MethodGet, test.url, nil)
			if err != nil {
				t.Fatal(err)
			}
			if test.host != "" {
				req.Host = test.host
			}
			if test.origin != "" {
				req.Header.Set("Origin", test.origin)
			}
			if test.token {
				req.Header.Set("Authorization", "Bearer synthetic-panel-https-token")
			}
			req.Header.Set("X-Forwarded-Proto", "https")
			req.Header.Set("X-Forwarded-Host", c.Listen)
			resp, err := client.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer resp.Body.Close()
			if resp.StatusCode != test.want {
				t.Fatalf("got %d, want %d", resp.StatusCode, test.want)
			}
			if test.name == "registry" {
				data, err := io.ReadAll(resp.Body)
				if err != nil || string(data) != "[]" {
					t.Fatalf("registry = %q, err = %v", data, err)
				}
			}
		})
	}
}

func writeTestPair(t *testing.T, dir string) []byte {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	leaf := &x509.Certificate{
		SerialNumber: big.NewInt(1), NotBefore: now.Add(-time.Hour), NotAfter: now.Add(time.Hour),
		IPAddresses: []net.IP{net.IPv4(192, 168, 2, 150)},
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	certDER, err := x509.CreateCertificate(rand.Reader, leaf, leaf, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	cert := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: certDER})
	if err := os.WriteFile(filepath.Join(dir, "cert.pem"), cert, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "key.pem"), pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER}), 0600); err != nil {
		t.Fatal(err)
	}
	return cert
}
