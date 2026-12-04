package wot

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/lsongdev/wot-go/td"
)

func TestSSERoundTrip(t *testing.T) {
	mux := http.NewServeMux()
	s := httptest.NewServer(mux)
	defer s.Close()
	e, err := NewExposer(s.URL+"/light", exposerMetadata(t, "nosec"))
	if err != nil {
		t.Fatal(err)
	}
	if err := e.AddProperty("temperature", exposerSchema(t, `{"type":"number"}`),
		func(ctx context.Context) (any, error) { return 22, nil }, nil); err != nil {
		t.Fatal(err)
	}
	if err := e.EnableObservation("temperature"); err != nil {
		t.Fatal(err)
	}
	if err := e.AddEvent("pressed", exposerSchema(t, `{"data":{"type":"string","enum":["single","double"]}}`)); err != nil {
		t.Fatal(err)
	}
	if err := e.AddEvent("alarm", nil); err != nil {
		t.Fatal(err)
	}
	h, err := e.Handler(nil)
	if err != nil {
		t.Fatal(err)
	}
	mux.Handle("/", h)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	thing, err := Consume(ctx, s.URL+"/light")
	if err != nil {
		t.Fatal(err)
	}
	if v, err := thing.ReadProperty(ctx, "temperature"); err != nil || v != json.Number("22") {
		t.Fatalf("read: %v, %v", v, err)
	}
	a, err := thing.ObserveProperty(ctx, "temperature")
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	b, err := thing.ObserveProperty(ctx, "temperature")
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	event, err := thing.SubscribeEvent(ctx, "pressed")
	if err != nil {
		t.Fatal(err)
	}
	defer event.Close()
	alarm, err := thing.SubscribeEvent(ctx, "alarm")
	if err != nil {
		t.Fatal(err)
	}
	defer alarm.Close()
	if err := e.PublishProperty("temperature", "invalid"); err == nil {
		t.Fatal("invalid property publication accepted")
	}
	if err := e.EmitEvent("pressed", "hold"); err == nil {
		t.Fatal("invalid event accepted")
	}
	if err := e.PublishProperty("temperature", 23.5); err != nil {
		t.Fatal(err)
	}
	if err := e.EmitEvent("pressed", "single"); err != nil {
		t.Fatal(err)
	}
	if err := e.EmitEvent("alarm", nil); err != nil {
		t.Fatal(err)
	}
	for _, sub := range []*Subscription{a, b} {
		if v, err := sub.Next(); err != nil || v != json.Number("23.5") {
			t.Fatalf("observation: %v, %v", v, err)
		}
	}
	if v, err := event.Next(); err != nil || v != "single" {
		t.Fatalf("event: %v, %v", v, err)
	}
	if v, err := alarm.Next(); err != nil || v != nil {
		t.Fatalf("alarm: %v, %v", v, err)
	}
	cancel()
	if _, err := a.Next(); err == nil {
		t.Fatal("canceled subscription did not terminate")
	}
}

func TestSSEParsing(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Accept") != "text/event-stream" {
			t.Error("missing SSE Accept")
		}
		w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
		fmt.Fprint(w, "\ufeff: hello\r\nevent: other\rdata: false\r\r")
		fmt.Fprint(w, "event: pressed\r\ndata: \"single\"\r\n\r\n")
		fmt.Fprint(w, "data: \"double\"\n\ndata: \"incomplete\"")
	}))
	defer s.Close()
	raw := `{"@context":"https://www.w3.org/2022/wot/td/v1.1","title":"Button","securityDefinitions":{"public":{"scheme":"nosec"}},"security":"public","events":{"pressed":{"data":{"type":"string"},"forms":[{"href":"events","subprotocol":"sse"}]}}}`
	thing, err := (&Client{}).ConsumeDescription(s.URL+"/", parseTD(t, raw))
	if err != nil {
		t.Fatal(err)
	}
	sub, err := thing.SubscribeEvent(context.Background(), "pressed")
	if err != nil {
		t.Fatal(err)
	}
	defer sub.Close()
	for _, want := range []string{"single", "double"} {
		if v, err := sub.Next(); err != nil || v != want {
			t.Fatalf("got %v, %v, want %s", v, err, want)
		}
	}
	if _, err := sub.Next(); !errors.Is(err, io.EOF) {
		t.Fatalf("expected EOF: %v", err)
	}
}

