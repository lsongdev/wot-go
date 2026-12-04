package directory

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/lsongdev/wot-go/td"
)

func description(t *testing.T, id string) *td.Description {
	t.Helper()
	d, err := td.Parse([]byte(`{"@context":"https://www.w3.org/2022/wot/td/v1.1","title":"Light","security":"local","securityDefinitions":{"local":{"scheme":"nosec"}},"ex:meta":{"a":1,"b":2}}`))
	if err != nil {
		t.Fatal(err)
	}
	if id != "" {
		if err := d.Set("id", id); err != nil {
			t.Fatal(err)
		}
	}
	return d
}

func TestDirectoryRoundTrip(t *testing.T) {
	s := httptest.NewServer((&Server{}).Handler(nil))
	defer s.Close()
	c := &Client{Origin: s.URL}
	ctx := context.Background()
	id := "https://example.org/devices/light?x=1#test"
	d := description(t, id)
	if err := c.Put(ctx, d); err != nil {
		t.Fatal(err)
	}
	if err := d.Set("title", "Updated"); err != nil {
		t.Fatal(err)
	}
	if err := c.Put(ctx, d); err != nil {
		t.Fatal(err)
	}
	p, err := td.DecodeObject([]byte(`{"ex:meta":{"a":null,"c":3}}`))
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Patch(ctx, id, p); err != nil {
		t.Fatal(err)
	}
	got, err := c.Get(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]int
	if err := got.Get("ex:meta", &m); err != nil || len(m) != 2 || m["b"] != 2 || m["c"] != 3 {
		t.Fatalf("merge: %v, %v", m, err)
	}
	anonymous, err := c.Post(ctx, description(t, ""))
	if err != nil || !strings.HasPrefix(anonymous, "urn:uuid:") {
		t.Fatalf("post: %s, %v", anonymous, err)
	}
	items, err := c.List(ctx)
	if err != nil || len(items) != 2 {
		t.Fatalf("list: %v, %v", items, err)
	}
	if err := c.Delete(ctx, id); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Get(ctx, id); err == nil {
		t.Fatal("deleted TD found")
	}
}

func TestDirectoryErrors(t *testing.T) {
	h := (&Server{}).Handler(nil)
	for _, tt := range []struct {
		method, path, media, body string
		want                      int
	}{
		{"PUT", "/things/urn:example:a", td.MediaType, "{}", 400},
		{"PUT", "/things/urn:example:a", "text/plain", "{}", 415},
		{"GET", "/things/urn:example:a", "", "", 404},
		{"DELETE", "/things/urn:example:a", "", "", 404},
		{"PATCH", "/things/urn:example:a", "application/merge-patch+json", "{}", 404},
		{"GET", "/things?limit=1", "", "", 400},
		{"PUT", "/things", "", "", 405},
		{"HEAD", "/things", "", "", 200},
	} {
		r := httptest.NewRequest(tt.method, tt.path, strings.NewReader(tt.body))
		r.Header.Set("Content-Type", tt.media)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != tt.want {
			t.Errorf("%s %s: got %d want %d", tt.method, tt.path, w.Code, tt.want)
		}
		if tt.want >= 400 && w.Header().Get("Content-Type") != "application/problem+json" {
			t.Error("missing problem details")
		}
		if tt.method == http.MethodHead && w.Body.Len() != 0 {
			t.Error("HEAD returned body")
		}
	}
}
