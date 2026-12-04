package wot

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"strings"

	"github.com/lsongdev/wot-go/td"
)

const maxEvent = 256 << 10

// Subscription is a live SSE connection. Next blocks until a notification,
// error or EOF; call Close to unsubscribe. Only one goroutine may call Next;
// Close may be called concurrently. There is no automatic reconnect or replay.
type Subscription struct {
	body    io.ReadCloser
	scanner *bufio.Scanner
	name    string
	schema  td.Object
}

// ObserveProperty opens a JSON SSE stream advertised by the property.
// The context controls the whole subscription lifetime.
func (t *Thing) ObserveProperty(ctx context.Context, name string) (*Subscription, error) {
	a, err := t.affordance(td.Properties, name)
	if err != nil {
		return nil, err
	}
	var writeOnly bool
	if _, ok := a["writeOnly"]; ok {
		if err := a.Get("writeOnly", &writeOnly); err != nil {
			return nil, err
		}
	}
	if writeOnly {
		return nil, errors.New("wot: cannot observe a write-only property")
	}
	return t.subscribe(ctx, td.Properties, name, a, a, td.ObserveProperty)
}

// SubscribeEvent opens an SSE stream for an event. Subscription input
// parameters are not supported by this binding.
func (t *Thing) SubscribeEvent(ctx context.Context, name string) (*Subscription, error) {
	a, err := t.affordance(td.Events, name)
	if err != nil {
		return nil, err
	}
	if _, ok := a["subscription"]; ok {
		return nil, errors.New("wot: event subscription input is not supported")
	}
	var schema td.Object
	if _, ok := a["data"]; ok {
		if err := a.Get("data", &schema); err != nil {
			return nil, err
		}
	}
	return t.subscribe(ctx, td.Events, name, a, schema, td.SubscribeEvent)
}

func (t *Thing) subscribe(ctx context.Context, kind td.Kind, name string, a, schema td.Object, op td.Operation) (*Subscription, error) {
	f, err := t.selectForm(kind, a, op)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, f.url.String(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "text/event-stream")
	if err := t.authorizeRequest(ctx, req, f); err != nil {
		return nil, err
	}
	resp, err := t.client.requestClient(true).Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return nil, &HTTPError{StatusCode: resp.StatusCode}
	}
	media, _, err := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if err != nil || media != "text/event-stream" {
		resp.Body.Close()
		return nil, errors.New("wot: expected SSE response")
	}
	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, 4096), maxEvent+1024)
	scanner.Split(splitSSELine)
	return &Subscription{body: resp.Body, scanner: scanner, name: name, schema: schema}, nil
}

// splitSSELine accepts LF, CRLF and CR, including split CRLF boundaries.
func splitSSELine(data []byte, atEOF bool) (int, []byte, error) {
	if i := bytes.IndexAny(data, "\r\n"); i >= 0 {
		n := i + 1
		if data[i] == '\r' {
			if n == len(data) && !atEOF {
				return 0, nil, nil
			}
			if n < len(data) && data[n] == '\n' {
				n++
			}
		}
		return n, data[:i], nil
	}
	if atEOF && len(data) != 0 {
		return len(data), data, nil
	}
	return 0, nil, nil
}

func (s *Subscription) Close() error {
	return s.body.Close()
}

// Next returns the next JSON notification. Unnamed messages are accepted on
// dedicated streams. Named messages for other affordances are ignored.
func (s *Subscription) Next() (any, error) {
	var data strings.Builder
	var event string
	for s.scanner.Scan() {
		line := strings.TrimPrefix(s.scanner.Text(), "\ufeff")
		if line == "" {
			if data.Len() == 0 || (event != "" && event != s.name) {
				data.Reset()
				event = ""
				continue
			}
			raw := strings.TrimSuffix(data.String(), "\n")
			if s.schema == nil {
				if raw == "" {
					return nil, nil
				}
				// An event without data schema has no declared payload constraints.
				return validatedValue([]byte(raw), make(td.Object))
			}
			return validatedValue([]byte(raw), s.schema)
		}
		if strings.HasPrefix(line, ":") {
			continue
		}
		field, value, _ := strings.Cut(line, ":")
		value = strings.TrimPrefix(value, " ")
		switch field {
		case "event":
			event = value
		case "data":
			if data.Len()+len(value)+1 > maxEvent {
				s.Close()
				return nil, fmt.Errorf("wot: SSE message exceeds size limit")
			}
			data.WriteString(value)
			data.WriteByte('\n')
		}
	}
	if err := s.scanner.Err(); err != nil {
		s.Close()
		return nil, err
	}
	s.Close()
	return nil, io.EOF
}
