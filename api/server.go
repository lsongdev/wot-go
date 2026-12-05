// Package api composes the standard Things directory with operator-authorized
// interactions. Registering a description never initiates a device request.
package api

import (
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	wot "github.com/lsongdev/wot-go"
	"github.com/lsongdev/wot-go/directory"
	"github.com/lsongdev/wot-go/td"
)

type Server struct {
	mu        sync.RWMutex
	registry  directory.Server
	sources   map[string]binding
	gateways  map[string]*gatewayBinding
	owners    map[string]string
	token     string
	handler   http.Handler
	liveSlots chan struct{}
}

// New builds a bounded, in-memory registry. With an empty management token
// the directory is read-only and no device sources may be configured.
func New(token string, sources []Source) (*Server, error) {
	return NewWithGateways(token, sources, nil)
}

// NewWithGateways also accepts explicitly authorized gateway collections.
func NewWithGateways(token string, sources []Source, gateways []GatewaySource) (*Server, error) {
	if strings.TrimSpace(token) != token || (token == "" && len(sources)+len(gateways) > 0) {
		return nil, errors.New("device sources require a nonempty management token")
	}
	s := &Server{liveSlots: make(chan struct{}, 128), token: token, sources: make(map[string]binding), gateways: make(map[string]*gatewayBinding), owners: make(map[string]string)}
	for i, source := range sources {
		if source.Bearer != "" && source.Bearer == token {
			return nil, errors.New("management and device tokens must differ")
		}
		if _, exists := s.sources[source.ID]; exists {
			return nil, fmt.Errorf("duplicate source at index %d", i)
		}
		b, err := bind(source)
		if err != nil {
			return nil, fmt.Errorf("source %d: %w", i, err)
		}
		s.sources[source.ID] = b
	}

	for _, gateway := range gateways {
		if err := s.addGateway(gateway); err != nil {
			return nil, err
		}
	}
	mux := http.NewServeMux()
	dir := s.directoryHandler()
	mux.Handle("/things", dir)
	mux.Handle("/things/", dir)
	mux.HandleFunc("GET /api/gateways", s.gatewayList)
	mux.HandleFunc("POST /api/gateways/{name}/sync", s.syncGateway)
	mux.HandleFunc("GET /api/sources", s.sourceGroups)
	mux.HandleFunc("GET /api/things/{id}", s.status)
	mux.HandleFunc("GET /api/things/{id}/live", s.live)
	mux.HandleFunc("GET /api/things/{id}/properties/{name}", s.interact(td.Properties, readProperty))
	mux.HandleFunc("HEAD /api/things/{id}/properties/{name}", func(w http.ResponseWriter, _ *http.Request) {
		fail(w, http.StatusMethodNotAllowed, "Use GET to read a property.")
	})
	mux.HandleFunc("PUT /api/things/{id}/properties/{name}", s.interact(td.Properties, writeProperty))
	mux.HandleFunc("POST /api/things/{id}/actions/{name}", s.interact(td.Actions, invokeAction))
	mux.HandleFunc("/api/", func(w http.ResponseWriter, _ *http.Request) { fail(w, http.StatusNotFound, "Unknown operation.") })
	s.handler = mux
	return s, nil
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if !sameRequestOrigin(r) {
		fail(w, http.StatusForbidden, "Cross-origin requests are forbidden.")
		return
	}
	if s.token != "" {
		supplied, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		if !ok || subtle.ConstantTimeCompare([]byte(supplied), []byte(s.token)) != 1 {
			fail(w, http.StatusUnauthorized, "Enter the management token.")
			return
		}
	} else if r.Method != http.MethodGet && r.Method != http.MethodHead {
		fail(w, http.StatusForbidden, "Set a management token to enable changes.")
		return
	}
	s.handler.ServeHTTP(w, r)
}

func sameRequestOrigin(r *http.Request) bool {
	switch r.Header.Get("Sec-Fetch-Site") {
	case "cross-site", "same-site":
		return false
	}
	origin := r.Header.Get("Origin")
	if origin == "" {
		return true
	}
	u, err := url.Parse(origin)
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	return err == nil && u.Scheme == scheme && strings.EqualFold(u.Host, r.Host) &&
		u.Path == "" && u.RawPath == "" && u.Opaque == "" && u.User == nil && u.RawQuery == "" && !u.ForceQuery && u.Fragment == ""
}

