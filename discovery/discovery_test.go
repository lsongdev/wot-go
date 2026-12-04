package discovery

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestDiscovery(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != WellKnownPath && r.URL.Path != "/direct" {
			t.Errorf("unexpected path %s", r.URL.Path)
			w.WriteHeader(404)
			return
		}
		w.Header().Set("Content-Type", "application/td+json")
		fmt.Fprint(w, `{"@context":"https://www.w3.org/2022/wot/td/v1.1","title":"Lamp","security":"local","securityDefinitions":{"local":{"scheme":"nosec"}}}`)
	}))
	defer s.Close()
	ctx := context.Background()
	for _, get := range []func() error{
		func() error { _, err := Direct(ctx, nil, s.URL+"/direct"); return err },
		func() error { _, err := WellKnown(ctx, nil, s.URL); return err },
	} {
		if err := get(); err != nil {
			t.Fatal(err)
		}
	}
	for _, origin := range []string{"ftp://localhost", s.URL + "/path", s.URL + "?query", "http://user:pass@localhost"} {
		if _, err := WellKnown(ctx, nil, origin); err == nil {
			t.Errorf("accepted %s", origin)
		}
	}
}
