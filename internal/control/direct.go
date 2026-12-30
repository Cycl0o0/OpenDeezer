package control

import (
	"crypto/tls"
	"errors"
	"net"
	"net/netip"
	"net/url"
	"strings"
)

// StartTLSOn owns an exact socket supplied by the provider. The provider
// checks address ownership before binding. Limit certificate lookups to
// this one name even when the daemon can serve multiple certificates.
func (s *Server) StartTLSOn(ln net.Listener, certificate func(*tls.ClientHelloInfo) (*tls.Certificate, error)) error {
	if s.secure == nil || certificate == nil {
		_ = ln.Close()
		return errors.New("control: direct TLS requires player policy and certificate provider")
	}
	if err := s.secure.validate(); err != nil {
		_ = ln.Close()
		return err
	}
	origin, _ := url.Parse(s.secure.Origin)
	bind, err := netip.ParseAddrPort(ln.Addr().String())
	port := origin.Port()
	if port == "" {
		port = "443"
	}
	_, actual, _ := net.SplitHostPort(ln.Addr().String())
	name := origin.Hostname()
	if err != nil || !bind.Addr().IsGlobalUnicast() || actual != port || s.addr != ln.Addr().String() ||
		net.ParseIP(name) != nil || !strings.Contains(name, ".") {
		_ = ln.Close()
		return errors.New("control: direct TLS requires exact address, origin port and DNS name")
	}
	cfg := &tls.Config{MinVersion: tls.VersionTLS12, GetCertificate: func(hello *tls.ClientHelloInfo) (*tls.Certificate, error) {
		if hello.ServerName != name {
			return nil, errors.New("control: unexpected SNI")
		}
		return certificate(hello)
	}}
	return s.serveOn(tls.NewListener(ln, cfg))
}
