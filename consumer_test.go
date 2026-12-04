package wot

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/lsongdev/wot-go/td"
)

const lamp = `{
  "@context":"https://www.w3.org/2022/wot/td/v1.1",
  "title":"Lamp",
  "securityDefinitions":{"public":{"scheme":"nosec"}},
  "security":"public",
  "properties":{
    "power":{"type":"boolean","forms":[
      {"href":"mqtt://broker/power"},
      {"href":"power","op":"readproperty"},
      {"href":"power","op":"writeproperty"}]},
    "brightness":{"type":"integer","minimum":0,"maximum":100,"forms":[{"href":"brightness"}]},
    "temperature":{"type":"number","readOnly":true,"forms":[{"href":"temperature"}]}
  },
  "actions":{
    "speak":{"input":{"type":"object","properties":{"text":{"type":"string"}},"required":["text"]},"output":{"type":"boolean"},"forms":[{"href":"speak"}]},
    "toggle":{"forms":[{"href":"toggle"}]}
  }
}`

func parseTD(t *testing.T, raw string) *td.Description {
	t.Helper()
	d, err := td.Parse([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func TestConsumer(t *testing.T) {
	var calls atomic.Int32
	mux := http.NewServeMux()
	mux.HandleFunc("GET /things/lamp/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", td.MediaType)
		fmt.Fprint(w, lamp)
	})
	mux.HandleFunc("GET /things/lamp/power", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, "true")
	})
	mux.HandleFunc("PUT /things/lamp/power", func(w http.ResponseWriter, r *http.Request) {
		var value bool
		if err := json.NewDecoder(r.Body).Decode(&value); err != nil || value {
			t.Error("invalid power value")
		}
		if r.Header.Get("Content-Type") != "application/json" {
			t.Error("missing content type")
		}
		calls.Add(1)
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("GET /things/lamp/brightness", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, "120")
	})
	mux.HandleFunc("POST /things/lamp/speak", func(w http.ResponseWriter, r *http.Request) {
		var value map[string]string
		if err := json.NewDecoder(r.Body).Decode(&value); err != nil || value["text"] != "hello" {
			t.Error("invalid action input")
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, "true")
	})
	mux.HandleFunc("POST /things/lamp/toggle", func(w http.ResponseWriter, r *http.Request) {
		if r.ContentLength != 0 {
			t.Error("unexpected action input")
		}
		w.WriteHeader(http.StatusNoContent)
	})
	s := httptest.NewServer(mux)
	defer s.Close()
	ctx := context.Background()
	thing, err := Consume(ctx, s.URL+"/things/lamp/")
	if err != nil {
		t.Fatal(err)
	}
	if v, err := thing.ReadProperty(ctx, "power"); err != nil || v != true {
		t.Fatalf("read: %v, %v", v, err)
	}
	if err := thing.WriteProperty(ctx, "power", false); err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 1 {
		t.Fatal("write not delivered")
	}
	if err := thing.WriteProperty(ctx, "brightness", 101); err == nil {
		t.Fatal("invalid input accepted")
	}
	if err := thing.WriteProperty(ctx, "temperature", 22); err == nil {
		t.Fatal("read-only property written")
	}
	if _, err := thing.ReadProperty(ctx, "brightness"); err == nil {
		t.Fatal("invalid device value accepted")
	}
	if _, err := thing.ReadProperty(ctx, "unknown"); err == nil {
		t.Fatal("unknown property accepted")
	}
	if v, err := thing.InvokeAction(ctx, "speak", map[string]string{"text": "hello"}); err != nil || v != true {
		t.Fatalf("action: %v, %v", v, err)
	}
	if _, err := thing.InvokeAction(ctx, "speak", map[string]string{}); err == nil {
		t.Fatal("invalid action input accepted")
	}
	if _, err := thing.InvokeAction(ctx, "toggle", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := thing.InvokeAction(ctx, "toggle", true); err == nil {
		t.Fatal("unexpected action input accepted")
	}
}

