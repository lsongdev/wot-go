package wot

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sync"
	"time"

	"github.com/lsongdev/wot-go/td"
)

const streamQueue = 16
const streamLimit = 64

type streamListener struct {
	queue chan []byte
	done  chan struct{}
}

type eventStream struct {
	mu        sync.Mutex
	listeners map[*streamListener]struct{}
	name      string
	schema    td.Object
}

func newEventStream(name string, schema td.Object) *eventStream {
	return &eventStream{name: name, schema: schema, listeners: make(map[*streamListener]struct{})}
}

// EnableObservation adds an SSE form to a previously registered readable
// property. Call before creating the HTTP handler.
func (e *Exposer) EnableObservation(name string) error {
	a, ok := e.props[name]
	if !ok {
		return fmt.Errorf("wot: unknown property %q", name)
	}
	var writeOnly bool
	if err := a.Get("writeOnly", &writeOnly); err != nil {
		return err
	}
	if writeOnly {
		return errors.New("wot: cannot observe a write-only property")
	}
	key := "properties/" + name
	if _, ok := e.streams[key]; ok {
		return errors.New("wot: property is already observable")
	}
	u, err := e.endpoint("properties", name)
	if err != nil {
		return err
	}
	u.Path += "/observe"
	copy, err := cloneObject(a)
	if err != nil {
		return err
	}
	var forms []td.Object
	if err := copy.Get("forms", &forms); err != nil {
		return err
	}
	form := make(td.Object)
	if err := form.Set("href", u.String()); err != nil {
		return err
	}
	if err := form.Set("op", []td.Operation{td.ObserveProperty, td.UnobserveProperty}); err != nil {
		return err
	}
	if err := form.Set("subprotocol", "sse"); err != nil {
		return err
	}
	if err := form.Set("contentType", "application/json"); err != nil {
		return err
	}
	if err := copy.Set("forms", append(forms, form)); err != nil {
		return err
	}
	if err := copy.Set("observable", true); err != nil {
		return err
	}
	stream := newEventStream(name, copy)
	e.props[name] = copy
	e.streams[key] = stream
	e.routes[u.Path] = map[string]http.HandlerFunc{http.MethodGet: stream.serve}
	return nil
}

// AddEvent registers a JSON SSE event with optional data schema and metadata.
// Event subscription/cancellation inputs are not supported.
func (e *Exposer) AddEvent(name string, affordance td.Object) error {
	if _, ok := e.events[name]; ok {
		return fmt.Errorf("wot: duplicate event %q", name)
	}
	u, err := e.endpoint("events", name)
	if err != nil {
		return err
	}
	a, err := cloneObject(affordance)
	if err != nil {
		return err
	}
	for _, key := range []string{"forms", "uriVariables", "subscription", "cancellation"} {
		if _, ok := a[key]; ok {
			return fmt.Errorf("wot: event %s is not supported", key)
		}
	}
	var schema td.Object
	if _, ok := a["data"]; ok {
		if err := a.Get("data", &schema); err != nil {
			return err
		}
		if err := td.ValidateDataSchema(schema); err != nil {
			return err
		}
	}
	if err := a.Set("forms", []map[string]any{
		{"href": u.String(), "op": []td.Operation{td.SubscribeEvent, td.UnsubscribeEvent}, "subprotocol": "sse", "contentType": "application/json"},
	}); err != nil {
		return err
	}
	stream := newEventStream(name, schema)
	e.events[name] = a
	e.streams["events/"+name] = stream
	e.routes[u.Path] = map[string]http.HandlerFunc{http.MethodGet: stream.serve}
	return nil
}

// PublishProperty reports a confirmed device state change. It does not write
// device state. Publication is safe concurrently after registration.
func (e *Exposer) PublishProperty(name string, value any) error {
	return e.publish("properties/"+name, value)
}

// EmitEvent reports a device event. For an event without a declared data
// schema pass nil. Events are live only; disconnected clients miss them.
func (e *Exposer) EmitEvent(name string, value any) error {
	return e.publish("events/"+name, value)
}

func (e *Exposer) publish(key string, value any) error {
	stream, ok := e.streams[key]
	if !ok {
		return fmt.Errorf("wot: unknown stream %q", key)
	}
	return stream.publish(value)
}

func (s *eventStream) publish(value any) error {
	raw, err := json.Marshal(value)
	if err != nil {
		return err
	}
	if len(raw)+1 > maxEvent {
		return errors.New("wot: SSE payload exceeds size limit")
	}
	if s.schema != nil {
		if _, err := validatedValue(raw, s.schema); err != nil {
			return err
		}
	} else if string(raw) != "null" {
		return errors.New("wot: event has no declared data schema")
	}
	message := []byte(fmt.Sprintf("event: %s\ndata: %s\n\n", s.name, raw))
	s.mu.Lock()
	defer s.mu.Unlock()
	for listener := range s.listeners {
		select {
		case listener.queue <- message:
		default:
			// Disconnect instead of silently dropping individual events.
			delete(s.listeners, listener)
			close(listener.done)
		}
	}
	return nil
}

func (s *eventStream) addListener() (*streamListener, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.listeners) >= streamLimit {
		return nil, false
	}
	l := &streamListener{queue: make(chan []byte, streamQueue), done: make(chan struct{})}
	s.listeners[l] = struct{}{}
	return l, true
}

func (s *eventStream) removeListener(l *streamListener) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.listeners[l]; ok {
		delete(s.listeners, l)
		close(l.done)
	}
}

func (s *eventStream) serve(w http.ResponseWriter, r *http.Request) {
	listener, ok := s.addListener()
	if !ok {
		fail(w, http.StatusServiceUnavailable)
		return
	}
	defer s.removeListener(listener)
	controller := http.NewResponseController(w)
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache, no-store")
	w.Header().Set("X-Accel-Buffering", "no")
	write := func(message []byte) error {
		if err := controller.SetWriteDeadline(time.Now().Add(10 * time.Second)); err != nil && !errors.Is(err, http.ErrNotSupported) {
			return err
		}
		if _, err := w.Write(message); err != nil {
			return err
		}
		if err := controller.Flush(); err != nil {
			return err
		}
		// Avoid expiring an idle connection between heartbeats.
		_ = controller.SetWriteDeadline(time.Time{})
		return nil
	}
	if err := write([]byte(": connected\n\n")); err != nil {
		return
	}
	heartbeat := time.NewTicker(15 * time.Second)
	defer heartbeat.Stop()
	for {
		select {
		case <-listener.done:
			return
		case <-r.Context().Done():
			return
		default:
		}
		select {
		case <-r.Context().Done():
			return
		case <-listener.done:
			return
		case message := <-listener.queue:
			if err := write(message); err != nil {
				return
			}
		case <-heartbeat.C:
			if err := write([]byte(": heartbeat\n\n")); err != nil {
				return
			}
		}
	}
}
