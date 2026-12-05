// Package directory implements a bounded, in-memory HTTP Things API.
package directory

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync"

	"github.com/lsongdev/wot-go/td"
)

const maxTD = 1 << 20
const maxCollection = 16 << 20
const maxEntries = 1024

// Server stores descriptions, not live device state. The zero value is usable.
// For production use supply authentication/authorization middleware and TLS.
type Server struct {
	mu      sync.RWMutex
	entries map[string]json.RawMessage
	size    int
}

// Handler returns a Things API handler mounted at /things. The optional
// authorize callback must enforce read/write permissions for each request.
func (s *Server) Handler(authorize func(*http.Request) error) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if authorize != nil && authorize(r) != nil {
			problem(w, r, http.StatusForbidden, "access denied")
			return
		}
		if r.URL.RawQuery != "" {
			problem(w, r, http.StatusBadRequest, "query options not supported")
			return
		}
		p := r.URL.EscapedPath()
		if p == "/things" {
			switch r.Method {
			case http.MethodGet, http.MethodHead:
				s.list(w, r)
			case http.MethodPost:
				s.put(w, r, "", true)
			default:
				w.Header().Set("Allow", "GET, HEAD, POST")
				problem(w, r, 405, "method not allowed")
			}
			return
		}
		encoded, ok := strings.CutPrefix(p, "/things/")
		if !ok || encoded == "" || strings.Contains(encoded, "/") {
			problem(w, r, 404, "unknown endpoint")
			return
		}
		id, err := url.PathUnescape(encoded)
		if err != nil || !validID(id) {
			problem(w, r, 400, "invalid Thing ID")
			return
		}
		switch r.Method {
		case http.MethodGet, http.MethodHead:
			s.get(w, r, id)
		case http.MethodPut:
			s.put(w, r, id, false)
		case http.MethodPatch:
			s.patch(w, r, id)
		case http.MethodDelete:
			s.remove(w, r, id)
		default:
			w.Header().Set("Allow", "GET, HEAD, PUT, PATCH, DELETE")
			problem(w, r, 405, "method not allowed")
		}
	})
}

func validID(id string) bool {
	u, err := url.Parse(id)
	return err == nil && u.IsAbs() && len(id) <= 4096
}

func location(id string) string { return "/things/" + url.PathEscape(id) }

func problem(w http.ResponseWriter, r *http.Request, code int, detail string) {
	w.Header().Set("Content-Type", "application/problem+json")
	w.WriteHeader(code)
	if r.Method != http.MethodHead {
		_ = json.NewEncoder(w).Encode(map[string]any{"type": "about:blank", "title": http.StatusText(code), "status": code, "detail": detail})
	}
}

func readObject(w http.ResponseWriter, r *http.Request, patch bool) (td.Object, bool) {
	media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || (patch && media != "application/merge-patch+json") || (!patch && media != td.MediaType && media != "application/json") {
		problem(w, r, 415, "unsupported content type")
		return nil, false
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxTD))
	if err != nil {
		var limit *http.MaxBytesError
		if errors.As(err, &limit) {
			problem(w, r, 413, "description too large")
		} else {
			problem(w, r, 400, "invalid request body")
		}
		return nil, false
	}
	o, err := td.DecodeObject(raw)
	if err != nil {
		problem(w, r, 400, "expected JSON object")
		return nil, false
	}
	return o, true
}

func encodeTD(o td.Object, id string) ([]byte, error) {
	d := td.Description{Object: o}
	var actual string
	if err := d.Get("id", &actual); err != nil || actual != id {
		return nil, errors.New("id must match resource")
	}
	if _, ok := o["registration"]; ok {
		return nil, errors.New("registration metadata and expiry are not supported")
	}
	if err := d.ValidateStrict(); err != nil {
		return nil, err
	}
	raw, err := json.Marshal(d)
	if err != nil || len(raw) > maxTD {
		return nil, errors.New("description too large or invalid")
	}
	return raw, nil
}

func uuid() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("urn:uuid:%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:]), nil
}

