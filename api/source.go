package api

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"path"
	"strings"
	"time"

	wot "github.com/lsongdev/wot-go"
	"github.com/lsongdev/wot-go/td"
)

// Source binds one registered ID to an operator-approved document address.
// The address is used for form resolution and is never fetched by the panel.
type Source struct {
	ID, URL string
	// IP is required for a DNS hostname. It pins the dial destination while
	// TLS still authenticates the configured hostname.
	IP     string
	Bearer string
	Roots  *x509.CertPool
}

type binding struct {
	address        string
	client         *wot.Client
	liveClient     *wot.Client
	credentialJSON []byte
}

type operationKey struct{}
type operation string

const (
	readProperty  operation = "read"
	writeProperty operation = "write"
	invokeAction  operation = "action"
	observe       operation = "observe"
)

var errPolicy = errors.New("device request is outside the configured policy")

func bind(source Source) (binding, error) {
	id, idErr := url.Parse(source.ID)
	u, err := url.Parse(source.URL)
	if idErr != nil || !id.IsAbs() || len(source.ID) > 4096 || err != nil || !safeAddress(u) {
		return binding{}, errors.New("source requires an absolute Thing ID and canonical HTTP(S) URL")
	}
	hostIP, hostErr := netip.ParseAddr(u.Hostname())
	ip := hostIP
	if source.IP != "" {
		ip, err = netip.ParseAddr(source.IP)
		if err != nil || (hostErr == nil && hostIP != ip) {
			return binding{}, errors.New("invalid or conflicting source IP")
		}
	}
	if !ip.IsValid() || ip.IsUnspecified() || ip.IsMulticast() {
		return binding{}, errors.New("source requires a unicast IP pin")
	}
	if u.Scheme == "http" && (hostErr != nil || !ip.IsLoopback() || source.Bearer != "") {
		return binding{}, errors.New("sources require HTTPS except unauthenticated literal loopback")
	}

	withinSource := func(candidate *url.URL) error {
		if !safeAddress(candidate) || candidate.Scheme != u.Scheme ||
			!strings.EqualFold(candidate.Hostname(), u.Hostname()) || port(candidate) != port(u) ||
			(candidate.Path != u.Path && !strings.HasPrefix(candidate.Path, strings.TrimSuffix(u.Path, "/")+"/")) {
			return errPolicy
		}
		return nil
	}
	transport := &http.Transport{
		DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
			dialer := net.Dialer{Timeout: 3 * time.Second}
			return dialer.DialContext(ctx, network, net.JoinHostPort(ip.String(), port(u)))
		},
		TLSClientConfig:       &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: source.Roots},
		TLSHandshakeTimeout:   3 * time.Second,
		ResponseHeaderTimeout: 5 * time.Second,
		IdleConnTimeout:       30 * time.Second,
		MaxIdleConnsPerHost:   2,
		MaxConnsPerHost:       8,
	}
	client := &wot.Client{
		HTTPClient: &http.Client{Timeout: 8 * time.Second, Transport: allowedTransport{transport, withinSource, source.Bearer}},
		AllowURL:   withinSource,
		Authorize: func(_ context.Context, r *http.Request, _ string, scheme td.Object) error {
			var name string
			if err := scheme.Get("scheme", &name); err != nil || name != "bearer" || source.Bearer == "" || withinSource(r.URL) != nil {
				return errPolicy
			}
			r.Header.Set("Authorization", "Bearer "+source.Bearer)
			return nil
		},
	}
	streamTransport := transport.Clone()
	streamTransport.MaxConnsPerHost = 64
	streamTransport.MaxIdleConnsPerHost = 2
	streamClient := *client
	streamClient.HTTPClient = &http.Client{Transport: allowedTransport{streamTransport, withinSource, source.Bearer}}
	b := binding{address: u.String(), client: client, liveClient: &streamClient}
	if source.Bearer != "" {
		encoded, err := json.Marshal(source.Bearer)
		if err != nil {
			return binding{}, err
		}
		b.credentialJSON = encoded[1 : len(encoded)-1]
	}
	return b, nil
}

func safeAddress(u *url.URL) bool {
	return u != nil && (u.Scheme == "http" || u.Scheme == "https") && u.Hostname() != "" && u.User == nil &&
		u.Opaque == "" && u.RawPath == "" && !strings.ContainsAny(u.Path, "%\\") && u.Path != "" && u.Path == path.Clean(u.Path) &&
		u.RawQuery == "" && !u.ForceQuery && u.Fragment == ""
}

func port(u *url.URL) string {
	if p := u.Port(); p != "" {
		return p
	}
	if u.Scheme == "https" {
		return "443"
	}
	return "80"
}

type allowedTransport struct {
	next   http.RoundTripper
	allow  func(*url.URL) error
	bearer string
}

func (t allowedTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if t.allow(r.URL) != nil {
		return nil, errPolicy
	}
	op, _ := r.Context().Value(operationKey{}).(operation)
	switch {
	case (op == readProperty || op == observe) && r.Method == http.MethodGet,
		op == writeProperty && (r.Method == http.MethodPut || r.Method == http.MethodPatch),
		op == invokeAction && r.Method == http.MethodPost:
	default:
		return nil, errPolicy
	}
	expected := ""
	if t.bearer != "" {
		expected = "Bearer " + t.bearer
	}
	if r.Header.Get("Authorization") != expected {
		return nil, errPolicy
	}
	return t.next.RoundTrip(r)
}
