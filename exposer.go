package wot

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"strings"

	"github.com/lsongdev/wot-go/td"
)

// ReadHandler, WriteHandler and ActionHandler implement device behavior.
// Handlers can be called concurrently; the application owns device state.
type ReadHandler func(context.Context) (any, error)
type WriteHandler func(context.Context, any) error
type ActionHandler func(context.Context, any) (any, error)

// Exposer builds an HTTP Thing from application handlers. Register handlers
// before calling Handler; registration is not safe for concurrent use.
type Exposer struct {
	address *url.URL
	desc    *td.Description
	props   map[string]td.Object
	actions map[string]td.Object
	routes  map[string]map[string]http.HandlerFunc
	secure  bool
	events  map[string]td.Object
	streams map[string]*eventStream
}

// NewExposer accepts an explicit public HTTP(S) URL and a TD containing
// metadata and security configuration, but no affordances or forms.
// Generated URLs do not depend on untrusted request Host headers.
func NewExposer(address string, metadata *td.Description) (*Exposer, error) {
	if metadata == nil {
		return nil, errors.New("wot: nil metadata")
	}
	u, err := url.Parse(address)
	if err != nil {
		return nil, err
	}
	if err := (&Client{}).checkURL(u); err != nil {
		return nil, err
	}
	if u.RawQuery != "" || u.ForceQuery || u.RawPath != "" {
		return nil, errors.New("wot: public URL must not contain a query or noncanonical path")
	}
	if u.Path == "" {
		u.Path = "/"
	}
	if path.Clean(u.Path) != strings.TrimSuffix(u.Path, "/") && u.Path != "/" {
		return nil, errors.New("wot: noncanonical public URL path")
	}
	raw, err := json.Marshal(metadata)
	if err != nil {
		return nil, err
	}
	d, err := td.Parse(raw)
	if err != nil {
		return nil, err
	}
	for _, name := range []string{"base", "forms", "properties", "actions", "events", "uriVariables"} {
		if _, ok := d.Object[name]; ok {
			return nil, fmt.Errorf("wot: exposer generates %s or does not support it", name)
		}
	}
	if err := d.ValidateStrict(); err != nil {
		return nil, err
	}
	names, err := d.Strings("security")
	if err != nil || len(names) != 1 {
		return nil, errors.New("wot: exposer requires exactly one security scheme")
	}
	var schemes map[string]td.Object
	if err := d.Get("securityDefinitions", &schemes); err != nil {
		return nil, err
	}
	scheme := schemes[names[0]]
	var name string
	if err := scheme.Get("scheme", &name); err != nil {
		return nil, err
	}
	switch name {
	case "nosec":
	case "basic", "bearer":
		if u.Scheme != "https" {
			return nil, errors.New("wot: authenticated exposer requires an HTTPS public URL")
		}
		if _, ok := scheme["in"]; ok {
			var location string
			if err := scheme.Get("in", &location); err != nil || location != "header" {
				return nil, errors.New("wot: only header credentials are supported")
			}
		}
	default:
		return nil, fmt.Errorf("wot: unsupported security scheme %q", name)
	}
	return &Exposer{
		address: u,
		desc:    d,
		props:   make(map[string]td.Object),
		actions: make(map[string]td.Object),
		routes:  make(map[string]map[string]http.HandlerFunc),
		secure:  name != "nosec",
		events:  make(map[string]td.Object),
		streams: make(map[string]*eventStream),
	}, nil
}

