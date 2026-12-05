package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/lsongdev/wot-go/td"
)

// GatewaySource grants the panel access to one explicitly approved collection
// URL. Its children are authorized only after successful enumeration.
type GatewaySource struct {
	Name   string
	Source Source
}

type gatewayBinding struct {
	mu         sync.Mutex
	config     Source
	collection binding
	lastSync   string // protected by Server.mu
	lastError  string
	skipped    int
}

func (s *Server) addGateway(g GatewaySource) error {
	if g.Name == "" || len(g.Name) > 64 || g.Name == "." || g.Name == ".." {
		return errors.New("invalid gateway name")
	}
	for _, c := range g.Name {
		if !strings.ContainsRune("abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789-_.", c) {
			return errors.New("invalid gateway name")
		}
	}
	if _, exists := s.gateways[g.Name]; exists {
		return errors.New("duplicate gateway name")
	}
	if g.Source.Bearer != "" && g.Source.Bearer == s.token {
		return errors.New("management and gateway tokens must differ")
	}
	g.Source.ID = "urn:wot-gateway:" + g.Name
	b, err := bind(g.Source)
	if err != nil {
		return fmt.Errorf("gateway %s: %w", g.Name, err)
	}
	s.gateways[g.Name] = &gatewayBinding{config: g.Source, collection: b}
	return nil
}

// Prevent edits of gateway-owned records and serialize manual directory
// mutations with gateway reconciliation. GETs remain independent snapshots.
func (s *Server) directoryHandler() http.Handler {
	dir := s.registry.Handler(nil)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet || r.Method == http.MethodHead {
			dir.ServeHTTP(w, r)
			return
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		if raw, ok := strings.CutPrefix(r.URL.EscapedPath(), "/things/"); ok {
			id, err := url.PathUnescape(raw)
			if err == nil && s.owners[id] != "" {
				fail(w, http.StatusConflict, "This Thing is managed by its gateway. Synchronize the source instead.")
				return
			}
		}
		dir.ServeHTTP(w, r)
	})
}

type gatewayStatus struct {
	Name     string   `json:"name"`
	URL      string   `json:"url"`
	Count    int      `json:"count"`
	IDs      []string `json:"ids"`
	LastSync string   `json:"last_sync,omitempty"`
	Error    string   `json:"error,omitempty"`
	Skipped  int      `json:"skipped"`
}

func (s *Server) gatewayList(w http.ResponseWriter, _ *http.Request) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	list := make([]gatewayStatus, 0, len(s.gateways))
	ids := make(map[string][]string)
	for id, name := range s.owners {
		ids[name] = append(ids[name], id)
	}
	for name, g := range s.gateways {
		owned := ids[name]
		sort.Strings(owned)
		list = append(list, gatewayStatus{Name: name, URL: g.collection.address, Count: len(owned), IDs: owned, LastSync: g.lastSync, Error: g.lastError, Skipped: g.skipped})
	}
	sort.Slice(list, func(i, j int) bool { return list[i].Name < list[j].Name })
	respond(w, http.StatusOK, list)
}

func (s *Server) syncGateway(w http.ResponseWriter, r *http.Request) {
	result, status, message := s.sync(r.Context(), r.PathValue("name"))
	if status != http.StatusOK {
		fail(w, status, message)
		return
	}
	respond(w, status, result)
}

// RunGatewaySync reconciles every configured gateway immediately and at the
// supplied interval. Independent workers isolate slow/unavailable gateways.
// Cancellation stops all workers; callers should run this once per server.
func (s *Server) RunGatewaySync(ctx context.Context, interval time.Duration) {
	if interval <= 0 {
		interval = 30 * time.Second
	}
	var wg sync.WaitGroup
	for name := range s.gateways {
		wg.Add(1)
		go func(name string) {
			defer wg.Done()
			for ctx.Err() == nil {
				_, _, _ = s.sync(ctx, name)
				timer := time.NewTimer(interval)
				select {
				case <-ctx.Done():
					timer.Stop()
					return
				case <-timer.C:
				}
			}
		}(name)
	}
	wg.Wait()
}

func (s *Server) sync(ctx context.Context, name string) (result map[string]int, status int, message string) {
	g := s.gateways[name]
	if g == nil {
		return nil, http.StatusNotFound, "Unknown gateway."
	}
	if !g.mu.TryLock() {
		return nil, http.StatusConflict, "Gateway synchronization already running."
	}
	defer g.mu.Unlock()
	defer func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		g.lastError = message
		if status == http.StatusOK {
			g.lastSync = time.Now().UTC().Format(time.RFC3339)
			g.skipped = result["skipped"]
		}
	}()
	items, skipped, err := g.enumerate(ctx)
	if err != nil {
		return nil, http.StatusBadGateway, "Gateway collection unavailable or invalid."
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var upserts []*td.Description
	next := make(map[string]binding, len(items))
	for _, item := range items {
		owner := s.owners[item.id]
		if owner != "" && owner != name {
			return nil, http.StatusConflict, "Thing ID is managed by another gateway."
		}
		if owner == "" {
			_, bound := s.sources[item.id]
			_, registered, err := s.registry.Lookup(item.id)
			if err != nil || bound || registered {
				return nil, http.StatusConflict, "Thing ID conflicts with a manually registered or configured Thing."
			}
		}
		next[item.id] = item.binding
		upserts = append(upserts, item.desc)
	}
	var removes []string
	if skipped == 0 {
		for id, owner := range s.owners {
			if _, present := next[id]; owner == name && !present {
				removes = append(removes, id)
			}
		}
	}
	if err := s.registry.ApplyBatch(upserts, removes); err != nil {
		return nil, http.StatusConflict, "Registry capacity or description validation failed."
	}
	for id, b := range next {
		s.sources[id], s.owners[id] = b, name
	}
	for _, id := range removes {
		delete(s.sources, id)
		delete(s.owners, id)
	}
	return map[string]int{"imported": len(items), "removed": len(removes), "skipped": skipped}, http.StatusOK, ""
}