func (s *Server) put(w http.ResponseWriter, r *http.Request, id string, anonymous bool) {
	o, ok := readObject(w, r, false)
	if !ok {
		return
	}
	if anonymous {
		if _, ok := o["id"]; ok {
			problem(w, r, 400, "POST requires an anonymous TD")
			return
		}
		var err error
		id, err = uuid()
		if err != nil {
			problem(w, r, 500, "identifier generation failed")
			return
		}
		if err := o.Set("id", id); err != nil {
			problem(w, r, 500, "identifier generation failed")
			return
		}
	}
	raw, err := encodeTD(o, id)
	if err != nil {
		problem(w, r, 400, "invalid TD or identifier")
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	old, exists := s.entries[id]
	if anonymous && exists {
		problem(w, r, 409, "identifier collision")
		return
	}
	if !s.save(id, old, raw) {
		problem(w, r, 507, "directory capacity exceeded")
		return
	}
	if exists {
		w.WriteHeader(204)
		return
	}
	w.Header().Set("Location", location(id))
	w.WriteHeader(201)
}

// save requires the write lock.
func (s *Server) save(id string, old, raw []byte) bool {
	if (old == nil && len(s.entries) >= maxEntries) || s.size-len(old)+len(raw) > maxCollection {
		return false
	}
	if s.entries == nil {
		s.entries = make(map[string]json.RawMessage)
	}
	s.entries[id] = raw
	s.size += len(raw) - len(old)
	return true
}

func (s *Server) get(w http.ResponseWriter, r *http.Request, id string) {
	raw, ok := s.lookup(id)
	if !ok {
		problem(w, r, 404, "unknown Thing")
		return
	}
	reply(w, r, td.MediaType, raw)
}

// Lookup returns an independent snapshot for an in-process consumer. It
// performs no network access and confers no trust in the description.
func (s *Server) Lookup(id string) (*td.Description, bool, error) {
	raw, ok := s.lookup(id)
	if !ok {
		return nil, false, nil
	}
	d, err := td.Parse(raw)
	return d, true, err
}

func (s *Server) lookup(id string) (json.RawMessage, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	raw, ok := s.entries[id]
	return raw, ok
}

func (s *Server) list(w http.ResponseWriter, r *http.Request) {
	s.mu.RLock()
	ids := make([]string, 0, len(s.entries))
	for id := range s.entries {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	raw := make([]json.RawMessage, 0, len(ids))
	for _, id := range ids {
		raw = append(raw, s.entries[id])
	}
	s.mu.RUnlock()
	body, err := json.Marshal(raw)
	if err != nil {
		problem(w, r, 500, "encoding failed")
		return
	}
	reply(w, r, "application/ld+json", body)
}

func reply(w http.ResponseWriter, r *http.Request, media string, raw []byte) {
	w.Header().Set("Content-Type", media)
	w.Header().Set("Content-Length", fmt.Sprint(len(raw)))
	w.WriteHeader(200)
	if r.Method != http.MethodHead {
		_, _ = w.Write(raw)
	}
}

func (s *Server) remove(w http.ResponseWriter, r *http.Request, id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	old, ok := s.entries[id]
	if !ok {
		problem(w, r, 404, "unknown Thing")
		return
	}
	s.size -= len(old)
	delete(s.entries, id)
	w.WriteHeader(204)
}

func (s *Server) patch(w http.ResponseWriter, r *http.Request, id string) {
	p, ok := readObject(w, r, true)
	if !ok {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	old, ok := s.entries[id]
	if !ok {
		problem(w, r, 404, "unknown Thing")
		return
	}
	o, err := td.DecodeObject(old)
	if err != nil {
		problem(w, r, 500, "stored TD invalid")
		return
	}
	if err := merge(o, p, 0); err != nil {
		problem(w, r, 400, "invalid merge patch")
		return
	}
	raw, err := encodeTD(o, id)
	if err != nil {
		problem(w, r, 400, "invalid resulting TD")
		return
	}
	if !s.save(id, old, raw) {
		problem(w, r, 507, "directory capacity exceeded")
		return
	}
	w.WriteHeader(204)
}

func merge(o, p td.Object, depth int) error {
	if depth > 64 {
		return errors.New("merge patch nesting exceeds limit")
	}
	for k, v := range p {
		if bytes.Equal(bytes.TrimSpace(v), []byte("null")) {
			delete(o, k)
			continue
		}
		child, err := td.DecodeObject(v)
		if err != nil {
			o[k] = v
			continue
		}
		target, err := td.DecodeObject(o[k])
		if err != nil {
			target = make(td.Object)
		}
		if err := merge(target, child, depth+1); err != nil {
			return err
		}
		if err := o.Set(k, target); err != nil {
			return err
		}
	}
	return nil
}
