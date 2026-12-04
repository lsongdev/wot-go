// Package wot provides a client for W3C Web of Things descriptions.
package wot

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
	"slices"
	"strings"
	"time"

	"github.com/lsongdev/wot-go/td"
)

const maxBody = 4 << 20

// Client implements the JSON HTTP subset of WoT TD 1.1. Configure a Client
// before use and do not mutate it concurrently. A zero Client is usable.
type Client struct {
	HTTPClient *http.Client

	// AllowURL is an additional policy applied to every request, including
	// TD retrieval. Without it, interactions must be same-origin with the
	// document URL. With it, cross-origin interactions require its approval.
	// Callers accepting untrusted URLs must enforce their network policy,
	// including DNS resolution and dialing, in HTTPClient's transport.
	AllowURL func(*url.URL) error

	// Authorize supplies explicitly configured credentials for a request.
	// It is required for basic/bearer schemes and receives the destination
	// and security scheme name. It must not trust a TD to supply credentials.
	Authorize func(context.Context, *http.Request, string, td.Object) error

	// AuthorizeDescription optionally authenticates the initial TD GET.
	AuthorizeDescription func(context.Context, *http.Request) error
}

// Thing is an immutable snapshot of a consumed description.
type Thing struct {
	client *Client
	desc   *td.Description
	source *url.URL
	base   string
}

// Consume retrieves a TD via HTTP and validates it before use.
func Consume(ctx context.Context, address string) (*Thing, error) {
	return (&Client{}).Consume(ctx, address)
}

func (c *Client) Consume(ctx context.Context, address string) (*Thing, error) {
	u, err := url.Parse(address)
	if err != nil {
		return nil, err
	}
	if err := c.checkURL(u); err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", td.MediaType+", application/json")
	if c.AuthorizeDescription != nil {
		if u.Scheme != "https" {
			return nil, errors.New("wot: authenticated description retrieval requires HTTPS")
		}
		if err := c.AuthorizeDescription(ctx, req); err != nil {
			return nil, err
		}
	}
	body, err := c.do(req, true)
	if err != nil {
		return nil, err
	}
	d, err := td.Parse(body)
	if err != nil {
		return nil, err
	}
	return c.ConsumeDescription(address, d)
}

// ConsumeDescription accepts a TD obtained from discovery or another trusted
// source. source is its absolute HTTP(S) document URL, not a Thing ID.
func (c *Client) ConsumeDescription(source string, d *td.Description) (*Thing, error) {
	if d == nil {
		return nil, errors.New("wot: nil description")
	}
	u, err := url.Parse(source)
	if err != nil {
		return nil, err
	}
	if err := c.checkURL(u); err != nil {
		return nil, err
	}
	raw, err := json.Marshal(d)
	if err != nil {
		return nil, err
	}
	snapshot, err := td.Parse(raw)
	if err != nil {
		return nil, err
	}
	if err := snapshot.ValidateStrict(); err != nil {
		return nil, err
	}
	base := source
	if _, ok := snapshot.Object["base"]; ok {
		if err := snapshot.Get("base", &base); err != nil {
			return nil, err
		}
		b, err := url.Parse(base)
		if err != nil || !b.IsAbs() {
			return nil, errors.New("wot: TD base must be an absolute URI")
		}
	}
	return &Thing{client: c, desc: snapshot, source: u, base: base}, nil
}

// Description returns a copy. Editing it does not change this Thing.
func (t *Thing) Description() (*td.Description, error) {
	raw, err := json.Marshal(t.desc)
	if err != nil {
		return nil, err
	}
	return td.Parse(raw)
}

func (t *Thing) ReadProperty(ctx context.Context, name string) (any, error) {
	a, err := t.affordance(td.Properties, name)
	if err != nil {
		return nil, err
	}
	body, err := t.interact(ctx, td.Properties, a, td.ReadProperty, nil, false, true)
	if err != nil {
		return nil, err
	}
	return validatedValue(body, a)
}

func (t *Thing) WriteProperty(ctx context.Context, name string, value any) error {
	a, err := t.affordance(td.Properties, name)
	if err != nil {
		return err
	}
	if err := (td.DataSchema{Object: a}).ValidateValue(value); err != nil {
		return fmt.Errorf("wot: property %q: %w", name, err)
	}
	_, err = t.interact(ctx, td.Properties, a, td.WriteProperty, value, true, false)
	return err
}