// AddProperty registers a JSON property with a read handler, write handler,
// or both. Access flags and Forms are derived from the handlers.
func (e *Exposer) AddProperty(name string, schema td.Object, read ReadHandler, write WriteHandler) error {
	if read == nil && write == nil {
		return errors.New("wot: property needs a read or write handler")
	}
	if _, exists := e.props[name]; exists {
		return fmt.Errorf("wot: duplicate property %q", name)
	}
	u, err := e.endpoint("properties", name)
	if err != nil {
		return err
	}
	a, err := cloneObject(schema)
	if err != nil {
		return err
	}
	for key, expected := range map[string]bool{"readOnly": write == nil, "writeOnly": read == nil, "observable": false} {
		if _, ok := a[key]; ok {
			var actual *bool
			if err := a.Get(key, &actual); err != nil || actual == nil || *actual != expected {
				return fmt.Errorf("wot: property %s conflicts with registered handlers", key)
			}
		}
		if err := a.Set(key, expected); err != nil {
			return err
		}
	}
	if err := td.ValidateDataSchema(a); err != nil {
		return err
	}
	var ops []td.Operation
	handlers := make(map[string]http.HandlerFunc)
	if read != nil {
		ops = append(ops, td.ReadProperty)
		handlers[http.MethodGet] = func(w http.ResponseWriter, r *http.Request) {
			value, err := read(r.Context())
			if err != nil {
				fail(w, http.StatusInternalServerError)
				return
			}
			writeValue(w, a, value)
		}
	}
	if write != nil {
		ops = append(ops, td.WriteProperty)
		handlers[http.MethodPut] = func(w http.ResponseWriter, r *http.Request) {
			value, ok := readValue(w, r, a)
			if !ok {
				return
			}
			if err := write(r.Context(), value); err != nil {
				fail(w, http.StatusInternalServerError)
				return
			}
			w.WriteHeader(http.StatusNoContent)
		}
	}
	if err := setForm(a, u, ops); err != nil {
		return err
	}
	e.props[name] = a
	e.routes[u.Path] = handlers
	return nil
}

// AddAction registers a synchronous JSON action. The affordance can include
// input/output DataSchemas, titles and semantic annotations.
func (e *Exposer) AddAction(name string, affordance td.Object, invoke ActionHandler) error {
	if invoke == nil {
		return errors.New("wot: action needs an invoke handler")
	}
	if _, exists := e.actions[name]; exists {
		return fmt.Errorf("wot: duplicate action %q", name)
	}
	u, err := e.endpoint("actions", name)
	if err != nil {
		return err
	}
	a, err := cloneObject(affordance)
	if err != nil {
		return err
	}
	if _, ok := a["synchronous"]; ok {
		var v *bool
		if err := a.Get("synchronous", &v); err != nil || v == nil || !*v {
			return errors.New("wot: asynchronous actions are not supported")
		}
	}
	if err := a.Set("synchronous", true); err != nil {
		return err
	}
	var input, output td.Object
	for key, target := range map[string]*td.Object{"input": &input, "output": &output} {
		if _, ok := a[key]; ok {
			if err := a.Get(key, target); err != nil {
				return err
			}
			if err := td.ValidateDataSchema(*target); err != nil {
				return err
			}
		}
	}
	if err := setForm(a, u, []td.Operation{td.InvokeAction}); err != nil {
		return err
	}
	e.actions[name] = a
	e.routes[u.Path] = map[string]http.HandlerFunc{
		http.MethodPost: func(w http.ResponseWriter, r *http.Request) {
			var value any
			if input != nil {
				var ok bool
				value, ok = readValue(w, r, input)
				if !ok {
					return
				}
			} else {
				data, ok := readRequest(w, r)
				if !ok {
					return
				}
				if len(data) != 0 {
					fail(w, http.StatusBadRequest)
					return
				}
			}
			result, err := invoke(r.Context(), value)
			if err != nil {
				fail(w, http.StatusInternalServerError)
				return
			}
			if output != nil {
				writeValue(w, output, result)
				return
			}
			w.WriteHeader(http.StatusNoContent)
		},
	}
	return nil
}

func cloneObject(o td.Object) (td.Object, error) {
	if o == nil {
		return make(td.Object), nil
	}
	raw, err := json.Marshal(o)
	if err != nil {
		return nil, err
	}
	return td.DecodeObject(raw)
}

func (e *Exposer) endpoint(kind, name string) (*url.URL, error) {
	// Restrict route names to unreserved URI segments in this first binding.
	if name == "" || name == "." || name == ".." {
		return nil, errors.New("wot: invalid affordance name")
	}
	for _, c := range name {
		if !strings.ContainsRune("abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789-._~", c) {
			return nil, errors.New("wot: affordance name must be an unreserved URI segment")
		}
	}
	u := *e.address
	u.Path = strings.TrimSuffix(u.Path, "/") + "/" + kind + "/" + name
	return &u, nil
}

