package system

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/config"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/control"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/controlhost"
)

// Factory attaches the existing playback callbacks to a new, isolated player.
type Factory func(control.Config) *control.Server

type Runtime struct {
	Origin      string
	Player      *control.Server
	daemon      *daemon
	manager     *controlhost.Manager
	node        snapshot
	feature     controlhost.Feature
	controllers []string
	cert        atomic.Pointer[tls.Certificate]
	ctx         context.Context
	cancel      context.CancelFunc
	done        chan struct{}
	reason      atomic.Pointer[error]
}

// Open starts the system pilot. Interactive client-only use never calls Open.
func Open(parent context.Context, cfg config.Tailnet, hosts *controlhost.Manager, factory Factory) (*Runtime, error) {
	if !cfg.Hosting() {
		return nil, errors.New("tailnet hosting disabled")
	}
	if err := hosts.CheckDirect(); err != nil {
		return nil, err
	}
	d, err := installed()
	if err != nil {
		return nil, err
	}
	id, err := config.TailnetInstance()
	if err != nil {
		return nil, errors.New("tailnet: cannot load private installation id")
	}
	return d.open(parent, cfg, hosts, id, factory)
}

func (d *daemon) open(parent context.Context, cfg config.Tailnet, hosts *controlhost.Manager, id string, factory Factory) (*Runtime, error) {
	if err := hosts.CheckDirect(); err != nil {
		return nil, err
	}
	if !cfg.Hosting() || (cfg.Host != "both" && cfg.Host != "connect" && cfg.Host != "remote") || cfg.Port < 1 || cfg.Port > 65535 || factory == nil {
		return nil, errors.New("tailnet: invalid direct listener configuration")
	}
	ctx, cancel := context.WithCancel(parent)
	ok := false
	defer func() {
		if !ok {
			cancel()
		}
	}()
	st, err := d.status(ctx)
	if err != nil {
		return nil, err
	}
	me, err := d.inspect(st)
	if err != nil {
		return nil, err
	}
	if me.tagged && len(cfg.Controllers) == 0 {
		return nil, errors.New("tagged player needs an explicit controller list")
	}
	origin := "https://" + me.name
	if cfg.Port != 443 {
		origin += fmt.Sprintf(":%d", cfg.Port)
	}
	h := &Runtime{Origin: origin, daemon: d, manager: hosts, node: me, controllers: slices.Clone(cfg.Controllers), ctx: ctx, cancel: cancel, done: make(chan struct{}), feature: controlhost.Tailnet6}
	if me.ips[0].Is4() {
		h.feature = controlhost.Tailnet4
	}
	sockets := make([]net.Listener, 0, len(me.ips))
	defer func() {
		if !ok {
			for _, ln := range sockets {
				_ = ln.Close()
			}
		}
	}()
	for _, ip := range me.ips {
		want := netip.AddrPortFrom(ip, uint16(cfg.Port))
		ln, err := d.listen(ctx, me.device.name, want)
		if err != nil {
			return nil, err
		}
		sockets = append(sockets, ln)
		if ln.Addr().String() != want.String() {
			return nil, ErrInterface
		}
	}
	// The first issuance may involve DNS-01. Never ask for a cert before
	// checking for exposure conflicts and successfully reserving both sockets.
	pair, err := d.certificate(ctx, me.name)
	if err != nil {
		return nil, err
	}
	h.cert.Store(pair)
	if _, err := h.check(ctx); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	p := &control.HTTPSPolicy{Origin: origin, InstanceID: id, Admit: h.admit, BrowserOnly: cfg.Host == "remote", NativeOnly: cfg.Host == "connect", Scopes: scopes(cfg.Allow)}
	h.Player = factory(control.Config{Addr: sockets[0].Addr().String(), HTTPS: p, WebRemote: cfg.Browser()})
	if h.Player == nil {
		return nil, errors.New("tailnet: no player")
	}
	bound := mergeSockets(sockets, h.fail)
	if err := hosts.StartDirect(h.Player, bound, h.certificate); err != nil {
		return nil, err
	}
	ok = true
	go h.supervise()
	return h, nil
}

// scopes is what the user allowed paired devices to do besides playback. The equalizer
// is this computer's own.
func scopes(allow []string) (s control.Scope) {
	for _, a := range allow {
		switch a {
		case "queue":
			s |= control.QueueRead | control.QueueWrite
		case "library":
			s |= control.Library
		case "history":
			s |= control.History
		}
	}
	return s
}

