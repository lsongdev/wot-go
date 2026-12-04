package wot

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/lsongdev/wot-go/td"
)

func exposerMetadata(t *testing.T, scheme string) *td.Description {
	t.Helper()
	d := td.New("Lamp")
	if err := d.Set("securityDefinitions", map[string]any{"local": map[string]string{"scheme": scheme}}); err != nil {
		t.Fatal(err)
	}
	if err := d.Set("security", "local"); err != nil {
		t.Fatal(err)
	}
	return d
}

func exposerSchema(t *testing.T, raw string) td.Object {
	t.Helper()
	o, err := td.DecodeObject([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	return o
}

func TestExposerRoundTrip(t *testing.T) {
	mux := http.NewServeMux()
	s := httptest.NewServer(mux)
	defer s.Close()
	address := s.URL + "/things/lamp"
	e, err := NewExposer(address, exposerMetadata(t, "nosec"))
	if err != nil {
		t.Fatal(err)
	}
	var power atomic.Bool
	if err := e.AddProperty("power", exposerSchema(t, `{"type":"boolean","title":"Power"}`),
		func(ctx context.Context) (any, error) { return power.Load(), nil },
		func(ctx context.Context, value any) error {
			power.Store(value.(bool))
			return nil
		}); err != nil {
		t.Fatal(err)
	}
	if err := e.AddProperty("temperature", exposerSchema(t, `{"type":"number"}`),
		func(ctx context.Context) (any, error) { return 23.5, nil }, nil); err != nil {
		t.Fatal(err)
	}
	if err := e.AddAction("echo", exposerSchema(t, `{"input":{"type":"string"},"output":{"type":"string"}}`),
		func(ctx context.Context, value any) (any, error) { return value, nil }); err != nil {
		t.Fatal(err)
	}
	if err := e.AddAction("toggle", nil, func(ctx context.Context, value any) (any, error) {
		power.Store(!power.Load())
		return nil, nil
	}); err != nil {
		t.Fatal(err)
	}
	h, err := e.Handler(nil)
	if err != nil {
		t.Fatal(err)
	}
	mux.Handle("/things/lamp", h)
	mux.Handle("/things/lamp/", h)
	ctx := context.Background()
	thing, err := Consume(ctx, address)
	if err != nil {
		t.Fatal(err)
	}
	if v, err := thing.ReadProperty(ctx, "power"); err != nil || v != false {
		t.Fatalf("read: %v, %v", v, err)
	}
	if err := thing.WriteProperty(ctx, "power", true); err != nil || !power.Load() {
		t.Fatalf("write: %v", err)
	}
	if v, err := thing.ReadProperty(ctx, "temperature"); err != nil || v != json.Number("23.5") {
		t.Fatalf("temperature: %v, %v", v, err)
	}
	if err := thing.WriteProperty(ctx, "temperature", 22); err == nil {
		t.Fatal("read-only property accepted write")
	}
	if v, err := thing.InvokeAction(ctx, "echo", "hello"); err != nil || v != "hello" {
		t.Fatalf("echo: %v, %v", v, err)
	}
	if _, err := thing.InvokeAction(ctx, "toggle", nil); err != nil || power.Load() {
		t.Fatalf("toggle: %v", err)
	}
}

func TestExposerHTTPValidation(t *testing.T) {
	e, err := NewExposer("http://example.org/light", exposerMetadata(t, "nosec"))
	if err != nil {
		t.Fatal(err)
	}
	var writes atomic.Int32
	if err := e.AddProperty("level", exposerSchema(t, `{"type":"integer","minimum":0,"maximum":100}`),
		func(ctx context.Context) (any, error) { return 101, nil },
		func(ctx context.Context, value any) error {
			writes.Add(1)
			return errors.New("private device error")
		}); err != nil {
		t.Fatal(err)
	}
	if err := e.AddAction("toggle", nil, func(ctx context.Context, value any) (any, error) {
		return nil, nil
	}); err != nil {
		t.Fatal(err)
	}
	h, err := e.Handler(nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		method, route, media, body string
		want                       int
	}{
		{"GET", "/light", "", "", 200},
		{"GET", "/light/unknown", "", "", 404},
		{"GET", "/light/properties/level", "", "", 500},
		{"POST", "/light/properties/level", "", "", 405},
		{"PUT", "/light/properties/level", "text/plain", "20", 415},
		{"PUT", "/light/properties/level", "application/json", "101", 400},
		{"PUT", "/light/properties/level", "application/json", "true", 400},
		{"PUT", "/light/properties/level", "application/json", "20 30", 400},
		{"PUT", "/light/properties/level", "application/json", strings.Repeat(" ", maxBody+1), 413},
		{"PUT", "/light/properties/level", "application/json", "20", 500},
		{"POST", "/light/actions/toggle", "application/json", "null", 400},
		{"POST", "/light/actions/toggle", "", "", 204},
	} {
		t.Run(fmt.Sprintf("%s %s %d", tt.method, tt.route, tt.want), func(t *testing.T) {
			r := httptest.NewRequest(tt.method, tt.route, strings.NewReader(tt.body))
			r.Header.Set("Content-Type", tt.media)
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			if w.Code != tt.want || strings.Contains(w.Body.String(), "private device error") {
				t.Fatalf("got %d %q, want %d", w.Code, w.Body.String(), tt.want)
			}
			if tt.want == 405 && w.Header().Get("Allow") != "GET, PUT" {
				t.Fatal("invalid Allow header")
			}
		})
	}
	if writes.Load() != 1 {
		t.Fatalf("invalid requests reached device: %d", writes.Load())
	}
}

func TestExposerRegistration(t *testing.T) {
	d := exposerMetadata(t, "nosec")
	e, err := NewExposer("http://example.org/light", d)
	if err != nil {
		t.Fatal(err)
	}
	read := func(ctx context.Context) (any, error) { return true, nil }
	schema := exposerSchema(t, `{"type":"boolean"}`)
	if err := e.AddProperty("power", schema, read, nil); err != nil {
		t.Fatal(err)
	}
	delete(schema, "type")
	delete(d.Object, "security")
	for _, name := range []string{"power", "../bad", "", "a/b", "."} {
		if err := e.AddProperty(name, nil, read, nil); err == nil {
			t.Errorf("accepted name %q", name)
		}
	}
	if err := e.AddProperty("empty", nil, nil, nil); err == nil {
		t.Fatal("accepted property without handlers")
	}
	if err := e.AddProperty("conflict", exposerSchema(t, `{"readOnly":false}`), read, nil); err == nil {
		t.Fatal("accepted conflicting access")
	}
	h, err := e.Handler(nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.AddProperty("later", nil, read, nil); err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "/light/properties/later", nil))
	if w.Code != 404 {
		t.Fatal("handler snapshot changed")
	}
	snapshot, err := e.Description()
	if err != nil {
		t.Fatal(err)
	}
	props, err := snapshot.Affordances(td.Properties)
	if err != nil {
		t.Fatal(err)
	}
	var typ string
	if err := props["power"].Get("type", &typ); err != nil || typ != "boolean" {
		t.Fatal("property schema changed")
	}
}

func TestExposerSecurity(t *testing.T) {
	mux := http.NewServeMux()
	s := httptest.NewTLSServer(mux)
	defer s.Close()
	if _, err := NewExposer("http://example.org/light", exposerMetadata(t, "basic")); err == nil {
		t.Fatal("cleartext basic security accepted")
	}
	e, err := NewExposer(s.URL+"/light", exposerMetadata(t, "basic"))
	if err != nil {
		t.Fatal(err)
	}
	if err := e.AddProperty("power", exposerSchema(t, `{"type":"boolean"}`),
		func(ctx context.Context) (any, error) { return true, nil }, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Handler(nil); err == nil {
		t.Fatal("missing authorization accepted")
	}
	h, err := e.Handler(func(r *http.Request) error {
		u, p, ok := r.BasicAuth()
		if !ok || u != "user" || p != "pass" {
			return errors.New("unauthorized")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	mux.Handle("/", h)
	ctx := context.Background()
	c := &Client{HTTPClient: s.Client()}
	if _, err := c.Consume(ctx, s.URL+"/light"); err == nil {
		t.Fatal("unauthenticated TD access")
	}
	c.AuthorizeDescription = func(ctx context.Context, r *http.Request) error {
		r.SetBasicAuth("user", "pass")
		return nil
	}
	c.Authorize = func(ctx context.Context, r *http.Request, name string, scheme td.Object) error {
		r.SetBasicAuth("user", "pass")
		return nil
	}
	thing, err := c.Consume(ctx, s.URL+"/light")
	if err != nil {
		t.Fatal(err)
	}
	if v, err := thing.ReadProperty(ctx, "power"); err != nil || v != true {
		t.Fatalf("read: %v, %v", v, err)
	}
}
