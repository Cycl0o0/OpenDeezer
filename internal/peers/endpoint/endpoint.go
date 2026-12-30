// Package endpoint parses Connect origins without depending on session storage.
package endpoint

import (
	"errors"
	"net"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
)

type Endpoint struct {
	Scheme, Host               string
	Port                       uint16
	Provider, Source           string
	VerifiedNodeID, InstanceID string
}

func (e Endpoint) Authority() string {
	return net.JoinHostPort(e.Host, strconv.Itoa(int(e.Port)))
}

func (e Endpoint) Origin() string { return e.Scheme + "://" + e.Authority() }

// Address survives legacy string picker and bridge APIs.
func (e Endpoint) Address() string {
	if e.Scheme == "http" {
		return e.Authority()
	}
	return e.Origin()
}

var errInvalid = errors.New("invalid Connect origin")

func Parse(input string) (Endpoint, error) {
	s := strings.TrimSpace(input)
	if s == "" || strings.ContainsAny(s, "?#%") {
		return Endpoint{}, errInvalid
	}
	if !strings.Contains(s, "://") {
		if ip, err := netip.ParseAddr(s); err == nil && ip.Is6() {
			s = "[" + s + "]"
		}
		s = "http://" + s
	}
	u, err := url.Parse(s)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil || u.Host == "" || strings.HasSuffix(u.Host, ":") || (u.Path != "" && u.Path != "/") {
		return Endpoint{}, errInvalid
	}
	host := strings.ToLower(u.Hostname())
	if ip, err := netip.ParseAddr(host); err == nil {
		if ip.Is6() != strings.HasPrefix(u.Host, "[") {
			return Endpoint{}, errInvalid
		}
		host = ip.String()
	} else {
		host = strings.TrimSuffix(host, ".")
		if strings.HasPrefix(u.Host, "[") || len(host) > 253 {
			return Endpoint{}, errInvalid
		}
		// Some system resolvers accept octal, abbreviated and hex IPv4.
		numeric := true
		for _, label := range strings.Split(host, ".") {
			if strings.Trim(label, "0123456789") != "" && (!strings.HasPrefix(label, "0x") || strings.Trim(label[2:], "0123456789abcdef") != "") {
				numeric = false
			}
			if len(label) == 0 || len(label) > 63 || label[0] == '-' || strings.HasSuffix(label, "-") || strings.Trim(label, "abcdefghijklmnopqrstuvwxyz0123456789-") != "" {
				return Endpoint{}, errInvalid
			}
		}
		if numeric {
			return Endpoint{}, errInvalid
		}
	}
	e := Endpoint{Scheme: u.Scheme, Host: host, Port: 7654, Provider: "lan", Source: "manual"}
	if u.Scheme == "https" {
		e.Port = 443
		e.Provider = "https"
	}
	if u.Port() != "" {
		port, err := strconv.ParseUint(u.Port(), 10, 16)
		if err != nil || port == 0 {
			return Endpoint{}, errInvalid
		}
		e.Port = uint16(port)
	}
	return e, nil
}
