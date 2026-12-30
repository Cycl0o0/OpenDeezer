package system

import (
	"context"
	"crypto/tls"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/config"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/control"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/peers/endpoint"
)

// Limits of one search. A tailnet can have thousands of devices, and most of
// them are not players.
const (
	scanTime    = 3 * time.Second
	probeTime   = time.Second
	maxProbes   = 32
	probeWorker = 4
	keepPlayer  = time.Minute
	keepFailure = 15 * time.Second
)

// Suggestions looks for players among the devices of this tailnet when the user
// asked for it. It reads the daemon's list and asks each device, without any
// credential, whether a player answers on the configured port. It never searches
// an address range, a subnet route or the local network.
type Suggestions struct {
	open func() (*daemon, error)
	dial func(context.Context, netip.AddrPort) (net.Conn, error)

	mu    sync.Mutex
	known map[string]answer // by candidate.key
	after string            // candidate.order up to which the last search came
}

// Suggestion is a player that answered. Only its origin and owner are verified:
// it still has to accept a pairing code or a session.
type Suggestion struct {
	Name   string // first label of the device's DNS name
	Origin string
	Owner  string // changes when the name goes to another device or user
	Dial   func(ctx context.Context, network, addr string) (net.Conn, error)
}

type answer struct {
	player bool
	at     time.Time
}

func (a answer) fresh() bool {
	if a.player {
		return time.Since(a.at) < keepPlayer
	}
	return time.Since(a.at) < keepFailure
}

type candidate struct {
	name, origin string
	id           string
	user         uint64
	tagged       bool
	addr         netip.AddrPort
}

func (c candidate) owner() string { return fmt.Sprintf("%s/%d", c.id, c.user) }
func (c candidate) key() string   { return c.owner() + " " + c.origin }

// The user's own devices come before tagged ones, then the stable ID decides.
func (c candidate) order() string {
	if c.tagged {
		return "1" + c.id
	}
	return "0" + c.id
}

func NewSuggestions() *Suggestions {
	return &Suggestions{open: installed, dial: func(ctx context.Context, to netip.AddrPort) (net.Conn, error) {
		return (&net.Dialer{Timeout: 5 * time.Second}).DialContext(ctx, "tcp", to.String())
	}}
}

// candidates are the devices worth asking, in a stable order. Saved origins are
// left out, since a picker lists them anyway.
func (st status) candidates(cfg config.Tailnet) ([]candidate, error) {
	suffix := strings.TrimSuffix(st.CurrentTailnet.MagicDNSSuffix, ".")
	if !strings.HasSuffix(suffix, ".ts.net") {
		return nil, ErrCertificate
	}
	// A name or an address that two devices claim says nothing about either.
	names, ips := map[string]int{}, map[netip.Addr]int{}
	count := func(n node) {
		names[strings.ToLower(strings.TrimSuffix(n.DNSName, "."))]++
		for _, ip := range n.TailscaleIPs {
			ips[ip]++
		}
	}
	count(st.Self)
	for _, p := range st.Peer {
		count(p)
	}
	var out []candidate
	for _, p := range st.Peer {
		if p.ID == "" || p.ID == st.Self.ID || p.UserID == 0 || !p.Online || !p.InNetworkMap || p.ShareeNode || p.AltSharerUserID != 0 ||
			p.Expired || !p.KeyExpiry.IsZero() && !p.KeyExpiry.After(time.Now()) {
			continue
		}
		tagged := len(p.Tags) > 0
		if tagged && (cfg.PlayerTag == "" || !slices.Contains(p.Tags, cfg.PlayerTag)) ||
			!tagged && (len(st.Self.Tags) > 0 || p.UserID != st.Self.UserID) {
			continue
		}
		// Only the DNS name is shown and used. The host name is free text.
		name := strings.TrimSuffix(p.DNSName, ".")
		label, ok := strings.CutSuffix(name, "."+suffix)
		e, err := endpoint.Parse(fmt.Sprintf("https://%s:%d", name, cfg.Port))
		if !ok || strings.Contains(label, ".") || err != nil || e.Host != name || names[name] != 1 || slices.Contains(cfg.Peers, e.Origin()) {
			continue
		}
		direct := slices.DeleteFunc(slices.Clone(p.TailscaleIPs), func(ip netip.Addr) bool {
			return !directIP(ip) || ips[ip] != 1 ||
				!slices.ContainsFunc(st.Self.TailscaleIPs, func(own netip.Addr) bool { return own.Is4() == ip.Is4() })
		})
		if len(direct) == 0 {
			continue
		}
		slices.SortFunc(direct, netip.Addr.Compare)
		out = append(out, candidate{
			name: label, origin: e.Origin(), id: p.ID, user: p.UserID, tagged: tagged,
			addr: netip.AddrPortFrom(direct[0], uint16(cfg.Port)),
		})
	}
	slices.SortFunc(out, func(a, b candidate) int { return strings.Compare(a.order(), b.order()) })
	return out, nil
}

