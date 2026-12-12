package api

import (
	"context"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestGatewaySync(t *testing.T) {
	const management = "fixture-management"
	t.Run("distinct tokens", func(t *testing.T) {
		testGatewaySync(t, management, "fixture-gateway")
	})
	t.Run("shared token", func(t *testing.T) {
		testGatewaySync(t, management, management)
	})
}

func testGatewaySync(t *testing.T, management, credential string) {
	t.Helper()
	const id = "urn:fixture:light"
	var collection string
	var skipped string
	upstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+credential {
			w.WriteHeader(401)
			return
		}
		if r.URL.Path == "/things" {
			w.Header().Set("Content-Type", "application/ld+json")
			w.Header().Set("X-WoT-Skipped", skipped)
			fmt.Fprint(w, collection)
			return
		}
		if r.URL.Path == "/things/light/properties/on" {
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, "true")
			return
		}
		w.WriteHeader(404)
	}))
	defer upstream.Close()
	roots := x509.NewCertPool()
	roots.AddCert(upstream.Certificate())
	s, err := NewWithGateways(management, nil, []GatewaySource{{Name: "zigbee", Source: Source{URL: upstream.URL + "/things", Bearer: credential, Roots: roots}}})
	if err != nil {
		t.Fatal(err)
	}
	call := func(method, path, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("Authorization", "Bearer "+management)
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		return w
	}
	unauthorized := httptest.NewRecorder()
	s.ServeHTTP(unauthorized, httptest.NewRequest("GET", "/things", nil))
	if unauthorized.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated directory request: got %d, want 401", unauthorized.Code)
	}
	desc := fmt.Sprintf(`{"@context":"https://www.w3.org/2022/wot/td/v1.1","title":"Light","id":%q,"security":"token","securityDefinitions":{"token":{"scheme":"bearer","in":"header"}},"links":[{"rel":"self","href":%q}],"properties":{"on":{"type":"boolean","forms":[{"href":%q}]}}}`, id, upstream.URL+"/things/light", upstream.URL+"/things/light/properties/on")
	collection = "[" + desc + "]"
	path := "/api/gateways/zigbee/sync"
	if w := call("POST", path, ""); w.Code != 200 {
		t.Fatalf("sync: %d %s", w.Code, w.Body)
	}
	var sources map[string]string
	if w := call("GET", "/api/sources", ""); w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &sources) != nil || sources[id] != upstream.URL {
		t.Fatalf("sources: %d %s", w.Code, w.Body)
	}
	if w := call("GET", "/api/things/"+id+"/properties/on", ""); w.Code != 200 || !strings.Contains(w.Body.String(), "true") {
		t.Fatalf("interaction: %d %s", w.Code, w.Body)
	}
	if w := call("DELETE", "/things/"+id, ""); w.Code != 409 {
		t.Fatal("gateway-owned record manually deleted")
	}
	// Reject an out-of-scope returned document URL without losing old data.
	collection = "[" + strings.Replace(desc, upstream.URL+"/things/light", "https://example.org/other", 1) + "]"
	if w := call("POST", path, ""); w.Code != 502 {
		t.Fatalf("cross-origin self link: %d", w.Code)
	}
	collection, skipped = "[]", "1"
	if w := call("POST", path, ""); w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	if w := call("GET", "/things/"+id, ""); w.Code != 200 {
		t.Fatal("partial collection removed registered Thing")
	}
	skipped = "0"
	if w := call("POST", path, ""); w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	if w := call("GET", "/things/"+id, ""); w.Code != 404 {
		t.Fatal("complete collection did not remove missing Thing")
	}
}

func TestAutomaticGatewaySync(t *testing.T) {
	var phase atomic.Int32
	upstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if phase.Load() == 1 {
			http.Error(w, "unavailable", http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "application/ld+json")
		if phase.Load() == 2 {
			fmt.Fprint(w, "[]")
			return
		}
		base := "https://" + r.Host + "/things/sensor"
		fmt.Fprintf(w, `[{"@context":"https://www.w3.org/2022/wot/td/v1.1","title":"Sensor","id":"urn:test:sensor","security":"public","securityDefinitions":{"public":{"scheme":"nosec"}},"links":[{"rel":"self","href":%q}]}]`, base)
	}))
	defer upstream.Close()
	roots := x509.NewCertPool()
	roots.AddCert(upstream.Certificate())
	s, err := NewWithGateways("fixture", nil, []GatewaySource{{Name: "test", Source: Source{URL: upstream.URL + "/things", Roots: roots}}})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); s.RunGatewaySync(ctx, 20*time.Millisecond) }()
	defer func() { cancel(); <-done }()
	wait := func(count int, failed bool) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			s.mu.RLock()
			g := s.gateways["test"]
			ok := len(s.owners) == count && (g.lastError != "") == failed && g.lastSync != ""
			s.mu.RUnlock()
			if ok {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatalf("sync state not reached: count=%d failed=%t", count, failed)
	}
	wait(1, false)
	phase.Store(1)
	wait(1, true) // Preserve the last successful inventory on transport failure.
	phase.Store(2)
	wait(0, false)
}
