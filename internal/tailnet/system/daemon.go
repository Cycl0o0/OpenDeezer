// Package system hosts a player through the installed Linux Tailscale service.
// The local daemon owns enrollment, policy, keys and certificate issuance.
package system

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/peers/endpoint"
)

var (
	ErrDaemon      = errors.New("Tailscale LocalAPI unavailable or not permitted")
	ErrOffline     = errors.New("Tailscale is offline or signed out")
	ErrIdentity    = errors.New("Tailscale ownership could not be verified")
	ErrCertificate = errors.New("Tailscale HTTPS unavailable: check certificate permissions, DNS name and HTTPS enablement")
	ErrInterface   = errors.New("cannot establish device-bound ingress on an active Tailscale interface")
	ErrPeer        = errors.New("unapproved Tailscale controller")
	ErrChanged     = errors.New("Tailscale identity, name, interface or address changed")
	ErrGone        = errors.New("this Tailscale device is offline or has changed owner: search again")
	ErrUnsupported = errors.New("direct Tailscale hosting requires Linux and a system daemon")
)

type daemon struct {
	http   *http.Client
	device func([]netip.Addr) (link, error)
	listen func(context.Context, string, netip.AddrPort) (net.Listener, error)
	roots  *x509.CertPool
}

type node struct {
	ID                                        string
	UserID                                    uint64
	DNSName                                   string
	TailscaleIPs                              []netip.Addr
	Tags                                      []string
	AltSharerUserID                           uint64
	ShareeNode, Expired, Online, InNetworkMap bool
	KeyExpiry                                 time.Time
}
type status struct {
	BackendState   string
	Self           node
	CertDomains    []string
	Peer           map[string]node
	CurrentTailnet struct{ MagicDNSSuffix string }
}
type whois struct {
	Node struct {
		StableID                     string
		User, Sharer                 uint64
		Tags                         []string
		Addresses                    []netip.Prefix
		Expired, UnsignedPeerAPIOnly bool
		KeyExpiry                    time.Time
	}
	UserProfile struct{ ID uint64 }
}

func localClient(dial func(context.Context, string, string) (net.Conn, error)) *http.Client {
	return &http.Client{
		Transport:     &http.Transport{DialContext: dial, DisableKeepAlives: true, DisableCompression: true, MaxResponseHeaderBytes: 16 << 10},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		Timeout:       2 * time.Minute,
	}
}