// InvokeAction supports synchronous actions. An absent input schema means
// no request body; a declared input schema may accept a JSON null value.
func (t *Thing) InvokeAction(ctx context.Context, name string, input any) (any, error) {
	a, err := t.affordance(td.Actions, name)
	if err != nil {
		return nil, err
	}
	var synchronous bool
	if _, ok := a["synchronous"]; ok {
		if err := a.Get("synchronous", &synchronous); err != nil {
			return nil, err
		}
		if !synchronous {
			return nil, errors.New("wot: asynchronous actions are not supported")
		}
	}
	var schema td.Object
	_, hasInput := a["input"]
	if hasInput {
		if err := a.Get("input", &schema); err != nil {
			return nil, err
		}
		if err := (td.DataSchema{Object: schema}).ValidateValue(input); err != nil {
			return nil, fmt.Errorf("wot: action %q input: %w", name, err)
		}
	} else if input != nil {
		return nil, errors.New("wot: action has no declared input")
	}
	_, hasOutput := a["output"]
	body, err := t.interact(ctx, td.Actions, a, td.InvokeAction, input, hasInput, hasOutput)
	if err != nil {
		return nil, err
	}
	if !hasOutput {
		return nil, nil
	}
	var output td.Object
	if err := a.Get("output", &output); err != nil {
		return nil, err
	}
	return validatedValue(body, output)
}

func validatedValue(body []byte, schema td.Object) (any, error) {
	d := json.NewDecoder(bytes.NewReader(body))
	d.UseNumber()
	var value any
	if err := d.Decode(&value); err != nil {
		return nil, err
	}
	var extra any
	if err := d.Decode(&extra); err != io.EOF {
		return nil, errors.New("wot: expected a single JSON value")
	}
	if err := (td.DataSchema{Object: schema}).ValidateValue(value); err != nil {
		return nil, fmt.Errorf("wot: invalid response value: %w", err)
	}
	return value, nil
}

func (t *Thing) affordance(kind td.Kind, name string) (td.Object, error) {
	all, err := t.desc.Affordances(kind)
	if err != nil {
		return nil, err
	}
	a, ok := all[name]
	if !ok {
		return nil, fmt.Errorf("wot: unknown %s %q", kind, name)
	}
	return a, nil
}

type selectedForm struct {
	url         *url.URL
	method      string
	contentType string
	accept      string
	security    string
	scheme      td.Object
}

func (t *Thing) selectForm(kind td.Kind, a td.Object, op td.Operation) (selectedForm, error) {
	forms, err := a.Forms()
	if err != nil {
		return selectedForm{}, err
	}
	var last error
	for _, f := range forms {
		ops, err := f.Operations(kind, a)
		if err != nil {
			return selectedForm{}, err
		}
		if !slices.Contains(ops, op) {
			continue
		}
		result, err := t.resolveForm(f, op)
		if err == nil {
			return result, nil
		}
		last = err
	}
	if last != nil {
		return selectedForm{}, fmt.Errorf("wot: no supported form for %s: %w", op, last)
	}
	return selectedForm{}, fmt.Errorf("wot: no form for %s", op)
}

func (t *Thing) resolveForm(f td.Form, op td.Operation) (selectedForm, error) {
	var result selectedForm
	u, err := f.ResolveHref(t.base)
	if err != nil {
		return result, err
	}
	if err := t.client.checkURL(u); err != nil {
		return result, err
	}
	if !sameOrigin(t.source, u) && t.client.AllowURL == nil {
		return result, errors.New("wot: cross-origin form requires explicit URL policy")
	}
	stream := op == td.ObserveProperty || op == td.SubscribeEvent
	var subprotocol string
	if _, ok := f.Object["subprotocol"]; ok {
		if err := f.Get("subprotocol", &subprotocol); err != nil {
			return result, err
		}
	}
	if (stream && subprotocol != "sse") || (!stream && subprotocol != "") {
		return result, errors.New("wot: subprotocol not supported")
	}
	var method string
	if stream {
		method = http.MethodGet
		if _, ok := f.Object["htv:methodName"]; ok {
			method, err = f.HTTPMethod(op)
			if err != nil || method != http.MethodGet {
				return result, errors.New("wot: SSE requires GET")
			}
		}
	} else {
		method, err = f.HTTPMethod(op)
	}
	if err != nil {
		return result, err
	}
	switch method {
	case http.MethodGet, http.MethodPut, http.MethodPost, http.MethodPatch, http.MethodDelete:
	default:
		return result, errors.New("wot: unsupported HTTP method")
	}
	contentType, err := f.ContentType()
	if err != nil || !jsonMedia(contentType) {
		return result, errors.New("wot: only JSON forms are supported")
	}
	accept := contentType
	if _, ok := f.Object["response"]; ok {
		var response td.Object
		if err := f.Get("response", &response); err != nil {
			return result, err
		}
		if _, ok := response["contentType"]; ok {
			if err := response.Get("contentType", &accept); err != nil {
				return result, err
			}
			if !jsonMedia(accept) {
				return result, errors.New("wot: only JSON responses are supported")
			}
		}
	}
	if stream {
		accept = "text/event-stream"
	}
	security := t.desc.Object
	if _, ok := f.Object["security"]; ok {
		security = f.Object
	}
	names, err := security.Strings("security")
	if err != nil || len(names) != 1 {
		return result, errors.New("wot: exactly one security scheme is supported")
	}
	var schemes map[string]td.Object
	if err := t.desc.Get("securityDefinitions", &schemes); err != nil {
		return result, err
	}
	scheme := schemes[names[0]]
	var name string
	if err := scheme.Get("scheme", &name); err != nil {
		return result, err
	}
	switch name {
	case "nosec":
	case "basic", "bearer":
		if t.client.Authorize == nil {
			return result, errors.New("wot: credentials required")
		}
		if u.Scheme != "https" {
			return result, errors.New("wot: authenticated interactions require HTTPS")
		}
		if _, ok := scheme["in"]; ok {
			var location string
			if err := scheme.Get("in", &location); err != nil || location != "header" {
				return result, errors.New("wot: only header credentials are supported")
			}
		}
	default:
		return result, fmt.Errorf("wot: unsupported security scheme %q", name)
	}
	return selectedForm{url: u, method: method, contentType: contentType, accept: accept, security: names[0], scheme: scheme}, nil
}

