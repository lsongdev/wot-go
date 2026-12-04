package directory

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
	"strings"
	"time"

	"github.com/lsongdev/wot-go/td"
)

// Client uses the HTTP Things API of an explicitly configured origin.
// Configure before use. Authorize is called only for HTTPS requests.
type Client struct {
	Origin     string
	HTTPClient *http.Client
	Authorize  func(*http.Request) error
}

func (c *Client) Put(ctx context.Context, d *td.Description) error {
	if d == nil {
		return errors.New("directory: nil TD")
	}
	var id string
	if err := d.Get("id", &id); err != nil || !validID(id) {
		return errors.New("directory: PUT requires an absolute Thing ID")
	}
	_, _, err := c.request(ctx, http.MethodPut, location(id), td.MediaType, d, 201, 204)
	return err
}

func (c *Client) Post(ctx context.Context, d *td.Description) (string, error) {
	if d == nil {
		return "", errors.New("directory: nil TD")
	}
	if _, ok := d.Object["id"]; ok {
		return "", errors.New("directory: POST requires anonymous TD")
	}
	_, headers, err := c.request(ctx, http.MethodPost, "/things", td.MediaType, d, 201)
	if err != nil {
		return "", err
	}
	u, err := url.Parse(headers.Get("Location"))
	if err != nil || u == nil {
		return "", errors.New("directory: invalid Location")
	}
	p, ok := strings.CutPrefix(u.EscapedPath(), "/things/")
	if !ok || strings.Contains(p, "/") {
		return "", errors.New("directory: invalid Location path")
	}
	id, err := url.PathUnescape(p)
	if err != nil || !validID(id) {
		return "", errors.New("directory: invalid generated ID")
	}
	return id, nil
}

func (c *Client) Get(ctx context.Context, id string) (*td.Description, error) {
	if !validID(id) {
		return nil, errors.New("directory: invalid ID")
	}
	raw, _, err := c.request(ctx, http.MethodGet, location(id), "", nil, 200)
	if err != nil {
		return nil, err
	}
	d, err := td.Parse(raw)
	if err != nil {
		return nil, err
	}
	if err := d.ValidateStrict(); err != nil {
		return nil, err
	}
	var actual string
	if err := d.Get("id", &actual); err != nil || actual != id {
		return nil, errors.New("directory: returned ID mismatch")
	}
	return d, nil
}

func (c *Client) List(ctx context.Context) ([]*td.Description, error) {
	raw, headers, err := c.request(ctx, http.MethodGet, "/things", "", nil, 200)
	if err != nil {
		return nil, err
	}
	// Do not return an incomplete collection as a complete one.
	if headers.Get("Link") != "" {
		return nil, errors.New("directory: linked/paged collections not supported")
	}
	var items []json.RawMessage
	if err := json.Unmarshal(raw, &items); err != nil || items == nil {
		return nil, errors.New("directory: expected TD array")
	}
	out := make([]*td.Description, 0, len(items))
	for _, raw := range items {
		d, err := td.Parse(raw)
		if err != nil {
			return nil, err
		}
		if err := d.ValidateStrict(); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, nil
}

func (c *Client) Patch(ctx context.Context, id string, patch td.Object) error {
	if !validID(id) || patch == nil {
		return errors.New("directory: invalid patch or ID")
	}
	_, _, err := c.request(ctx, http.MethodPatch, location(id), "application/merge-patch+json", patch, 204)
	return err
}

func (c *Client) Delete(ctx context.Context, id string) error {
	if !validID(id) {
		return errors.New("directory: invalid ID")
	}
	_, _, err := c.request(ctx, http.MethodDelete, location(id), "", nil, 204)
	return err
}

func (c *Client) request(ctx context.Context, method, route, media string, value any, statuses ...int) ([]byte, http.Header, error) {
	u, err := url.Parse(c.Origin)
	if err != nil || u.Hostname() == "" || u.User != nil || u.Fragment != "" || u.RawQuery != "" || u.ForceQuery || (u.Path != "" && u.Path != "/") || (u.Scheme != "https" && u.Scheme != "http") {
		return nil, nil, errors.New("directory: expected HTTP(S) origin")
	}
	var body io.Reader
	if value != nil {
		raw, err := json.Marshal(value)
		if err != nil {
			return nil, nil, err
		}
		if len(raw) > maxTD {
			return nil, nil, errors.New("directory: request too large")
		}
		body = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimSuffix(u.String(), "/")+route, body)
	if err != nil {
		return nil, nil, err
	}
	req.Header.Set("Accept", "application/json, application/ld+json, application/td+json")
	if media != "" {
		req.Header.Set("Content-Type", media)
	}
	if c.Authorize != nil {
		if u.Scheme != "https" {
			return nil, nil, errors.New("directory: credentials require HTTPS")
		}
		if err := c.Authorize(req); err != nil {
			return nil, nil, err
		}
	}
	client := http.Client{Timeout: 15 * time.Second}
	if c.HTTPClient != nil {
		client = *c.HTTPClient
	}
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := client.Do(req)
	if err != nil {
		return nil, nil, err
	}
	defer resp.Body.Close()
	ok := false
	for _, status := range statuses {
		ok = ok || status == resp.StatusCode
	}
	if !ok {
		return nil, nil, fmt.Errorf("directory: HTTP status %d", resp.StatusCode)
	}
	if method == http.MethodGet {
		media, _, err := mime.ParseMediaType(resp.Header.Get("Content-Type"))
		if err != nil || (media != "application/json" && media != "application/ld+json" && media != td.MediaType) {
			return nil, nil, errors.New("directory: expected JSON response")
		}
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxCollection+maxEntries+3))
	if err != nil {
		return nil, nil, err
	}
	if len(raw) > maxCollection+maxEntries+2 {
		return nil, nil, errors.New("directory: response too large")
	}
	return raw, resp.Header, nil
}
