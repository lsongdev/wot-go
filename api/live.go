package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"sync"
	"time"

	wot "github.com/lsongdev/wot-go"
	"github.com/lsongdev/wot-go/td"
)

const maxLiveAffordances = 32

type liveTarget struct {
	Kind string `json:"kind"`
	Name string `json:"name"`
}

type liveMessage struct {
	liveTarget
	Status string `json:"status"`
	Value  any    `json:"value"`
}

func liveTargets(d *td.Description) []liveTarget {
	out := make([]liveTarget, 0)
	for _, kind := range []td.Kind{td.Properties, td.Events} {
		a, err := d.Affordances(kind)
		if err != nil {
			continue
		}
		for name, obj := range a {
			op := td.ObserveProperty
			if kind == td.Events {
				op = td.SubscribeEvent
				if _, exists := obj["subscription"]; exists {
					continue
				}
			} else {
				var writeOnly bool
				_ = obj.Get("writeOnly", &writeOnly)
				if writeOnly {
					continue
				}
			}
			forms, err := obj.Forms()
			if err != nil {
				continue
			}
			for _, f := range forms {
				var protocol string
				_ = f.Object.Get("subprotocol", &protocol)
				ops, err := f.Operations(kind, obj)
				if err != nil || protocol != "sse" {
					continue
				}
				for _, candidate := range ops {
					if candidate == op {
						out = append(out, liveTarget{Kind: string(kind), Name: name})
						break
					}
				}
				if len(out) > 0 && out[len(out)-1] == (liveTarget{Kind: string(kind), Name: name}) {
					break
				}
			}
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Kind == out[j].Kind {
			return out[i].Name < out[j].Name
		}
		return out[i].Kind < out[j].Kind
	})
	return out
}

// live multiplexes the SDK's dedicated SSE subscriptions into one authenticated
// same-origin stream. No URL or upstream credentials come from the browser.
func (s *Server) live(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		fail(w, 405, "Use GET for live subscriptions.")
		return
	}
	id := r.PathValue("id")
	s.mu.RLock()
	d, exists, err := s.registry.Lookup(id)
	b, allowed := s.sources[id]
	s.mu.RUnlock()
	if err != nil || !exists {
		fail(w, 404, "Thing is not registered.")
		return
	}
	if !allowed {
		fail(w, 403, "No approved source.")
		return
	}
	targets := liveTargets(d)
	if len(targets) == 0 {
		fail(w, 422, "No supported SSE affordances.")
		return
	}
	// Fail explicitly rather than silently omitting event subscriptions.
	if len(targets) > maxLiveAffordances {
		fail(w, 422, "Too many SSE affordances for this view.")
		return
	}
	count := 0
	defer func() {
		for i := 0; i < count; i++ {
			<-s.liveSlots
		}
	}()
	for range targets {
		select {
		case s.liveSlots <- struct{}{}:
			count++
		default:
			fail(w, 503, "Live subscription capacity reached.")
			return
		}
	}
	thing, err := b.liveClient.ConsumeDescription(b.address, d)
	if err != nil {
		fail(w, 403, "Incompatible source.")
		return
	}
	snapshot, err := json.Marshal(d)
	if err != nil {
		fail(w, 500, "Invalid description.")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Minute)
	ctx = context.WithValue(ctx, operationKey{}, observe)
	var wg sync.WaitGroup
	defer func() { cancel(); wg.Wait() }()
	queue := make(chan liveMessage, 32)
	send := func(m liveMessage) bool {
		select {
		case queue <- m:
			return true
		case <-ctx.Done():
			return false
		default:
			// A stalled downstream must not cause unbounded buffering or
			// silent event loss. Close the stream and let the client resync.
			cancel()
			return false
		}
	}
	for _, target := range targets {
		wg.Add(1)
		go func(target liveTarget) {
			defer wg.Done()
			retry := time.Second
			for ctx.Err() == nil {
				var sub *wot.Subscription
				var err error
				if target.Kind == string(td.Properties) {
					sub, err = thing.ObserveProperty(ctx, target.Name)
				} else {
					sub, err = thing.SubscribeEvent(ctx, target.Name)
				}
				if err == nil {
					if !send(liveMessage{liveTarget: target, Status: "connected"}) {
						sub.Close()
						return
					}
					for {
						value, err := sub.Next()
						if err != nil {
							break
						}
						retry = time.Second
						if !send(liveMessage{liveTarget: target, Status: "value", Value: value}) {
							sub.Close()
							return
						}
					}
					sub.Close()
				}
				if ctx.Err() != nil || !send(liveMessage{liveTarget: target, Status: "disconnected"}) {
					return
				}
				timer := time.NewTimer(retry)
				select {
				case <-ctx.Done():
					timer.Stop()
					return
				case <-timer.C:
				}
				retry = min(retry*2, 30*time.Second)
			}
		}(target)
	}
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	rc := http.NewResponseController(w)
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("X-Accel-Buffering", "no")
	write := func(data []byte) bool {
		_ = rc.SetWriteDeadline(time.Now().Add(5 * time.Second))
		if _, err := w.Write(data); err != nil {
			return false
		}
		err := rc.Flush()
		_ = rc.SetWriteDeadline(time.Time{})
		return err == nil
	}
	if !write([]byte(": live\n\n")) {
		return
	}
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	// Also terminate subscriptions when the registered description or its
	// approved address changes. Identical periodic syncs must not restart it.
	current := func() bool {
		s.mu.RLock()
		defer s.mu.RUnlock()
		latest, ok, err := s.registry.Lookup(id)
		source, bound := s.sources[id]
		if err != nil || !ok || !bound || source.address != b.address {
			return false
		}
		raw, err := json.Marshal(latest)
		return err == nil && bytes.Equal(raw, snapshot)
	}
	emit := func(m liveMessage) bool {
		if !current() {
			write([]byte("data: {\"status\":\"changed\"}\n\n"))
			return false
		}
		raw, err := json.Marshal(m)
		if err != nil || len(raw) > 512<<10 || (len(b.credentialJSON) != 0 && bytes.Contains(raw, b.credentialJSON)) {
			return false
		}
		return write(fmt.Appendf(nil, "data: %s\n\n", raw))
	}
	for {
		select {
		case <-ctx.Done():
			return
		case m := <-queue:
			if !emit(m) {
				return
			}
		case <-done:
			for {
				select {
				case m := <-queue:
					if !emit(m) {
						return
					}
				default:
					return
				}
			}
		case <-ticker.C:
			if !current() {
				write([]byte("data: {\"status\":\"changed\"}\n\n"))
				return
			}
			if !write([]byte(": heartbeat\n\n")) {
				return
			}
		}
	}
}
