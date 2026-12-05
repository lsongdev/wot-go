package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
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

func TestPrivateHTTP(t *testing.T) {
	const addr = "192.168.2.150:18080"
	c := config{Listen: addr, TokenEnv: "WOT_PANEL_TEST_TOKEN"}
	t.Setenv(c.TokenEnv, "synthetic-operator")
	if _, err := c.handler(""); err == nil {
		t.Fatal("enabled private HTTP without opt-in")
	}
	c.AllowPrivateHTTP = true
	t.Setenv(c.TokenEnv, "")
	if _, err := c.handler(""); err == nil {
		t.Fatal("enabled private HTTP without a management token")
	}
	t.Setenv(c.TokenEnv, "synthetic-operator")
	for _, addr := range []string{"0.0.0.0:18080", "[::]:18080", "[fd00::1]:18080", "100.64.0.1:18080", "8.8.8.8:18080", "192.168.2.150:0", "localhost:18080"} {
		bad := c
		bad.Listen = addr
		if _, err := bad.handler(""); err == nil {
			t.Errorf("accepted %s", addr)
		}
	}
	handler, err := c.handler("")
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name, path, host, origin, authorization string
		want                                    int
	}{
		{name: "panel", path: "/", host: addr, want: 200},
		{name: "asset", path: "/panel.js", host: addr, want: 200},
		{name: "registry", path: "/things", host: addr, origin: "http://" + addr, authorization: "Bearer synthetic-operator", want: 200},
		{name: "anonymous", path: "/things", host: addr, want: 401},
		{name: "wrong bearer", path: "/things", host: addr, authorization: "Bearer incorrect", want: 401},
		{name: "wrong host", path: "/things", host: "wrong.invalid", authorization: "Bearer synthetic-operator", want: 403},
		{name: "wrong port", path: "/things", host: addr, origin: "http://192.168.2.150:18081", authorization: "Bearer synthetic-operator", want: 403},
		{name: "wrong scheme", path: "/things", host: addr, origin: "https://" + addr, authorization: "Bearer synthetic-operator", want: 403},
	} {
		t.Run(test.name, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodGet, "http://"+test.host+test.path, nil)
			r.Header.Set("Origin", test.origin)
			r.Header.Set("Authorization", test.authorization)
			r.Header.Set("X-Forwarded-Host", addr)
			r.Header.Set("X-Forwarded-Proto", "https")
			w := httptest.NewRecorder()
			handler.ServeHTTP(w, r)
			if w.Code != test.want {
				t.Fatalf("got %d, want %d", w.Code, test.want)
			}
			if test.name == "registry" && w.Body.String() != "[]" {
				t.Fatalf("expected empty registry, got %q", w.Body.String())
			}
		})
	}
}
