package wot_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/lsongdev/wot-go"
	"github.com/lsongdev/wot-go/directory"
	"github.com/lsongdev/wot-go/td"
)

func TestThingSetBridgesTwoGateways(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	mux := http.NewServeMux()
	server := httptest.NewServer(mux)
	defer server.Close()
	base := server.URL + "/things"
	set, err := wot.NewThingSet(base)
	if err != nil {
		t.Fatal(err)
	}
	mux.Handle("/things/", set)
	newThing := func(key, id string, state *atomic.Bool) *wot.Exposer {
		t.Helper()
		address := base + "/" + key
		d, err := td.Parse([]byte(fmt.Sprintf(`{"@context":"https://www.w3.org/2022/wot/td/v1.1","title":"Test Device","id":%q,"security":"nosec","securityDefinitions":{"nosec":{"scheme":"nosec"}}}`, id)))
		if err != nil {
			t.Fatal(err)
		}
		e, err := wot.NewExposer(address, d)
		if err != nil {
			t.Fatal(err)
		}
		power, err := td.DecodeObject([]byte(`{"type":"boolean"}`))
		if err != nil {
			t.Fatal(err)
		}
		err = e.AddProperty("on", power, func(context.Context) (any, error) { return state.Load(), nil }, func(_ context.Context, v any) error {
			state.Store(v.(bool))
			return e.PublishProperty("on", state.Load())
		})
		if err != nil {
			t.Fatal(err)
		}
		if err := e.EnableObservation("on"); err != nil {
			t.Fatal(err)
		}
		return e
	}
	var mi, zigbee atomic.Bool
	const lampID = "urn:example:mihome:lamp"
	const plugID = "urn:example:zigbee:plug"
	lamp := newThing("lamp", lampID, &mi)
	plug := newThing("plug", plugID, &zigbee)
	registry := httptest.NewServer((&directory.Server{}).Handler(nil))
	defer registry.Close()
	index := &directory.Client{Origin: registry.URL}
	for _, e := range []*wot.Exposer{lamp, plug} {
		if err := set.Register(e, nil); err != nil {
			t.Fatal(err)
		}
		d, err := e.Description()
		if err != nil {
			t.Fatal(err)
		}
		if err := index.Put(ctx, d); err != nil {
			t.Fatal(err)
		}
	}
	list, err := index.List(ctx)
	if err != nil || len(list) != 2 {
		t.Fatalf("directory list: %v, %v", list, err)
	}
	devices := map[string]string{lampID: base + "/lamp", plugID: base + "/plug"}
	for _, d := range list {
		var id string
		if err := d.Get("id", &id); err != nil {
			t.Fatal(err)
		}
		dev, err := (&wot.Client{}).ConsumeDescription(devices[id], d)
		if err != nil {
			t.Fatal(err)
		}
		if err := dev.WriteProperty(ctx, "on", true); err != nil {
			t.Fatal(err)
		}
		if v, err := dev.ReadProperty(ctx, "on"); err != nil || v != true {
			t.Fatalf("state %s=%v (%v)", id, v, err)
		}
	}
	if !mi.Load() || !zigbee.Load() {
		t.Fatal("expected both independent states to change")
	}

	if err := set.Register(newThing("other", lampID, &mi), nil); err == nil {
		t.Fatal("duplicate id accepted")
	}
	if err := set.Register(newThing("lamp", "urn:example:different", &mi), nil); err == nil {
		t.Fatal("duplicate path accepted")
	}
	client := &wot.Client{}
	dev, err := client.Consume(ctx, base+"/lamp")
	if err != nil {
		t.Fatal(err)
	}
	events, err := dev.ObserveProperty(ctx, "on")
	if err != nil {
		t.Fatal(err)
	}
	defer events.Close()
	if err := dev.WriteProperty(ctx, "on", false); err != nil {
		t.Fatal(err)
	}
	if val, err := events.Next(); err != nil || val != false {
		t.Fatalf("confirmed state = %v, %v", val, err)
	}
	if err := set.Replace(newThing("lamp", "urn:example:different", &mi), nil); err == nil {
		t.Fatal("replacement changed identity")
	}
	if err := set.Replace(newThing("lamp", lampID, &mi), nil); err != nil {
		t.Fatal(err)
	}
	if _, err := events.Next(); err == nil || ctx.Err() != nil {
		t.Fatalf("old observer was not terminated promptly: %v", err)
	}
	if !set.Unregister(lampID) || set.Unregister(lampID) {
		t.Fatal("unregister did not report presence")
	}
	if _, err := client.Consume(ctx, base+"/lamp"); err == nil {
		t.Fatal("removed thing remained accessible")
	}
	if _, err := client.Consume(ctx, base+"/plug"); err != nil {
		t.Fatalf("other thing disappeared: %v", err)
	}
}

func TestThingSetPreservesAuthorizationAndBase(t *testing.T) {
	s, err := wot.NewThingSet("https://example.test/things")
	if err != nil {
		t.Fatal(err)
	}
	d, err := td.Parse([]byte(`{"@context":"https://www.w3.org/2022/wot/td/v1.1","title":"Protected","id":"urn:example:protected","security":"token","securityDefinitions":{"token":{"scheme":"bearer"}}}`))
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"https://other.test/things/protected", "https://example.test/other/protected", "https://example.test/things/multi/level"} {
		e, err := wot.NewExposer(path, d)
		if err != nil {
			t.Fatal(err)
		}
		if err := s.Register(e, func(*http.Request) error { return nil }); err == nil {
			t.Fatalf("mounted invalid path %s", path)
		}
	}
	const address = "https://example.test/things/protected"
	e, err := wot.NewExposer(address, d)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Register(e, nil); err == nil {
		t.Fatal("registered without authorization")
	}
	if err := s.Register(e, func(r *http.Request) error {
		if r.Header.Get("Authorization") == "Bearer fixture" {
			return nil
		}
		return fmt.Errorf("unauthorized")
	}); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		url, header string
		status      int
	}{
		{address, "", http.StatusUnauthorized},
		{address, "Bearer fixture", http.StatusOK},
		{"https://example.test/things", "", http.StatusNotFound},
		{"https://example.test/things/%70rotected", "Bearer fixture", http.StatusNotFound},
	} {
		r := httptest.NewRequest(http.MethodGet, test.url, nil)
		r.Header.Set("Authorization", test.header)
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		if w.Code != test.status {
			t.Errorf("%s: got %d, want %d", test.url, w.Code, test.status)
		}
	}
}
