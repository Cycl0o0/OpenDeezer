package system

import (
	"context"
	"encoding/json"
	"net"
	"net/netip"
	"net/url"
	"os"
	"testing"
)

// Optional read-only compatibility smoke test. Never issue a certificate,
// open an ingress socket, print device metadata or modify the network map.
func TestInstalledLocalAPI(t *testing.T) {
	path := os.Getenv("OPENDEEZER_TEST_LOCALAPI_SOCKET")
	if path == "" {
		t.Skip("set OPENDEEZER_TEST_LOCALAPI_SOCKET to exercise an installed daemon")
	}
	d := daemon{http: localClient(func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", path)
	})}
	st, err := d.status(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if st.Self.ID == "" || st.Self.UserID == 0 || len(st.Self.TailscaleIPs) == 0 || st.CurrentTailnet.MagicDNSSuffix == "" {
		t.Fatal("missing local player identity")
	}
	// LocalAPI accepts a self lookup. This exercises the wire schema only.
	// A caller on the host itself is never eligible for direct admission.
	ap := netip.AddrPortFrom(st.Self.TailscaleIPs[0], 8443)
	b, err := d.get(t.Context(), "whois?addr="+url.QueryEscape(ap.String()), 256<<10)
	if err != nil {
		t.Fatal(err)
	}
	var who whois
	if json.Unmarshal(b, &who) != nil || who.Node.StableID != st.Self.ID || who.Node.User != st.Self.UserID || who.UserProfile.ID != who.Node.User {
		t.Fatal("WhoIs and status identity mismatch")
	}
}
