package controlhost

import (
	"context"
	"errors"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/control"
)

func server(addr string, web bool) *control.Server {
	return control.New(control.Config{Addr: addr, WebRemote: web}, func() control.State { return control.State{State: "playing"} }, nil, control.Commands{}, nil)
}

func assertClosed(t *testing.T, addr string) {
	t.Helper()
	c, err := net.DialTimeout("tcp", addr, time.Second)
	if err == nil {
		_ = c.Close()
		t.Fatalf("%s still reachable", addr)
	}
}

func TestIndependentListeners(t *testing.T) {
	var m Manager
	defer m.Close()
	local := server("127.0.0.1:0", false)
	if err := m.Start(Loopback, local); err != nil {
		t.Fatal(err)
	}
	phone := server("127.0.0.1:0", true)
	if err := m.Start(WebRemote, phone); err != nil {
		t.Fatal(err)
	}
	if err := m.Start(LAN, phone); err == nil {
		t.Fatal("shared server")
	}
	if err := m.Start(WebRemote, server(local.Addr(), true)); err == nil {
		t.Fatal("port conflict accepted")
	}
	client := control.NewClient("http://"+phone.Addr(), "", "")
	if _, err := client.Status(); err == nil {
		t.Fatal("unauthorized phone")
	}
	session, err := client.Pair(phone.EnablePairing())
	if err != nil {
		t.Fatal(err)
	}
	client.SetSession(session, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	events, err := client.Events(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := <-events; !ok {
		t.Fatal("missing initial state")
	}
	m.Stop(WebRemote)
	select {
	case _, ok := <-events:
		if ok {
			t.Fatal("stream still active")
		}
	case <-time.After(time.Second):
		t.Fatal("stream survived shutdown")
	}
	assertClosed(t, phone.Addr())
	if _, err := control.NewClient("http://"+local.Addr(), "", "").Status(); err != nil {
		t.Fatal(err)
	}
	replacement := server(phone.Addr(), true)
	if err := m.Start(WebRemote, replacement); err != nil {
		t.Fatal(err)
	}
	if _, err := client.Status(); !errors.Is(err, control.ErrUnauthorized) {
		t.Fatalf("old session: %v", err)
	}
	m.Close()
	assertClosed(t, local.Addr())
	assertClosed(t, replacement.Addr())
}

func TestInjectedWildcardRejected(t *testing.T) {
	ln, err := net.Listen("tcp4", "0.0.0.0:0")
	if err != nil {
		t.Fatal(err)
	}
	s := server("127.0.0.1:0", true)
	defer s.Close()
	if err := s.StartOn(ln); err == nil {
		t.Fatal("widened loopback")
	}
	if _, err := ln.Accept(); !errors.Is(err, net.ErrClosed) {
		t.Fatal(err)
	}
}

func TestShutdownRacesPendingStarts(t *testing.T) {
	var m Manager
	var wg sync.WaitGroup
	for i := range 24 {
		wg.Go(func() {
			feature := Feature(i % 3)
			s := server("127.0.0.1:0", feature != Loopback)
			if err := m.Start(feature, s); err != nil && !errors.Is(err, net.ErrClosed) {
				t.Error(err)
			}
			m.Stop(feature)
		})
	}
	m.Close()
	wg.Wait()
	if err := m.Start(Loopback, server("127.0.0.1:0", false)); !errors.Is(err, net.ErrClosed) {
		t.Fatal(err)
	}
}

func TestConnectPairingSurvivesPhoneStop(t *testing.T) {
	var m Manager
	defer m.Close()
	lan := control.New(control.Config{Addr: "127.0.0.1:0", Token: "local-secret"}, func() control.State { return control.State{} }, nil, control.Commands{}, nil)
	if err := m.Start(LAN, lan); err != nil {
		t.Fatal(err)
	}
	phone := server("127.0.0.1:0", true)
	if err := m.Start(WebRemote, phone); err != nil {
		t.Fatal(err)
	}
	phone.EnablePairing()
	native := control.NewClient("http://"+lan.Addr(), "", "")
	grant, err := native.Pair(lan.EnableConnectPairing())
	if err != nil {
		t.Fatal(err)
	}
	native.SetSession(grant, nil)
	browser := control.NewClient("http://"+phone.Addr(), "local-secret", "")
	if _, err := browser.Status(); !errors.Is(err, control.ErrUnauthorized) {
		t.Fatalf("phone accepted local secret: %v", err)
	}
	browser.SetSession(grant, nil)
	if _, err := browser.Status(); !errors.Is(err, control.ErrUnauthorized) {
		t.Fatalf("phone accepted LAN grant: %v", err)
	}
	m.Stop(WebRemote)
	if _, err := native.Status(); err != nil {
		t.Fatalf("phone shutdown revoked Connect: %v", err)
	}
}
