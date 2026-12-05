package wot

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
)

// ThingSet serves dynamically registered Things under a common public base.
// It is a router, not a discovery directory: it does not list private Things
// or grant access to any registered handler.
type ThingSet struct {
	base  *url.URL
	mu    sync.RWMutex
	byKey map[string]*mountedThing
	byID  map[string]string
}

type mountedThing struct {
	id       string
	handler  http.Handler
	lifetime context.Context
	stop     context.CancelFunc
}

// NewThingSet creates a router for a base such as https://gateway.local/things.
// Mount it without rewriting paths and serve it at the base's public origin.
func NewThingSet(address string) (*ThingSet, error) {
	u, err := url.Parse(address)
	if err != nil {
		return nil, err
	}
	if err := (&Client{}).checkURL(u); err != nil {
		return nil, err
	}
	u.Path = strings.TrimSuffix(u.Path, "/")
	if u.RawQuery != "" || u.ForceQuery || u.RawPath != "" || u.Path == "" {
		return nil, errors.New("wot: ThingSet needs a canonical, non-root public base without a query")
	}
	for _, segment := range strings.Split(strings.TrimPrefix(u.Path, "/"), "/") {
		if !thingSegment(segment) {
			return nil, errors.New("wot: invalid ThingSet base path")
		}
	}
	return &ThingSet{base: u, byKey: make(map[string]*mountedThing), byID: make(map[string]string)}, nil
}

// Register mounts a completed Exposer at one direct child of the public base.
// Paths and absolute TD IDs must be unique. Authorize has the same contract as
// Exposer.Handler. Finish configuring the Exposer before registration.
func (s *ThingSet) Register(e *Exposer, authorize func(*http.Request) error) error {
	return s.mount(e, authorize, false)
}

// Replace atomically updates a mounted Thing without changing its path or TD
// ID. Existing requests and observations are canceled; clients should read
// the updated description and resubscribe.
func (s *ThingSet) Replace(e *Exposer, authorize func(*http.Request) error) error {
	return s.mount(e, authorize, true)
}

func (s *ThingSet) mount(e *Exposer, authorize func(*http.Request) error, replace bool) error {
	if e == nil || e.address == nil {
		return errors.New("wot: nil or uninitialized exposer")
	}
	prefix := s.base.Path + "/"
	key, ok := strings.CutPrefix(e.address.Path, prefix)
	if !ok || !thingSegment(key) || e.address.Scheme != s.base.Scheme || !strings.EqualFold(e.address.Host, s.base.Host) {
		return errors.New("wot: Thing must have a public URL directly under the ThingSet base")
	}
	var id string
	if err := e.desc.Get("id", &id); err != nil {
		return fmt.Errorf("wot: mounted Thing needs a TD id: %w", err)
	}
	uri, err := url.Parse(id)
	if err != nil || !uri.IsAbs() {
		return errors.New("wot: mounted Thing needs an absolute TD id")
	}
	handler, err := e.Handler(authorize)
	if err != nil {
		return err
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	current := s.byKey[key]
	switch {
	case replace && (current == nil || current.id != id):
		return errors.New("wot: replacement must match an existing Thing path and id")
	case !replace && current != nil:
		return errors.New("wot: duplicate mounted Thing path")
	}
	if other, ok := s.byID[id]; ok && other != key {
		return errors.New("wot: duplicate mounted Thing id")
	}
	lifetime, stop := context.WithCancel(context.Background())
	s.byKey[key] = &mountedThing{id: id, handler: handler, lifetime: lifetime, stop: stop}
	s.byID[id] = key
	if current != nil {
		current.stop()
	}
	return nil
}

// Unregister removes a Thing by its stable TD id. New requests return 404
// and in-flight requests receive cancellation, not a device-side rollback.
func (s *ThingSet) Unregister(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	key, ok := s.byID[id]
	if !ok {
		return false
	}
	old := s.byKey[key]
	delete(s.byKey, key)
	delete(s.byID, id)
	old.stop()
	return true
}

func (s *ThingSet) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	rest, ok := strings.CutPrefix(r.URL.Path, s.base.Path+"/")
	if !ok || r.URL.RawPath != "" {
		http.NotFound(w, r)
		return
	}
	key, _, _ := strings.Cut(rest, "/")
	s.mu.RLock()
	entry := s.byKey[key]
	s.mu.RUnlock()
	if entry == nil || entry.lifetime.Err() != nil {
		http.NotFound(w, r)
		return
	}
	ctx, cancel := context.WithCancel(r.Context())
	stop := context.AfterFunc(entry.lifetime, cancel)
	defer cancel()
	defer stop()
	entry.handler.ServeHTTP(w, r.WithContext(ctx))
}

func thingSegment(value string) bool {
	if value == "" || value == "." || value == ".." {
		return false
	}
	for _, c := range value {
		if !strings.ContainsRune("abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789-._~", c) {
			return false
		}
	}
	return true
}