// Never consult an HTTP proxy or include a daemon response body or URL in errors.
func (d *daemon) get(ctx context.Context, path string, limit int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", "http://local-tailscaled.sock/localapi/v0/"+path, nil)
	if err != nil {
		return nil, ErrDaemon
	}
	resp, err := d.http.Do(req)
	if err != nil {
		return nil, ErrDaemon
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, ErrDaemon
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil || int64(len(b)) > limit {
		return nil, ErrDaemon
	}
	return b, nil
}

func (d *daemon) status(ctx context.Context) (status, error) {
	var st status
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	b, err := d.get(ctx, "status", 16<<20)
	if err != nil || json.Unmarshal(b, &st) != nil {
		return status{}, ErrDaemon
	}
	if st.BackendState != "Running" || !st.Self.Online {
		return status{}, ErrOffline
	}
	return st, nil
}

func (d *daemon) certificate(ctx context.Context, name string) (*tls.Certificate, error) {
	b, err := d.get(ctx, "cert/"+url.PathEscape(name)+"?type=pair&min_validity=1h0m0s", 128<<10)
	if err != nil {
		return nil, ErrCertificate
	}
	defer clear(b)
	pair, err := tls.X509KeyPair(b, b)
	if err != nil || pair.Leaf == nil {
		return nil, ErrCertificate
	}
	chain := x509.NewCertPool()
	for _, der := range pair.Certificate[1:] {
		cert, err := x509.ParseCertificate(der)
		if err != nil {
			return nil, ErrCertificate
		}
		chain.AddCert(cert)
	}
	if _, err := pair.Leaf.Verify(x509.VerifyOptions{DNSName: name, Roots: d.roots, Intermediates: chain}); err != nil ||
		time.Until(pair.Leaf.NotAfter) < time.Minute {
		return nil, ErrCertificate
	}
	return &pair, nil
}

var (
	v4Range = netip.MustParsePrefix("100.64.0.0/10")
	v6Range = netip.MustParsePrefix("fd7a:115c:a1e0::/48")
)

func directIP(ip netip.Addr) bool {
	return ip.Zone() == "" && (v4Range.Contains(ip) || v6Range.Contains(ip))
}

// The kernel binds to an interface index. A replacement can reuse the
// daemon's old interface name and addresses but have a new index.
type link struct {
	name  string
	index int
}

type snapshot struct {
	selfID, name, suffix string
	device               link
	user                 uint64
	ips                  []netip.Addr
	tagged               bool
}

func (d *daemon) inspect(st status) (snapshot, error) {
	me := st.Self
	if me.ID == "" || me.UserID == 0 || me.Expired || me.ShareeNode || me.AltSharerUserID != 0 ||
		!me.KeyExpiry.IsZero() && !me.KeyExpiry.After(time.Now()) {
		return snapshot{}, ErrIdentity
	}
	name := strings.TrimSuffix(me.DNSName, ".")
	suffix := strings.TrimSuffix(st.CurrentTailnet.MagicDNSSuffix, ".")
	if suffix == "" || !strings.HasSuffix(name, "."+suffix) || !slices.Contains(st.CertDomains, name) {
		return snapshot{}, ErrCertificate
	}
	e, err := endpoint.Parse("https://" + name)
	if err != nil || e.Host != name || !strings.HasSuffix(name, ".ts.net") {
		return snapshot{}, ErrCertificate
	}
	ips := slices.Clone(me.TailscaleIPs)
	if len(ips) == 0 || len(ips) > 2 {
		return snapshot{}, ErrInterface
	}
	slices.SortFunc(ips, netip.Addr.Compare)
	for i, ip := range ips {
		if !directIP(ip) || i > 0 && ips[i-1].Is4() == ip.Is4() {
			return snapshot{}, ErrInterface
		}
	}
	dev, err := d.device(ips)
	if err != nil || dev.name == "" || dev.index <= 0 {
		return snapshot{}, ErrInterface
	}
	return snapshot{
		selfID: me.ID, name: name, device: dev, suffix: suffix,
		user: me.UserID, ips: ips, tagged: len(me.Tags) > 0,
	}, nil
}

func (d *daemon) identify(ctx context.Context, st status, remote string, allow []string) (string, error) {
	ap, err := netip.ParseAddrPort(remote)
	if err != nil || ap.Port() == 0 || !directIP(ap.Addr()) || slices.Contains(st.Self.TailscaleIPs, ap.Addr()) {
		return "", ErrPeer
	}
	// The address must be unambiguous in the network map before WhoIs.
	// A routed source, an address collision, or a stale local node gets no grant.
	var mapped node
	var principal string
	for _, p := range st.Peer {
		if !slices.Contains(p.TailscaleIPs, ap.Addr()) {
			continue
		}
		if principal != "" {
			return "", ErrPeer
		}
		mapped = p
		principal = st.principal(p, allow)
		if principal == "" {
			return "", ErrPeer
		}
	}
	if principal == "" {
		return "", ErrPeer
	}
	b, err := d.get(ctx, "whois?addr="+url.QueryEscape(remote), 256<<10)
	if err != nil {
		return "", ErrPeer
	}
	var who whois
	if json.Unmarshal(b, &who) != nil {
		return "", ErrPeer
	}
	n := who.Node
	if n.StableID != mapped.ID || n.User != mapped.UserID || who.UserProfile.ID != n.User ||
		n.Sharer != 0 || n.Expired || n.UnsignedPeerAPIOnly || len(n.Tags) > 0 ||
		!n.KeyExpiry.IsZero() && !n.KeyExpiry.After(time.Now()) ||
		!slices.Contains(n.Addresses, netip.PrefixFrom(ap.Addr(), ap.Addr().BitLen())) {
		// A definitive identity disagreement supersedes a stale network map.
		// Return the previous principal only for revocation, never for admission.
		return principal, ErrPeer
	}
	return principal, nil
}

// principal is common to WhoIs admission and idle-session reconciliation.
// Reachability can come and go without changing enrollment. Never use a
// display name or transient online bit as a grant owner.
func (st status) principal(p node, allow []string) string {
	if p.ID == "" || p.ID == st.Self.ID || p.UserID == 0 || !p.InNetworkMap || p.ShareeNode || p.AltSharerUserID != 0 ||
		p.Expired || len(p.Tags) > 0 || !p.KeyExpiry.IsZero() && !p.KeyExpiry.After(time.Now()) {
		return ""
	}
	if len(allow) > 0 {
		if !slices.Contains(allow, fmt.Sprintf("%s/%d", p.ID, p.UserID)) {
			return ""
		}
	} else if len(st.Self.Tags) > 0 || p.UserID != st.Self.UserID {
		return ""
	}
	return fmt.Sprintf("%s/%d/%s/%d", st.Self.ID, st.Self.UserID, p.ID, p.UserID)
}

func (st status) principals(allow []string) []string {
	var eligible []string
	for _, p := range st.Peer {
		if principal := st.principal(p, allow); principal != "" {
			eligible = append(eligible, principal)
		}
	}
	return eligible
}
