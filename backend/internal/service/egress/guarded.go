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
	// Refuse the host if ANY address is refused: a name resolving to a
	// public and an internal address is the shape of a rebinding attack.
	for _, ip := range ips {
		if IsLoopback(ip) {
			return nil, fmt.Errorf("%q resolves to the loopback address %s", host, ip)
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
		// Dial the address checked, never the name: resolving it again would
		// reopen the window between the check and the connection.
		return d.dial(ctx, network, net.JoinHostPort(ips[0].String(), port))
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

// schemeKey carries a request's URL scheme to the dialer.
type schemeKey struct{}

// schemeInContext puts each request's scheme where the dialer reads it.
type schemeInContext struct{ next http.RoundTripper }

func (t schemeInContext) RoundTrip(r *http.Request) (*http.Response, error) {
	return t.next.RoundTrip(r.WithContext(context.WithValue(r.Context(), schemeKey{}, r.URL.Scheme)))
}

// GuardedClient is a client for URLs an account chose: guarded, with a
// timeout, and following no redirect.
func GuardedClient(timeout time.Duration, allowPrivate bool) *http.Client {
	return guardedClient(&guardedDialer{
		lookup:       net.DefaultResolver.LookupIP,
		dial:         (&net.Dialer{Timeout: timeout}).DialContext,
		proxy:        http.ProxyFromEnvironment,
		allowPrivate: allowPrivate,
	}, timeout)
}

func guardedClient(d *guardedDialer, timeout time.Duration) *http.Client {
	// Proxy stays unset: DialContext opens the tunnel itself, after the
	// address check, which net/http would run on the proxy's own address.
	return &http.Client{
		Transport: schemeInContext{&http.Transport{DialContext: d.DialContext, TLSHandshakeTimeout: timeout, MaxIdleConnsPerHost: 4}},
		Timeout:   timeout,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}