func setForm(a td.Object, u *url.URL, ops []td.Operation) error {
	for _, name := range []string{"forms", "uriVariables"} {
		if _, ok := a[name]; ok {
			return fmt.Errorf("wot: custom %s are not supported by exposer", name)
		}
	}
	return a.Set("forms", []map[string]any{
		{"href": u.String(), "op": ops, "contentType": "application/json"},
	})
}

// Description generates a validated, independent TD snapshot.
func (e *Exposer) Description() (*td.Description, error) {
	o, err := cloneObject(e.desc.Object)
	if err != nil {
		return nil, err
	}
	d := &td.Description{Object: o}
	if len(e.props) != 0 {
		if err := d.Set("properties", e.props); err != nil {
			return nil, err
		}
	}
	if len(e.actions) != 0 {
		if err := d.Set("actions", e.actions); err != nil {
			return nil, err
		}
	}
	if len(e.events) != 0 {
		if err := d.Set("events", e.events); err != nil {
			return nil, err
		}
	}
	if err := d.ValidateStrict(); err != nil {
		return nil, err
	}
	return d, nil
}

// Handler returns a snapshot of the exposed routes and TD. For a basic or
// bearer TD, authorize must authenticate every request, including TD GET.
// For nosec it must be nil. TLS termination is the application's responsibility.
// Mount the returned handler at the configured public path and its descendants.
func (e *Exposer) Handler(authorize func(*http.Request) error) (http.Handler, error) {
	if e.secure != (authorize != nil) {
		return nil, errors.New("wot: authorization must match advertised security")
	}
	d, err := e.Description()
	if err != nil {
		return nil, err
	}
	raw, err := json.Marshal(d)
	if err != nil {
		return nil, err
	}
	routes := make(map[string]map[string]http.HandlerFunc, len(e.routes)+1)
	for p, handlers := range e.routes {
		routes[p] = handlers
	}
	routes[e.address.Path] = map[string]http.HandlerFunc{
		http.MethodGet: func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", td.MediaType)
			_, _ = w.Write(raw)
		},
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		methods, ok := routes[r.URL.Path]
		if !ok {
			fail(w, http.StatusNotFound)
			return
		}
		if authorize != nil {
			if err := authorize(r); err != nil {
				fail(w, http.StatusUnauthorized)
				return
			}
		}
		h, ok := methods[r.Method]
		if !ok {
			var allowed []string
			for _, m := range []string{http.MethodGet, http.MethodPut, http.MethodPost} {
				if _, exists := methods[m]; exists {
					allowed = append(allowed, m)
				}
			}
			w.Header().Set("Allow", strings.Join(allowed, ", "))
			fail(w, http.StatusMethodNotAllowed)
			return
		}
		h(w, r)
	}), nil
}

func readRequest(w http.ResponseWriter, r *http.Request) ([]byte, bool) {
	r.Body = http.MaxBytesReader(w, r.Body, maxBody)
	raw, err := io.ReadAll(r.Body)
	if err != nil {
		var limit *http.MaxBytesError
		if errors.As(err, &limit) {
			fail(w, http.StatusRequestEntityTooLarge)
		} else {
			fail(w, http.StatusBadRequest)
		}
		return nil, false
	}
	return raw, true
}

func readValue(w http.ResponseWriter, r *http.Request, schema td.Object) (any, bool) {
	if !jsonMedia(r.Header.Get("Content-Type")) {
		fail(w, http.StatusUnsupportedMediaType)
		return nil, false
	}
	raw, ok := readRequest(w, r)
	if !ok {
		return nil, false
	}
	value, err := validatedValue(raw, schema)
	if err != nil {
		fail(w, http.StatusBadRequest)
		return nil, false
	}
	return value, true
}

func writeValue(w http.ResponseWriter, schema td.Object, value any) {
	// Serialize once and validate the actual representation before sending.
	raw, err := json.Marshal(value)
	if err != nil || len(raw) > maxBody {
		fail(w, http.StatusInternalServerError)
		return
	}
	if _, err := validatedValue(raw, schema); err != nil {
		fail(w, http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(raw)
}

func fail(w http.ResponseWriter, status int) {
	http.Error(w, http.StatusText(status), status)
}
