package api_test

import (
	"bytes"
	"context"
	"crypto/x509"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	wot "github.com/lsongdev/wot-go"
	"github.com/lsongdev/wot-go/api"
	"github.com/lsongdev/wot-go/td"
	"github.com/lsongdev/wot-go/web"
)

const (
	panelToken  = "synthetic-panel-token"
	deviceToken = "synthetic-device-token"
	plugID      = "urn:fixture:plug"
	sensorID    = "https://fixture.invalid/sensor/1"
)

type fixture struct {
	source api.Source
	td     *td.Description
	hits   atomic.Int32
	power  atomic.Bool
	mode   atomic.Value
}

func mockThing(t *testing.T, id string, sensor bool) *fixture {
	t.Helper()
	f := new(fixture)
	var handler http.Handler
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.hits.Add(1)
		if current := f.mode.Load(); current != nil {
			switch target := current.(string); target {
			case "offline":
				http.Error(w, "synthetic failure", 503)
				return
			case "echo":
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode("echo:" + deviceToken)
				return
			case "":
			default:
				http.Redirect(w, r, target, http.StatusTemporaryRedirect)
				return
			}
		}
		handler.ServeHTTP(w, r)
	}))
	t.Cleanup(server.Close)

	title, scheme, protocol := "Synthetic plug", "bearer", "https"
	if sensor {
		title, scheme, protocol = "Synthetic sensor", "nosec", "http"
	}
	desc := td.New(title)
	for name, value := range map[string]any{
		"id": id, "security": "fixture",
		"securityDefinitions": map[string]any{"fixture": map[string]string{"scheme": scheme}},
	} {
		if err := desc.Set(name, value); err != nil {
			t.Fatal(err)
		}
	}
	address := server.Listener.Addr().String()
	f.source = api.Source{ID: id}
	if !sensor {
		// The httptest certificate covers *.example.com. All dials still go
		// to the loopback listener without resolving the hostname.
		host, port, err := net.SplitHostPort(address)
		if err != nil {
			t.Fatal(err)
		}
		f.source.IP = host
		address = net.JoinHostPort("synthetic.example.com", port)
	}
	f.source.URL = protocol + "://" + address + "/thing"
	e, err := wot.NewExposer(f.source.URL, desc)
	if err != nil {
		t.Fatal(err)
	}
	schema := func(raw string) td.Object {
		obj, err := td.DecodeObject([]byte(raw))
		if err != nil {
			t.Fatal(err)
		}
		return obj
	}
	var authorize func(*http.Request) error
	if sensor {
		err = e.AddProperty("temperature", schema(`{"type":"number","unit":"°C"}`), func(context.Context) (any, error) {
			return 21.5, nil
		}, nil)
	} else {
		err = e.AddProperty("on", schema(`{"type":"boolean"}`), func(context.Context) (any, error) {
			return f.power.Load(), nil
		}, func(_ context.Context, value any) error {
			f.power.Store(value.(bool))
			return nil
		})
		if err == nil {
			err = e.AddAction("reset", schema(`{"output":{"type":"boolean"}}`), func(context.Context, any) (any, error) {
				f.power.Store(false)
				return true, nil
			})
		}
		if err == nil {
			err = e.AddEvent("signal", nil)
		}
		f.source.Bearer = deviceToken
		authorize = func(r *http.Request) error {
			if r.Header.Get("Authorization") != "Bearer "+deviceToken {
				return errors.New("expected only the synthetic device bearer")
			}
			return nil
		}
	}
	if err != nil {
		t.Fatal(err)
	}
	f.td, err = e.Description()
	if err != nil {
		t.Fatal(err)
	}
	handler, err = e.Handler(authorize)
	if err != nil {
		t.Fatal(err)
	}
	if sensor {
		server.Start()
	} else {
		server.StartTLS()
		f.source.Roots = x509.NewCertPool()
		f.source.Roots.AddCert(server.Certificate())
	}
	return f
}

func setup(t *testing.T) (*httptest.Server, *fixture, *fixture) {
	t.Helper()
	return setupWithIDs(t, plugID, sensorID)
}

func setupWithIDs(t *testing.T, switchID, temperatureID string) (*httptest.Server, *fixture, *fixture) {
	t.Helper()
	plug, sensor := mockThing(t, switchID, false), mockThing(t, temperatureID, true)
	panel, err := api.New(panelToken, []api.Source{plug.source, sensor.source})
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(web.Handler(panel))
	t.Cleanup(server.Close)
	return server, plug, sensor
}

