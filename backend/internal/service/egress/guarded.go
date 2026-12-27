// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package egress

import (
	"context"
	"crypto/tls"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"time"
)

// guardedDialer connects to a host only at an address it has checked,
// directly or through the proxy the environment names for it. The URL is an
// account's to choose, so without the check it would reach what only the
// server can: its loopback, its network, a cloud's metadata service.
type guardedDialer struct {
	lookup       func(ctx context.Context, network, host string) ([]net.IP, error)
	dial         DialFunc
	proxy        func(*http.Request) (*url.URL, error)
	proxyTLS     *tls.Config
	allowPrivate bool
	// own lists the server's own addresses, which no URL may reach.
	own func() ([]net.Addr, error)
}

func (d *guardedDialer) DialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}
	ips, err := d.lookup(ctx, "ip", host)
	if err != nil {
		return nil, err
	}
	if len(ips) == 0 {
		return nil, fmt.Errorf("%q did not resolve", host)
	}
	own, err := d.own()
	if err != nil {
		return nil, fmt.Errorf("the server's own addresses: %w", err)
	}
	// Refuse the host if ANY address is refused: a name resolving to a
	// public and an internal address is the shape of a rebinding attack.
	for _, ip := range ips {
		if serverOnly(ip, own) {
			return nil, fmt.Errorf("%q resolves to %s, which only the server's own machine may reach", host, ip)
		}
		if !d.allowPrivate && IsSpecialUseIP(ip) {
			return nil, fmt.Errorf("%q resolves to the special-use address %s", host, ip)
		}
	}
	// The proxy is chosen by the URL's scheme, which the request puts in its
	// context; NO_PROXY is matched against the name.
	scheme, _ := ctx.Value(schemeKey{}).(string)
	if scheme == "" {
		scheme = "https"
	}
	p, err := d.proxy(&http.Request{URL: &url.URL{Scheme: scheme, Host: addr}})
	if err != nil {
		return nil, err
	}
	if p == nil {
		// Dial the addresses checked, never the name: resolving it again
		// would reopen the window between the check and the connection.
		// Each in turn, as a client does when the first is unreachable.
		var conn net.Conn
		for _, ip := range ips {
			if conn, err = d.dial(ctx, network, net.JoinHostPort(ip.String(), port)); err == nil || ctx.Err() != nil {
				break
			}
		}
		return conn, err
	}
	return Tunnel(ctx, d.dial, p, d.proxyTLS, network, addr)
}

// IsLoopback is an address on the server's own machine, which a URL an
// account chose may never reach, private networks allowed or not: it would
// be the server calling itself, or whatever else listens there. 0.0.0.0 and
// :: connect to it too.
func IsLoopback(ip net.IP) bool {
	return ip.IsLoopback() || ip.IsUnspecified()
}

// serverOnly is an address only the server's own machine should reach,
// private networks allowed or not: loopback, one of the server's own
// addresses, and link-local and isMetadata, where a cloud's metadata service
// answers with the instance's credentials. An IPv6 address carrying an IPv4
// one (NAT64, 6to4) is checked as that one too.
func serverOnly(ip net.IP, own []net.Addr) bool {
	for _, a := range []net.IP{ip, embeddedIPv4(ip)} {
		if a == nil {
			continue
		}
		if IsLoopback(a) || a.IsLinkLocalUnicast() || a.IsLinkLocalMulticast() || isMetadata(a) {
			return true
		}
		for _, o := range own {
			if n, ok := o.(*net.IPNet); ok && n.IP.Equal(a) {
				return true
			}
		}
	}
	return false
}

var (
	nat64     = &net.IPNet{IP: net.ParseIP("64:ff9b::"), Mask: net.CIDRMask(96, 128)}
	sixToFour = &net.IPNet{IP: net.ParseIP("2002::"), Mask: net.CIDRMask(16, 128)}
)

// embeddedIPv4 is the IPv4 address a NAT64 or 6to4 address carries, or nil.
func embeddedIPv4(ip net.IP) net.IP {
	if ip.To4() != nil || len(ip) != net.IPv6len {
		return nil
	}
	switch {
	case nat64.Contains(ip):
		return net.IP(ip[12:16]).To16()
	case sixToFour.Contains(ip):
		return net.IP(ip[2:6]).To16()
	}
	return nil
}

const (
	// DefaultTimeout bounds a request when the caller gives no timeout: a
	// receiver an account controls may accept and never answer.
	DefaultTimeout = 30 * time.Second
	// idleTimeout closes a kept-alive connection nobody reuses, so a client
	// that is dropped does not hold its sockets open.
	idleTimeout = 90 * time.Second
)

// schemeKey carries a request's URL scheme to the dialer.
type schemeKey struct{}

// schemeInContext puts each request's scheme where the dialer reads it.
type schemeInContext struct{ next http.RoundTripper }

func (t schemeInContext) RoundTrip(r *http.Request) (*http.Response, error) {
	return t.next.RoundTrip(r.WithContext(context.WithValue(r.Context(), schemeKey{}, r.URL.Scheme)))
}

// GuardedClient is a client for URLs an account chose: guarded, with a
// timeout, and following no redirect. Make one and reuse it: each has its
// own pool of connections. Through a proxy, a plain http URL is tunnelled
// with CONNECT too, which a proxy may allow only to port 443.
func GuardedClient(timeout time.Duration, allowPrivate bool) *http.Client {
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	return guardedClient(&guardedDialer{
		lookup:       net.DefaultResolver.LookupIP,
		dial:         (&net.Dialer{Timeout: timeout}).DialContext,
		proxy:        http.ProxyFromEnvironment,
		allowPrivate: allowPrivate,
		own:          net.InterfaceAddrs,
	}, timeout)
}

func guardedClient(d *guardedDialer, timeout time.Duration) *http.Client {
	// Proxy stays unset: DialContext opens the tunnel itself, after the
	// address check, which net/http would run on the proxy's own address.
	return &http.Client{
		Transport: schemeInContext{&http.Transport{DialContext: d.DialContext, TLSHandshakeTimeout: timeout, MaxIdleConnsPerHost: 4, IdleConnTimeout: idleTimeout}},
		Timeout:   timeout,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}
