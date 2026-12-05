package api

import (
	"crypto/x509"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestGatewaySync(t *testing.T) {
	const management = "fixture-management"
	const credential = "fixture-gateway"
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