func request(t *testing.T, server *httptest.Server, method, path, auth string, value any, headers map[string]string, want int) ([]byte, http.Header) {
	t.Helper()
	var body io.Reader
	if value != nil {
		raw, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		body = bytes.NewReader(raw)
	}
	req, err := http.NewRequest(method, server.URL+path, body)
	if err != nil {
		t.Fatal(err)
	}
	if auth != "" {
		req.Header.Set("Authorization", "Bearer "+auth)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for key, val := range headers {
		req.Header.Set(key, val)
	}
	resp, err := server.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil || resp.StatusCode != want {
		t.Fatalf("%s %s: got %d %q (%v), want %d", method, path, resp.StatusCode, raw, err, want)
	}
	if bytes.Contains(raw, []byte(deviceToken)) {
		t.Fatal("response contains the synthetic upstream credential")
	}
	return raw, resp.Header
}

func TestRegistryPanel(t *testing.T) {
	server, plug, sensor := setup(t)
	page, headers := request(t, server, "GET", "/", "", nil, nil, 200)
	if !bytes.Contains(page, []byte("/panel.js")) || !strings.Contains(headers.Get("Content-Security-Policy"), "connect-src 'self'") {
		t.Fatal("embedded same-origin panel did not load")
	}
	request(t, server, "GET", "/things", "", nil, nil, 401)
	request(t, server, "GET", "/api/sources", "", nil, nil, 401)
	groupJSON, _ := request(t, server, "GET", "/api/sources", panelToken, nil, nil, 200)
	var groups map[string]string
	if err := json.Unmarshal(groupJSON, &groups); err != nil ||
		len(groups) != 2 || groups[plugID] != strings.TrimSuffix(plug.source.URL, "/thing") ||
		groups[sensorID] != strings.TrimSuffix(sensor.source.URL, "/thing") {
		t.Fatalf("source grouping: %s (%v)", groupJSON, err)
	}
	plugPath, sensorPath := "/things/"+url.PathEscape(plugID), "/things/"+url.PathEscape(sensorID)
	on, temp := "/api"+plugPath+"/properties/on", "/api"+sensorPath+"/properties/temperature"
	request(t, server, "PUT", plugPath, "", plug.td, nil, 401)
	request(t, server, "PUT", plugPath, panelToken, plug.td, map[string]string{"Origin": "http://different.invalid"}, 403)
	request(t, server, "PUT", plugPath, panelToken, plug.td, map[string]string{"Origin": server.URL}, 201)
	request(t, server, "PUT", sensorPath, panelToken, sensor.td, nil, 201)
	list, _ := request(t, server, "GET", "/things", panelToken, nil, nil, 200)
	var descriptions []td.Description
	if err := json.Unmarshal(list, &descriptions); err != nil || len(descriptions) != 2 {
		t.Fatalf("registry list: %s (%v)", list, err)
	}
	request(t, server, "GET", sensorPath, panelToken, nil, nil, 200)
	request(t, server, "GET", "/api"+sensorPath, panelToken, nil, nil, 200)
	request(t, server, "PUT", on, deviceToken, true, nil, 401)
	request(t, server, "PUT", on, panelToken, true, map[string]string{"Sec-Fetch-Site": "same-site"}, 403)
	request(t, server, "PUT", on, panelToken, "true", nil, 400)
	request(t, server, "PUT", temp, panelToken, 22, nil, 405)
	request(t, server, "HEAD", on, panelToken, nil, nil, 405)
	if plug.hits.Load() != 0 || sensor.hits.Load() != 0 {
		t.Fatal("directory or rejected operation contacted a device")
	}
	assertValue := func(path, want string) {
		t.Helper()
		raw, _ := request(t, server, "GET", path, panelToken, nil, nil, 200)
		if strings.TrimSpace(string(raw)) != want {
			t.Fatalf("%s: got %s, want %s", path, raw, want)
		}
	}
	assertValue(on, `{"value":false}`)
	request(t, server, "PUT", on, panelToken, true, nil, 204)
	assertValue(on, `{"value":true}`)
	if sensor.hits.Load() != 0 {
		t.Fatal("plug operations reached the sensor")
	}
	raw, _ := request(t, server, "POST", "/api"+plugPath+"/actions/reset", panelToken, json.RawMessage("null"), nil, 200)
	if string(raw) != `{"value":true}` {
		t.Fatalf("reset returned %s", raw)
	}
	assertValue(on, `{"value":false}`)
	assertValue(temp, `{"value":21.5}`)
	plug.mode.Store("offline")
	request(t, server, "GET", on, panelToken, nil, nil, 502)
	assertValue(temp, `{"value":21.5}`)

	request(t, server, "PATCH", plugPath, panelToken, map[string]string{"title": "Renamed plug"},
		map[string]string{"Content-Type": "application/merge-patch+json"}, 204)
	request(t, server, "DELETE", plugPath, panelToken, nil, nil, 204)
	request(t, server, "GET", on, panelToken, nil, nil, 404)
}

func TestSourceIsolation(t *testing.T) {
	server, plug, sensor := setup(t)
	path := "/things/" + url.PathEscape(plugID)
	on := "/api" + path + "/properties/on"
	var decoyHits atomic.Int32
	decoy := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		decoyHits.Add(1)
	}))
	defer decoy.Close()
	var copyTD map[string]any
	raw, err := json.Marshal(plug.td)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &copyTD); err != nil {
		t.Fatal(err)
	}
	untrustedID := "urn:fixture:unconfigured"
	copyTD["id"] = untrustedID
	untrusted := "/things/" + url.PathEscape(untrustedID)
	request(t, server, "PUT", untrusted, panelToken, copyTD, nil, 201)
	request(t, server, "GET", "/api"+untrusted+"/properties/on", panelToken, nil, nil, 403)

	copyTD["id"] = plugID
	property := copyTD["properties"].(map[string]any)["on"].(map[string]any)
	form := property["forms"].([]any)[0].(map[string]any)
	original := form["href"]
	for i, href := range []any{decoy.URL + "/thing", strings.TrimSuffix(plug.source.URL, "/thing") + "/elsewhere", original} {
		form["href"] = href
		want := 204
		if i == 0 {
			want = 201
		}
		request(t, server, "PUT", path, panelToken, copyTD, nil, want)
		if i < 2 {
			request(t, server, "GET", on, panelToken, nil, nil, 403)
		}
	}
	if plug.hits.Load() != 0 || sensor.hits.Load() != 0 {
		t.Fatal("unapproved form reached a fixture")
	}
	plug.mode.Store(decoy.URL + "/redirect")
	request(t, server, "GET", on, panelToken, nil, nil, 502)
	if decoyHits.Load() != 0 {
		t.Fatal("redirect or URL policy contacted the decoy")
	}
	plug.mode.Store("echo")
	request(t, server, "GET", on, panelToken, nil, nil, 502)
}

