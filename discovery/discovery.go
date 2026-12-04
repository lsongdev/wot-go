// Package discovery implements HTTP direct and well-known WoT discovery.
package discovery

import (
	"context"
	"fmt"
	"net/url"

	"github.com/lsongdev/wot-go"
	"github.com/lsongdev/wot-go/td"
)

const WellKnownPath = "/.well-known/wot"

// Direct discovers a TD at an explicitly supplied URL. No link is followed
// implicitly, and the caller's wot.Client controls authentication and policy.
func Direct(ctx context.Context, client *wot.Client, address string) (*td.Description, error) {
	if client == nil {
		client = &wot.Client{}
	}
	thing, err := client.Consume(ctx, address)
	if err != nil {
		return nil, err
	}
	return thing.Description()
}

// WellKnown discovers the TD advertised by an HTTP origin. It does not
// automatically traverse ThingLink or ThingDirectory references.
func WellKnown(ctx context.Context, client *wot.Client, origin string) (*td.Description, error) {
	u, err := url.Parse(origin)
	if err != nil || u.Host == "" || u.User != nil || u.Fragment != "" || u.RawQuery != "" || u.ForceQuery || (u.Path != "" && u.Path != "/") || (u.Scheme != "http" && u.Scheme != "https") {
		return nil, fmt.Errorf("discovery: expected HTTP(S) origin")
	}
	u.Path = WellKnownPath
	u.RawPath = ""
	return Direct(ctx, client, u.String())
}
