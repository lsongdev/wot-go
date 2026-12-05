package api_test

import (
	"bufio"
	"context"
	"crypto/x509"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	wot "github.com/lsongdev/wot-go"
	"github.com/lsongdev/wot-go/api"
	"github.com/lsongdev/wot-go/td"
)

func TestLiveDeviceStream(t *testing.T) {
	const id = "urn:fixture:live"
	up := httptest.NewUnstartedServer(nil)
	base := "https://" + up.Listener.Addr().String() + "/thing"
	d := td.New("Live fixture")
	_ = d.Set("id", id)
	_ = d.Set("security", "token")
	_ = d.Set("securityDefinitions", map[string]any{"token": map[string]string{"scheme": "bearer"}})
	e, err := wot.NewExposer(base, d)
	if err != nil {
		t.Fatal(err)
	}
	p := make(td.Object)
	_ = p.Set("type", "boolean")
	if err := e.AddProperty("on", p, func(context.Context) (any, error) { return false, nil }, nil); err != nil {
		t.Fatal(err)
	}
	if err := e.EnableObservation("on"); err != nil {
		t.Fatal(err)
	}
	a := make(td.Object)
	_ = a.Set("data", map[string]string{"type": "string"})
	if err := e.AddEvent("button", a); err != nil {
		t.Fatal(err)
	}
	h, err := e.Handler(func(r *http.Request) error {
		if r.Header.Get("Authorization") != "Bearer "+deviceToken {
			return errors.New("bad credential")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	up.Config.Handler = h
	up.StartTLS()
	defer up.Close()
	roots := x509.NewCertPool()
	roots.AddCert(up.Certificate())
	panel, err := api.New(panelToken, []api.Source{{ID: id, URL: base, Bearer: deviceToken, Roots: roots}})
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(panel)
	defer server.Close()
	desc, err := e.Description()
	if err != nil {
		t.Fatal(err)
	}
	path := "/things/" + url.PathEscape(id)
	request(t, server, "PUT", path, panelToken, desc, nil, 201)
	request(t, server, "GET", "/api"+path+"/live", "", nil, nil, 401)
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "GET", server.URL+"/api"+path+"/live", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+panelToken)
	res, err := server.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		t.Fatalf("live: %d", res.StatusCode)
	}
	scanner := bufio.NewScanner(res.Body)
	next := func() map[string]any {
		t.Helper()
		for scanner.Scan() {
			line := scanner.Text()
			if !strings.HasPrefix(line, "data: ") {
				continue
			}
			var m map[string]any
			if err := json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &m); err != nil {
				t.Fatal(err)
			}
			return m
		}
		t.Fatalf("stream ended: %v", scanner.Err())
		return nil
	}
	for i := 0; i < 2; i++ {
		if m := next(); m["status"] != "connected" {
			t.Fatalf("connection: %v", m)
		}
	}
	if err := e.PublishProperty("on", true); err != nil {
		t.Fatal(err)
	}
	if err := e.EmitEvent("button", "single"); err != nil {
		t.Fatal(err)
	}
	got := map[string]any{}
	for i := 0; i < 2; i++ {
		m := next()
		if m["status"] != "value" {
			t.Fatalf("notification: %v", m)
		}
		got[m["name"].(string)] = m["value"]
	}
	if got["on"] != true || got["button"] != "single" {
		t.Fatalf("values: %v", got)
	}
	// HTTP reads must not be blocked by live subscriptions.
	request(t, server, "GET", "/api"+path+"/properties/on", panelToken, nil, nil, 200)
	// Revocation terminates the stream rather than silently continuing.
	request(t, server, "DELETE", path, panelToken, nil, nil, 204)
	if err := e.EmitEvent("button", "after removal"); err != nil {
		t.Fatal(err)
	}
	if m := next(); m["status"] != "changed" {
		t.Fatalf("revocation: %v", m)
	}
}