func TestReadOnlyDefault(t *testing.T) {
	panel, err := api.New("", nil)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(web.Handler(panel))
	defer server.Close()
	request(t, server, "GET", "/things", "", nil, nil, 200)
	request(t, server, "POST", "/things", "", nil, nil, 403)
	_, err = api.New("", []api.Source{{ID: plugID, URL: "http://127.0.0.1:8081/thing"}})
	if err == nil {
		t.Fatal("enabled a device source without management authorization")
	}
	for _, source := range []api.Source{
		{ID: plugID, URL: "http://127.0.0.1:8081/thing", Bearer: deviceToken},
		{ID: plugID, URL: "https://fixture.invalid/thing"},
		{ID: plugID, URL: "https://127.0.0.1/thing?token=synthetic"},
		{ID: plugID, URL: "https://127.0.0.1/thing", Bearer: panelToken},
	} {
		if _, err := api.New(panelToken, []api.Source{source}); err == nil {
			t.Fatal("enabled invalid source:", source.URL)
		}
	}
}

// An optional manual browser fixture. The manifest contains only synthetic data.
func TestPanelBrowserFixture(t *testing.T) {
	filename := os.Getenv("WOT_BROWSER_FIXTURE")
	if filename == "" {
		t.Skip("set WOT_BROWSER_FIXTURE to an output path to run the interactive fixture")
	}
	server, plug, sensor := setupWithIDs(t, "urn:mihome-go:fixture:plug", "urn:zigbee-go:fixture:sensor")
	readOnly, err := api.New("", nil)
	if err != nil {
		t.Fatal(err)
	}
	public := httptest.NewServer(web.Handler(readOnly))
	t.Cleanup(public.Close)
	data, err := json.Marshal(map[string]any{
		"url": server.URL, "token": panelToken, "readOnlyURL": public.URL,
		"plug": plug.td, "sensor": sensor.td,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filename, data, 0600); err != nil {
		t.Fatal(err)
	}
	// The operator stops the fixture when the browser check is complete.
	time.Sleep(3 * time.Minute)
}