func (t *Thing) interact(ctx context.Context, kind td.Kind, a td.Object, op td.Operation, value any, hasInput, hasOutput bool) ([]byte, error) {
	f, err := t.selectForm(kind, a, op)
	if err != nil {
		return nil, err
	}
	var body io.Reader
	if hasInput {
		raw, err := json.Marshal(value)
		if err != nil {
			return nil, err
		}
		body = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, f.method, f.url.String(), body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", f.accept)
	if hasInput {
		req.Header.Set("Content-Type", f.contentType)
	}
	if err := t.authorizeRequest(ctx, req, f); err != nil {
		return nil, err
	}
	return t.client.do(req, hasOutput)
}

func (t *Thing) authorizeRequest(ctx context.Context, req *http.Request, f selectedForm) error {
	var scheme string
	if err := f.scheme.Get("scheme", &scheme); err != nil {
		return err
	}
	if scheme != "nosec" {
		if err := t.client.Authorize(ctx, req, f.security, f.scheme); err != nil {
			return err
		}
		if req.Header.Get("Authorization") == "" {
			return errors.New("wot: authorizer did not set Authorization")
		}
	}
	return nil
}

func (c *Client) checkURL(u *url.URL) error {
	if u == nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil || u.Fragment != "" || u.Opaque != "" {
		return errors.New("wot: expected absolute HTTP(S) URL without user info or fragment")
	}
	if c.AllowURL != nil {
		return c.AllowURL(u)
	}
	return nil
}

func sameOrigin(a, b *url.URL) bool {
	port := func(u *url.URL) string {
		if p := u.Port(); p != "" {
			return p
		}
		if u.Scheme == "https" {
			return "443"
		}
		return "80"
	}
	return a.Scheme == b.Scheme && strings.EqualFold(a.Hostname(), b.Hostname()) && port(a) == port(b)
}

func jsonMedia(s string) bool {
	media, _, err := mime.ParseMediaType(s)
	return err == nil && (media == "application/json" || strings.HasSuffix(media, "+json"))
}

// HTTPError records an unsuccessful status without exposing response bodies.
type HTTPError struct {
	StatusCode int
}

func (e *HTTPError) Error() string {
	return fmt.Sprintf("wot: HTTP status %d", e.StatusCode)
}

func (c *Client) requestClient(stream bool) *http.Client {
	client := http.Client{Timeout: 15 * time.Second}
	if c.HTTPClient != nil {
		client = *c.HTTPClient
	}
	// Never replay a request or its credentials across redirects.
	client.CheckRedirect = func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}
	if stream && c.HTTPClient == nil {
		client.Timeout = 0
	}
	return &client
}

func (c *Client) do(req *http.Request, expectJSON bool) ([]byte, error) {
	resp, err := c.requestClient(false).Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 || resp.StatusCode == http.StatusAccepted {
		return nil, &HTTPError{StatusCode: resp.StatusCode}
	}
	if expectJSON && !jsonMedia(resp.Header.Get("Content-Type")) {
		return nil, errors.New("wot: expected JSON response")
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBody+1))
	if err != nil {
		return nil, err
	}
	if len(body) > maxBody {
		return nil, errors.New("wot: response exceeds size limit")
	}
	return body, nil
}