// sourceGroups returns configured Thing IDs and their gateway origin.
func (s *Server) sourceGroups(w http.ResponseWriter, _ *http.Request) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	groups := make(map[string]string, len(s.sources))
	for id, source := range s.sources {
		address, _ := url.Parse(source.address) // validated by bind
		groups[id] = address.Scheme + "://" + address.Host
	}
	respond(w, http.StatusOK, groups)
}

func (s *Server) status(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	s.mu.RLock()
	defer s.mu.RUnlock()
	_, exists, err := s.registry.Lookup(id)
	if err != nil {
		fail(w, 500, "Stored description is invalid.")
		return
	}
	if !exists {
		fail(w, 404, "Thing is not registered.")
		return
	}
	_, enabled := s.sources[id]
	respond(w, http.StatusOK, map[string]bool{"enabled": enabled})
}

func (s *Server) interact(kind td.Kind, op operation) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, name := r.PathValue("id"), r.PathValue("name")
		s.mu.RLock()
		desc, exists, err := s.registry.Lookup(id)
		b, allowed := s.sources[id]
		s.mu.RUnlock()
		if err != nil {
			fail(w, 500, "Stored description is invalid.")
			return
		}
		if !exists {
			fail(w, 404, "Thing is not registered.")
			return
		}
		if !allowed {
			fail(w, 403, "No operator-approved source is configured for this Thing.")
			return
		}

		affordances, err := desc.Affordances(kind)
		if err != nil {
			fail(w, 400, "Invalid interaction description.")
			return
		}
		a, exists := affordances[name]
		if !exists {
			fail(w, 404, "Interaction is not described.")
			return
		}
		var readOnly, writeOnly bool
		_ = a.Get("readOnly", &readOnly)
		_ = a.Get("writeOnly", &writeOnly)
		if (op == writeProperty && readOnly) || (op == readProperty && writeOnly) {
			fail(w, 405, "This property does not support that operation.")
			return
		}
		var input any
		if op != readProperty {
			if !readInput(w, r, &input) {
				return
			}
			schema := a
			if op == invokeAction {
				schema = nil
				if _, declared := a["input"]; declared {
					if err := a.Get("input", &schema); err != nil {
						fail(w, 400, "Invalid action input description.")
						return
					}
				}
			}
			if (schema == nil && input != nil) || (schema != nil && (td.DataSchema{Object: schema}).ValidateValue(input) != nil) {
				fail(w, 400, "Value does not match the Thing description.")
				return
			}
		}

		thing, err := b.client.ConsumeDescription(b.address, desc)
		if err != nil {
			fail(w, 403, "The Thing description is incompatible with its approved source.")
			return
		}
		ctx, cancel := context.WithTimeout(context.WithValue(r.Context(), operationKey{}, op), 8*time.Second)
		defer cancel()
		var value any
		switch op {
		case readProperty:
			value, err = thing.ReadProperty(ctx, name)
		case writeProperty:
			err = thing.WriteProperty(ctx, name, input)
		case invokeAction:
			value, err = thing.InvokeAction(ctx, name, input)
		}
		if err != nil {
			var upstream *wot.HTTPError
			switch {
			case errors.Is(err, errPolicy):
				fail(w, 403, "The Thing form is outside the approved source or method.")
			case errors.Is(err, context.DeadlineExceeded):
				fail(w, 504, "The device did not respond in time.")
			case errors.As(err, &upstream):
				fail(w, 502, fmt.Sprintf("The device returned HTTP %d.", upstream.StatusCode))
			default:
				fail(w, 502, "The device is unreachable or has no compatible interaction form.")
			}
			return
		}
		if op == writeProperty {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		body, err := json.Marshal(map[string]any{"value": value})
		if err != nil || (len(b.credentialJSON) != 0 && bytes.Contains(body, b.credentialJSON)) {
			fail(w, 502, "The device returned a response that cannot be displayed.")
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(body)
	}
}

func readInput(w http.ResponseWriter, r *http.Request, dst *any) bool {
	media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || media != "application/json" {
		fail(w, 415, "Use application/json for the value.")
		return false
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10))
	dec.UseNumber()
	if err := dec.Decode(dst); err != nil {
		fail(w, 400, "Expected a single JSON value of at most 64 KiB.")
		return false
	}
	if dec.Decode(new(any)) != io.EOF {
		fail(w, 400, "Expected a single JSON value of at most 64 KiB.")
		return false
	}
	return true
}

func fail(w http.ResponseWriter, code int, message string) {
	respond(w, code, map[string]string{"error": message})
}

func respond(w http.ResponseWriter, code int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(value)
}