// next picks whom to ask: first the players whose answer got old, so that a
// refresh does not lose them, then the devices after the last search. The second
// result is how many of the first kind there are.
func (s *Suggestions) next(all []candidate) ([]candidate, int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	current := make(map[string]answer, len(all))
	for _, c := range all {
		if a, ok := s.known[c.key()]; ok {
			current[c.key()] = a
		}
	}
	s.known = current // devices that left are forgotten
	start := max(0, slices.IndexFunc(all, func(c candidate) bool { return c.order() > s.after }))
	var old, rest []candidate
	for i := range all {
		c := all[(start+i)%len(all)]
		if a, ok := current[c.key()]; ok && a.fresh() {
			continue
		} else if a.player {
			old = append(old, c)
		} else {
			rest = append(rest, c)
		}
	}
	old = old[:min(len(old), maxProbes)]
	return append(old, rest[:min(len(rest), maxProbes-len(old))]...), len(old)
}

// Search returns the players that answered now or within the last minute. Another
// search goes on with the devices this one had no time for. A cancelled search
// returns once its last connection is closed.
func (s *Suggestions) Search(parent context.Context, cfg config.Tailnet) ([]Suggestion, error) {
	ctx, cancel := context.WithTimeout(parent, scanTime)
	defer cancel()
	d, err := s.open()
	if err != nil {
		return nil, err
	}
	st, err := d.status(ctx)
	if err != nil {
		return nil, err
	}
	all, err := st.candidates(cfg)
	if err != nil {
		return nil, err
	}
	ask, old := s.next(all)
	jobs := make(chan int, len(ask))
	for i := range ask {
		jobs <- i
	}
	close(jobs)
	answers := make([]answer, len(ask)) // each worker owns distinct entries
	var wg sync.WaitGroup
	for range min(len(ask), probeWorker) {
		wg.Go(func() {
			for i := range jobs {
				start := time.Now()
				player := s.probe(ctx, d, ask[i])
				if ctx.Err() != nil && time.Since(start) < probeTime/2 {
					return // cut short: says nothing about this device
				}
				answers[i] = answer{player, time.Now()}
			}
		})
	}
	wg.Wait()
	if err := parent.Err(); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	reached := true
	for i, a := range answers {
		if a.at.IsZero() {
			reached = false
			continue
		}
		s.known[ask[i].key()] = a
		if i >= old && reached {
			s.after = ask[i].order()
		}
	}
	var out []Suggestion
	for _, c := range all {
		if a := s.known[c.key()]; a.player && a.fresh() {
			out = append(out, Suggestion{Name: c.name, Origin: c.origin, Owner: c.owner(), Dial: s.dialer(c, cfg)})
		}
	}
	return out, nil
}

// probe asks one device who it is. The address comes from the daemon's list, so
// no name is looked up, and the certificate has to be valid for the name.
func (s *Suggestions) probe(ctx context.Context, d *daemon, c candidate) bool {
	ctx, cancel := context.WithTimeout(ctx, probeTime)
	defer cancel()
	// An HTTP transport would go on connecting after the request was given up.
	conn, err := s.dial(ctx, c.addr)
	if err != nil {
		return false
	}
	defer func() { _ = conn.Close() }()
	hc := localClient(func(context.Context, string, string) (net.Conn, error) { return conn, nil })
	hc.Transport.(*http.Transport).TLSClientConfig = &tls.Config{RootCAs: d.roots, MinVersion: tls.VersionTLS12}
	return control.ProbePlayer(ctx, hc, c.origin) == nil
}

// dialer connects to the suggested device only. It reads the daemon's list again
// first, so nothing is sent to a device that took over the name or the address.
func (s *Suggestions) dialer(c candidate, cfg config.Tailnet) func(context.Context, string, string) (net.Conn, error) {
	return func(ctx context.Context, _, _ string) (net.Conn, error) {
		d, err := s.open()
		if err != nil {
			return nil, err
		}
		st, err := d.status(ctx)
		if err != nil {
			return nil, err
		}
		all, err := st.candidates(cfg)
		if err != nil {
			return nil, err
		}
		i := slices.IndexFunc(all, func(now candidate) bool { return now.key() == c.key() })
		if i < 0 {
			return nil, ErrGone
		}
		return s.dial(ctx, all[i].addr)
	}
}