func TestConsumerNetworkPolicy(t *testing.T) {
	var calls atomic.Int32
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, "true")
	}))
	defer target.Close()
	source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL, http.StatusTemporaryRedirect)
	}))
	defer source.Close()
	ctx := context.Background()
	d := parseTD(t, strings.Replace(lamp, `"href":"power","op":"readproperty"`, `"href":"`+target.URL+`","op":"readproperty"`, 1))
	thing, err := (&Client{}).ConsumeDescription(source.URL+"/", d)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := thing.ReadProperty(ctx, "power"); err == nil {
		t.Fatal("cross-origin interaction accepted")
	}
	thing, err = (&Client{}).ConsumeDescription(source.URL+"/", parseTD(t, lamp))
	if err != nil {
		t.Fatal(err)
	}
	var status *HTTPError
	if _, err := thing.ReadProperty(ctx, "power"); !errors.As(err, &status) || status.StatusCode != 307 {
		t.Fatalf("redirect: %v", err)
	}
	if calls.Load() != 0 {
		t.Fatal("unexpected remote request")
	}
	client := &Client{AllowURL: func(u *url.URL) error {
		if u.Host == strings.TrimPrefix(source.URL, "http://") || u.Host == strings.TrimPrefix(target.URL, "http://") {
			return nil
		}
		return errors.New("blocked")
	}}
	thing, err = client.ConsumeDescription(source.URL+"/", d)
	if err != nil {
		t.Fatal(err)
	}
	if v, err := thing.ReadProperty(ctx, "power"); err != nil || v != true {
		t.Fatalf("approved cross-origin read: %v, %v", v, err)
	}
}

func TestConsumerSecurity(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Basic dXNlcjpwYXNz" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, "true")
	}))
	defer server.Close()
	d := parseTD(t, strings.Replace(lamp, `"scheme":"nosec"`, `"scheme":"basic","in":"header"`, 1))
	ctx := context.Background()
	c := &Client{HTTPClient: server.Client()}
	thing, err := c.ConsumeDescription(server.URL+"/", d)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := thing.ReadProperty(ctx, "power"); err == nil {
		t.Fatal("missing credentials accepted")
	}
	c.Authorize = func(ctx context.Context, r *http.Request, name string, scheme td.Object) error {
		r.SetBasicAuth("user", "pass")
		return nil
	}
	if v, err := thing.ReadProperty(ctx, "power"); err != nil || v != true {
		t.Fatalf("authenticated read: %v, %v", v, err)
	}
	thing, err = c.ConsumeDescription("http://example.org/", d)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := thing.ReadProperty(ctx, "power"); err == nil {
		t.Fatal("cleartext credentials accepted")
	}
}

func TestConsumerResponses(t *testing.T) {
	for _, tt := range []struct {
		name, media, body string
		code              int
	}{
		{"bad JSON", "application/json", "true false", 200},
		{"wrong media", "text/plain", "true", 200},
		{"wrong type", "application/json", "1", 200},
		{"accepted", "application/json", "true", 202},
		{"error", "application/json", "true", 500},
		{"oversize", "application/json", strings.Repeat(" ", maxBody+1), 200},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", tt.media)
				w.WriteHeader(tt.code)
				fmt.Fprint(w, tt.body)
			}))
			defer s.Close()
			thing, err := (&Client{}).ConsumeDescription(s.URL+"/", parseTD(t, lamp))
			if err != nil {
				t.Fatal(err)
			}
			if _, err := thing.ReadProperty(context.Background(), "power"); err == nil {
				t.Fatal("invalid response accepted")
			}
		})
	}
}

func TestConsumerCancellationAndSnapshot(t *testing.T) {
	d := parseTD(t, lamp)
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, "true")
	}))
	defer s.Close()
	thing, err := (&Client{}).ConsumeDescription(s.URL+"/", d)
	if err != nil {
		t.Fatal(err)
	}
	delete(d.Object, "properties")
	copy, err := thing.Description()
	if err != nil {
		t.Fatal(err)
	}
	delete(copy.Object, "properties")
	if v, err := thing.ReadProperty(context.Background(), "power"); err != nil || v != true {
		t.Fatalf("snapshot: %v, %v", v, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := thing.ReadProperty(ctx, "power"); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation: %v", err)
	}
}

func TestActionSeparateSchemas(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, "5")
	}))
	defer s.Close()
	d := parseTD(t, strings.Replace(lamp, `"type":"object","properties":{"text":{"type":"string"}},"required":["text"]},"output":{"type":"boolean"}`, `"type":"integer","minimum":10},"output":{"type":"integer"}`, 1))
	thing, err := (&Client{}).ConsumeDescription(s.URL+"/", d)
	if err != nil {
		t.Fatal(err)
	}
	v, err := thing.InvokeAction(context.Background(), "speak", 15)
	if err != nil || v != json.Number("5") {
		t.Fatalf("output: %v, %v", v, err)
	}
}

func TestDescriptionCredentialsRequireTLS(t *testing.T) {
	var called bool
	c := &Client{AuthorizeDescription: func(ctx context.Context, r *http.Request) error {
		called = true
		return nil
	}}
	if _, err := c.Consume(context.Background(), "http://example.org/"); err == nil || called {
		t.Fatal("cleartext description credentials accepted")
	}
}