func TestSSEBoundedQueue(t *testing.T) {
	stream := newEventStream("button", nil)
	slow, ok := stream.addListener()
	if !ok {
		t.Fatal("failed to register listener")
	}
	fast, ok := stream.addListener()
	if !ok {
		t.Fatal("failed to register listener")
	}
	defer stream.removeListener(fast)
	for i := 0; i <= streamQueue; i++ {
		if err := stream.publish(nil); err != nil {
			t.Fatal(err)
		}
		<-fast.queue
	}
	select {
	case <-slow.done:
	default:
		t.Fatal("slow listener was not disconnected")
	}
	stream.removeListener(slow)
	stream.mu.Lock()
	defer stream.mu.Unlock()
	if len(stream.listeners) != 1 {
		t.Fatalf("listeners: %d", len(stream.listeners))
	}
}

func TestSSERegistration(t *testing.T) {
	e, err := NewExposer("http://example.org/light", exposerMetadata(t, "nosec"))
	if err != nil {
		t.Fatal(err)
	}
	if err := e.EnableObservation("missing"); err == nil {
		t.Fatal("unknown property accepted")
	}
	if err := e.AddProperty("write", nil, nil, func(context.Context, any) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if err := e.EnableObservation("write"); err == nil {
		t.Fatal("write-only property accepted")
	}
	if err := e.AddEvent("pressed", nil); err != nil {
		t.Fatal(err)
	}
	if err := e.AddEvent("pressed", nil); err == nil {
		t.Fatal("duplicate event accepted")
	}
	if err := e.EmitEvent("pressed", true); err == nil {
		t.Fatal("undeclared payload accepted")
	}
	if err := e.EmitEvent("unknown", nil); err == nil {
		t.Fatal("unknown event accepted")
	}
}

func TestSSEInvalidResponses(t *testing.T) {
	raw := `{"@context":"https://www.w3.org/2022/wot/td/v1.1","title":"Button","securityDefinitions":{"public":{"scheme":"nosec"}},"security":"public","events":{"pressed":{"data":{"type":"boolean"},"forms":[{"href":"events","subprotocol":"sse"}]}}}`
	for _, tt := range []struct {
		media, body string
	}{
		{"text/plain", "true"},
		{"text/event-stream", "data: 1\n\n"},
		{"text/event-stream", "data: " + strings.Repeat("x", maxEvent+1024) + "\n\n"},
	} {
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", tt.media)
			fmt.Fprint(w, tt.body)
		}))
		thing, err := (&Client{}).ConsumeDescription(s.URL+"/", parseTD(t, raw))
		if err != nil {
			s.Close()
			t.Fatal(err)
		}
		sub, err := thing.SubscribeEvent(context.Background(), "pressed")
		if err == nil {
			_, err = sub.Next()
			sub.Close()
		}
		s.Close()
		if err == nil {
			t.Errorf("accepted invalid %s stream", tt.media)
		}
	}
}

func TestSSESecurity(t *testing.T) {
	mux := http.NewServeMux()
	s := httptest.NewTLSServer(mux)
	defer s.Close()
	e, err := NewExposer(s.URL+"/button", exposerMetadata(t, "basic"))
	if err != nil {
		t.Fatal(err)
	}
	if err := e.AddEvent("pressed", nil); err != nil {
		t.Fatal(err)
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
	d, err := e.Description()
	if err != nil {
		t.Fatal(err)
	}
	c := &Client{HTTPClient: s.Client()}
	thing, err := c.ConsumeDescription(s.URL+"/button", d)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := thing.SubscribeEvent(ctx, "pressed"); err == nil {
		t.Fatal("unauthenticated subscription accepted")
	}
	c.Authorize = func(ctx context.Context, r *http.Request, name string, scheme td.Object) error {
		r.SetBasicAuth("user", "pass")
		return nil
	}
	sub, err := thing.SubscribeEvent(ctx, "pressed")
	if err != nil {
		t.Fatal(err)
	}
	defer sub.Close()
	if err := e.EmitEvent("pressed", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := sub.Next(); err != nil {
		t.Fatal(err)
	}
}