func (h *Runtime) check(ctx context.Context) (status, error) {
	st, err := h.daemon.status(ctx)
	if err != nil {
		return status{}, err
	}
	now, err := h.daemon.inspect(st)
	if err != nil {
		return status{}, err
	}
	if h.node.selfID != now.selfID || h.node.user != now.user || h.node.name != now.name ||
		h.node.device != now.device || h.node.suffix != now.suffix || h.node.tagged != now.tagged || !slices.Equal(h.node.ips, now.ips) {
		return status{}, ErrChanged
	}
	if h.Player != nil {
		h.Player.RetainPeers(st.principals(h.controllers))
	}
	return st, nil
}

func (h *Runtime) fail(err error) {
	if h.reason.CompareAndSwap(nil, &err) {
		h.cancel()
	}
}

func (h *Runtime) certificate(hello *tls.ClientHelloInfo) (*tls.Certificate, error) {
	cert := h.cert.Load()
	if h.ctx.Err() != nil || hello.ServerName != h.node.name || cert == nil || !cert.Leaf.NotAfter.After(time.Now()) {
		return nil, ErrCertificate
	}
	return cert, nil
}

func (h *Runtime) admit(parent context.Context, remote string) (string, error) {
	if h.ctx.Err() != nil {
		return "", ErrOffline
	}
	ctx, cancel := context.WithTimeout(parent, 900*time.Millisecond)
	defer cancel()
	stop := context.AfterFunc(h.ctx, cancel)
	defer stop()
	st, err := h.check(ctx)
	if err != nil {
		if parent.Err() == nil {
			h.fail(err)
		}
		return "", err
	}
	key, err := h.daemon.identify(ctx, st, remote, h.controllers)
	if err != nil && key != "" {
		// A successful WhoIs can reveal a share or transfer before status catches up.
		current := st.principals(h.controllers)
		h.Player.RetainPeers(slices.DeleteFunc(current, func(p string) bool { return p == key }))
	}
	if err != nil || ctx.Err() != nil || h.ctx.Err() != nil {
		return "", ErrPeer
	}
	return key, nil
}

func (h *Runtime) supervise() {
	defer close(h.done)
	defer h.cert.Store(nil)
	defer h.manager.StopOwned(h.feature, h.Player)
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	renew := time.Now().Add(time.Hour)
	var renewal <-chan certResult
	for {
		select {
		case <-h.ctx.Done():
			return
		case result := <-renewal:
			if result.err != nil {
				h.fail(result.err)
				return
			}
			h.cert.Store(result.pair)
			renew = time.Now().Add(time.Hour)
			renewal = nil
		case <-ticker.C:
			if _, err := h.check(h.ctx); err != nil {
				h.fail(err)
				return
			}
			if renewal == nil && (time.Now().After(renew) || time.Until(h.cert.Load().Leaf.NotAfter) < time.Hour) {
				// Continue reconciling ingress and idle grants during DNS validation.
				renewal = h.renewCertificate()
			}
		}
	}
}

type certResult struct {
	pair *tls.Certificate
	err  error
}

func (h *Runtime) renewCertificate() <-chan certResult {
	result := make(chan certResult, 1)
	go func() {
		ctx, stop := context.WithTimeout(h.ctx, 5*time.Second)
		defer stop()
		pair, err := h.daemon.certificate(ctx, h.node.name)
		result <- certResult{pair, err}
	}()
	return result
}

// Err reports the reason for an involuntary stop. Close waits for every
// published socket to leave the host manager before returning.
func (h *Runtime) Err() error {
	if v := h.reason.Load(); v != nil {
		return *v
	}
	return h.ctx.Err()
}
func (h *Runtime) Close()                { h.cancel(); <-h.done; h.cert.Store(nil) }
func (h *Runtime) Done() <-chan struct{} { return h.done }

// A single TLS server and auth store must serve both A and AAAA. In particular
// a paired phone can change address family without consuming a second code.
type socketGroup struct {
	net.Listener
	all      []net.Listener
	incoming chan net.Conn
	done     chan struct{}
	once     sync.Once
}

func mergeSockets(list []net.Listener, fail func(error)) net.Listener {
	g := &socketGroup{Listener: list[0], all: list, incoming: make(chan net.Conn), done: make(chan struct{})}
	for _, ln := range list {
		go func() {
			for {
				c, err := ln.Accept()
				if err != nil {
					if e, ok := err.(net.Error); ok && e.Temporary() {
						time.Sleep(50 * time.Millisecond)
						continue
					}
					fail(net.ErrClosed)
					_ = g.Close()
					return
				}
				select {
				case g.incoming <- c:
				case <-g.done:
					_ = c.Close()
					return
				}
			}
		}()
	}
	return g
}

func (g *socketGroup) Accept() (net.Conn, error) {
	select {
	case <-g.done:
		return nil, net.ErrClosed
	case c := <-g.incoming:
		return c, nil
	}
}
func (g *socketGroup) Close() error {
	g.once.Do(func() {
		close(g.done)
		for _, ln := range g.all {
			_ = ln.Close()
		}
	})
	return nil
}
