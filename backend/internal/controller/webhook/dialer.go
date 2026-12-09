// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package webhook

import (
	"context"
	"crypto/tls"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/agentrq/agentrq/backend/internal/service/egress"
)

// guardedDialer connects to a webhook's host only at an address it has
// checked, directly or through the proxy the environment names for it. A
// webhook's URL is its owner's to choose, so without the check it would
// reach what only the server can: its loopback, its network, a cloud's
// metadata service.
type guardedDialer struct {
	lookup       func(ctx context.Context, network, host string) ([]net.IP, error)
	dial         egress.DialFunc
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
		if isLoopback(ip) {
			return nil, fmt.Errorf("%q resolves to the loopback address %s", host, ip)
		}
		if !d.allowPrivate && egress.IsSpecialUseIP(ip) {
			return nil, fmt.Errorf("%q resolves to the special-use address %s", host, ip)
		}
	}
	// The proxy is chosen by the URL's scheme, which a delivery puts in its
	// request's context; NO_PROXY is matched against the name.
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
	return egress.Tunnel(ctx, d.dial, p, d.proxyTLS, network, addr)
}

// isLoopback is an address on the server's own machine, which no webhook
// may reach, private networks allowed or not: it would be the server calling
// itself, or whatever else listens there. 0.0.0.0 and :: connect to it too.
func isLoopback(ip net.IP) bool {
	return ip.IsLoopback() || ip.IsUnspecified()
}

// isLoopbackHost is a URL host naming the server's own machine: localhost,
// a name under it (RFC 6761), or a loopback address. The dialer refuses any
// other name that resolves to one; this says so before anything is saved.
func isLoopbackHost(host string) bool {
	h := strings.TrimSuffix(strings.ToLower(host), ".")
	if h == "localhost" || strings.HasSuffix(h, ".localhost") {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && isLoopback(ip)
}

// schemeKey carries a delivery's URL scheme to the dialer.
type schemeKey struct{}

// newHTTPClient is the client deliveries are sent with: guarded, with a
// timeout, and following no redirect, which the spec counts as a failure.
func newHTTPClient(timeout time.Duration, allowPrivate bool) *http.Client {
	return clientFor(&guardedDialer{
		lookup:       net.DefaultResolver.LookupIP,
		dial:         (&net.Dialer{Timeout: timeout}).DialContext,
		proxy:        http.ProxyFromEnvironment,
		allowPrivate: allowPrivate,
	}, timeout)
}

func clientFor(d *guardedDialer, timeout time.Duration) *http.Client {
	// Proxy stays unset: DialContext opens the tunnel itself, after the
	// address check, which net/http would run on the proxy's own address.
	return &http.Client{
		Transport: &http.Transport{DialContext: d.DialContext, TLSHandshakeTimeout: timeout, MaxIdleConnsPerHost: 4},
		Timeout:   timeout,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}
