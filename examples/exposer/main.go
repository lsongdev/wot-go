// Run a local, unauthenticated example on loopback only.
package main

import (
	"context"
	"log"
	"net/http"
	"sync/atomic"
	"time"

	"github.com/lsongdev/wot-go"
	"github.com/lsongdev/wot-go/td"
)

func main() {
	d := td.New("Example light")
	if err := d.Set("securityDefinitions", map[string]any{"local": map[string]string{"scheme": "nosec"}}); err != nil {
		log.Fatal(err)
	}
	if err := d.Set("security", "local"); err != nil {
		log.Fatal(err)
	}
	e, err := wot.NewExposer("http://127.0.0.1:8080/things/light", d)
	if err != nil {
		log.Fatal(err)
	}
	schema, err := td.DecodeObject([]byte(`{"type":"boolean"}`))
	if err != nil {
		log.Fatal(err)
	}
	var power atomic.Bool
	if err := e.AddProperty("power", schema,
		func(ctx context.Context) (any, error) { return power.Load(), nil },
		func(ctx context.Context, value any) error {
			power.Store(value.(bool))
			return nil
		}); err != nil {
		log.Fatal(err)
	}
	h, err := e.Handler(nil)
	if err != nil {
		log.Fatal(err)
	}
	server := &http.Server{
		Addr:              "127.0.0.1:8080",
		Handler:           h,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      10 * time.Second,
	}
	log.Println("TD: http://127.0.0.1:8080/things/light")
	log.Fatal(server.ListenAndServe())
}
