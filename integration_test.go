package wot_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/lsongdev/wot-go"
	"github.com/lsongdev/wot-go/directory"
	"github.com/lsongdev/wot-go/discovery"
	"github.com/lsongdev/wot-go/td"
	"github.com/lsongdev/wot-go/tm"
)

func TestModelDirectoryDiscoveryIntegration(t *testing.T) {
	ctx := context.Background()
	mux := http.NewServeMux()
	gateway := httptest.NewServer(mux)
	defer gateway.Close()
	address := gateway.URL + "/light"
	model, err := tm.Parse([]byte(`{"@context":["https://www.w3.org/2022/wot/td/v1.1"],"@type":"tm:ThingModel","title":"Light","properties":{"power":{"type":"boolean"}}}`))
	if err != nil {
		t.Fatal(err)
	}
	metadata, err := td.DecodeObject([]byte(`{"id":"urn:example:light","security":"local","securityDefinitions":{"local":{"scheme":"nosec"}}}`))
	if err != nil {
		t.Fatal(err)
	}
	form := make(td.Object)
	if err := form.Set("href", address+"/properties/power"); err != nil {
		t.Fatal(err)
	}
	instance, err := model.Instantiate(tm.Instance{
		Metadata: metadata,
		Forms: map[td.Kind]map[string][]td.Object{
			td.Properties: {"power": {form}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	// The application supplies the hardware implementation matching the model.
	props, err := instance.Affordances(td.Properties)
	if err != nil {
		t.Fatal(err)
	}
	power := props["power"]
	delete(power, "forms")
	delete(instance.Object, "properties")
	e, err := wot.NewExposer(address, instance)
	if err != nil {
		t.Fatal(err)
	}
	var state atomic.Bool
	if err := e.AddProperty("power", power,
		func(context.Context) (any, error) { return state.Load(), nil },
		func(_ context.Context, value any) error {
			state.Store(value.(bool))
			return nil
		}); err != nil {
		t.Fatal(err)
	}
	h, err := e.Handler(nil)
	if err != nil {
		t.Fatal(err)
	}
	mux.Handle("/", h)
	d, err := discovery.Direct(ctx, nil, address)
	if err != nil {
		t.Fatal(err)
	}
	registry := httptest.NewServer((&directory.Server{}).Handler(nil))
	defer registry.Close()
	c := &directory.Client{Origin: registry.URL}
	if err := c.Put(ctx, d); err != nil {
		t.Fatal(err)
	}
	list, err := c.List(ctx)
	if err != nil || len(list) != 1 {
		t.Fatalf("list: %v, %v", list, err)
	}
	// The origin is explicitly known to this application, not inferred as
	// trusted from a directory entry.
	thing, err := (&wot.Client{}).ConsumeDescription(address, list[0])
	if err != nil {
		t.Fatal(err)
	}
	if err := thing.WriteProperty(ctx, "power", true); err != nil {
		t.Fatal(err)
	}
	if v, err := thing.ReadProperty(ctx, "power"); err != nil || v != true || !state.Load() {
		t.Fatalf("state: %v, %v", v, err)
	}
}
