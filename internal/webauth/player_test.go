package webauth

import (
	"crypto/sha256"
	"testing"
	"time"
)

func TestPlayerSessionLimitAndIsolation(t *testing.T) {
	var a, b PlayerSessions
	defer a.Clear()
	defer b.Clear()
	for _, store := range []*PlayerSessions{&a, &b} {
		store.Add("secret", "public-id", time.Now().Add(48*time.Hour))
	}
	g := a.grants[sha256.Sum256([]byte("secret"))]
	if g == nil || time.Until(g.expiry) > 12*time.Hour {
		t.Fatal("missing digest or excessive lifetime")
	}
	first, second := a.Watch("secret"), b.Watch("secret")
	if first == nil || second == nil || a.Watch("public-id") != nil {
		t.Fatal("invalid credential handling")
	}
	a.Revoke("public-id")
	select {
	case <-first:
	default:
		t.Fatal("grant still active")
	}
	select {
	case <-second:
		t.Fatal("revocation crossed listeners")
	default:
	}
}

func TestRetainPeersIsolatesBoundGrants(t *testing.T) {
	var p PlayerSessions
	defer p.Clear()
	expiry := time.Now().Add(time.Hour)
	p.AddBound("native-first", "first", "one", "phone/7", expiry)
	p.AddBound("browser-first", "second", "two", "phone/7", expiry)
	p.AddBound("native-second", "third", "three", "desk/7", expiry)
	p.Add("legacy", "four", expiry)
	events := p.Watch("browser-first")
	p.RetainPeers([]string{"phone/8", "desk/7"})
	select {
	case <-events:
	default:
		t.Fatal("previous owner's stream still active")
	}
	p.RetainPeers([]string{"phone/7", "desk/7"})
	for _, k := range []string{"native-first", "browser-first"} {
		if p.Watch(k) != nil {
			t.Fatalf("restored old grant %q", k)
		}
	}
	for _, k := range []string{"native-second", "legacy"} {
		if p.Watch(k) == nil {
			t.Fatalf("unrelated grant lost %q", k)
		}
	}
}
