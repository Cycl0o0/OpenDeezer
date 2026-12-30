package connect

import (
	"context"
	"errors"
	"net"

	internalcontrol "github.com/Cycl0o0/OpenDeezer/v4/internal/control"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/peers/endpoint"
)

// Endpoint is the parsed address of a device: scheme, host and port.
// [Endpoint.Origin] gives its canonical form.
type Endpoint = endpoint.Endpoint

// ParseEndpoint reads "host", "host:port" or an HTTP(S) origin. It refuses paths,
// queries and credentials in the address.
func ParseEndpoint(addr string) (Endpoint, error) { return endpoint.Parse(addr) }

// Dialer opens the connection to an endpoint whose address the caller knows by
// other means than its name, for example from the Tailscale daemon.
type Dialer func(ctx context.Context, network, addr string) (net.Conn, error)

// NewSecureClient builds a remote-control client for an HTTPS endpoint, and only
// for one: it never falls back to HTTP, follows no redirect, uses no proxy and
// always checks the certificate against the endpoint's host. dial chooses the
// address; nil looks the name up.
//
// The client has no credentials. Call [RemoteClient.Pair] with the code the device
// shows, then [RemoteClient.SetSession].
func NewSecureClient(ep Endpoint, dial Dialer) (*RemoteClient, error) {
	e, err := endpoint.Parse(ep.Origin())
	if err != nil {
		return nil, err
	}
	if e.Scheme != "https" {
		return nil, errors.New("connect: a secure client needs an HTTPS endpoint")
	}
	c := internalcontrol.NewClient(e.Origin(), "", "")
	if dial != nil {
		c.SetDialer(dial)
	}
	return &RemoteClient{c: c}, nil
}