type gatewayItem struct {
	id      string
	desc    *td.Description
	binding binding
}

func (g *gatewayBinding) enumerate(ctx context.Context) ([]gatewayItem, int, error) {
	// Use the very same IP/TLS/path/credential policy as device operations.
	// Only the configured collection URL is requested, never a returned link.
	ctx = context.WithValue(ctx, operationKey{}, readProperty)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, g.collection.address, nil)
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("Accept", "application/ld+json, application/json")
	if g.config.Bearer != "" {
		req.Header.Set("Authorization", "Bearer "+g.config.Bearer)
	}
	client := *g.collection.client.HTTPClient
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := client.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()
	media, _, err := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if resp.StatusCode != 200 || err != nil || (media != "application/ld+json" && media != "application/json") || resp.Header.Get("Link") != "" {
		return nil, 0, errors.New("invalid or paginated collection")
	}
	skipped := 0
	if value := resp.Header.Get("X-WoT-Skipped"); value != "" {
		skipped, err = strconv.Atoi(value)
		if err != nil || skipped < 0 {
			return nil, 0, errors.New("invalid skipped count")
		}
	}
	const limit = 16 << 20
	raw, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil || len(raw) > limit || (len(g.collection.credentialJSON) != 0 && bytes.Contains(raw, g.collection.credentialJSON)) {
		return nil, 0, errors.New("invalid collection size or credential")
	}
	var descriptions []json.RawMessage
	if err := json.Unmarshal(raw, &descriptions); err != nil || descriptions == nil || len(descriptions) > 1024 {
		return nil, 0, errors.New("expected bounded TD array")
	}
	items := make([]gatewayItem, 0, len(descriptions))
	seen := make(map[string]bool)
	for _, raw := range descriptions {
		d, err := td.Parse(raw)
		if err != nil {
			return nil, 0, err
		}
		if err := d.ValidateStrict(); err != nil {
			return nil, 0, err
		}
		var id string
		if err := d.Get("id", &id); err != nil || seen[id] {
			return nil, 0, errors.New("missing or duplicate Thing ID")
		}
		seen[id] = true
		address, err := childAddress(g.collection.address, d)
		if err != nil {
			return nil, 0, err
		}
		source := g.config
		source.ID, source.URL = id, address
		b, err := bind(source)
		if err != nil {
			return nil, 0, err
		}
		// Share the underlying pinned connection pool, retaining the exact
		// child-specific path and method policy in each binding wrapper.
		transport := b.client.HTTPClient.Transport.(allowedTransport)
		transport.next = g.collection.client.HTTPClient.Transport.(allowedTransport).next
		b.client.HTTPClient.Transport = transport
		liveTransport := b.liveClient.HTTPClient.Transport.(allowedTransport)
		liveTransport.next = g.collection.liveClient.HTTPClient.Transport.(allowedTransport).next
		b.liveClient.HTTPClient.Transport = liveTransport
		items = append(items, gatewayItem{id: id, desc: d, binding: b})
	}
	return items, skipped, nil
}

func childAddress(collection string, d *td.Description) (string, error) {
	parent, err := url.Parse(collection)
	if err != nil {
		return "", err
	}
	var links []td.Object
	if err := d.Get("links", &links); err != nil {
		return "", errors.New("missing self link")
	}
	var address string
	for _, link := range links {
		var rel, href string
		if link.Get("rel", &rel) != nil || rel != "self" {
			continue
		}
		if address != "" || link.Get("href", &href) != nil {
			return "", errors.New("ambiguous self link")
		}
		u, err := url.Parse(href)
		if err != nil || !safeAddress(u) || u.Scheme != parent.Scheme || !strings.EqualFold(u.Hostname(), parent.Hostname()) || port(u) != port(parent) {
			return "", errPolicy
		}
		segment, ok := strings.CutPrefix(u.Path, strings.TrimSuffix(parent.Path, "/")+"/")
		if !ok || segment == "" || strings.Contains(segment, "/") {
			return "", errPolicy
		}
		address = u.String()
	}
	if address == "" {
		return "", errors.New("missing self link")
	}
	return address, nil
}
