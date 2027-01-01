// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package egress

import (
	"cmp"
	"context"
	"crypto/tls"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/agentrq/agentrq/backend/internal/service/recovery"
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
	// proxyResolves lets the proxy have a public name this machine cannot
	// resolve.
	proxyResolves bool
	// timeout is what connecting may take, to whichever of a host's addresses;
	// zero is no limit of its own.
	timeout time.Duration
	// own lists the server's own addresses, which no URL may reach.
	own func() ([]net.Addr, error)
}

func (d *guardedDialer) DialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}
	// A server behind a proxy may have no DNS for outside names, or one that
	// never answers for them, which must leave the proxy its time.
	var resolver *url.URL
	if d.proxyResolves && PublicName(host) {
		resolver, _ = d.proxyFor(ctx, addr)
	}
	lookupCtx := ctx
	if resolver != nil && d.timeout > 0 {
		var cancel context.CancelFunc
		lookupCtx, cancel = context.WithTimeout(ctx, d.timeout/4)
		defer cancel()
	}
	ips, err := d.lookup(lookupCtx, "ip", host)
	if err != nil {
		if resolver != nil {
			return d.tunnel(ctx, resolver, network, addr)
		}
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
		// NAT64 stands for the IPv4 address it carries, on a network with
		// none of its own: that one is judged.
		judged := ip
		if ip.To4() == nil && nat64.Contains(ip) {
			judged = embeddedIPv4(ip)
		}
		if !d.allowPrivate && IsSpecialUseIP(judged) {
			return nil, fmt.Errorf("%q resolves to the special-use address %s", host, ip)
		}
	}
	p, err := d.proxyFor(ctx, addr)
	if err != nil {
		return nil, err
	}
	if p == nil {
		// Dial the addresses checked, never the name: resolving it again
		// would reopen the window between the check and the connection.
		return d.dialFirst(ctx, network, port, ips)
	}
	return d.tunnel(ctx, p, network, addr)
}

// tunnel is Tunnel within the client's time: net/http leaves a dial running
// after its request has given up, so a proxy that never answers would hold the
// connection for good.
func (d *guardedDialer) tunnel(ctx context.Context, p *url.URL, network, addr string) (net.Conn, error) {
	if d.timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, d.timeout)
		defer cancel()
	}
	return Tunnel(ctx, d.dial, p, d.proxyTLS, network, addr)
}

// proxyFor is the proxy for addr, or nil: it is chosen by the URL's scheme,
// which the request puts in its context, and NO_PROXY is matched against the
// name.
func (d *guardedDialer) proxyFor(ctx context.Context, addr string) (*url.URL, error) {
	scheme, _ := ctx.Value(schemeKey{}).(string)
	if scheme == "" {
		scheme = "https"
	}
	return d.proxy(&http.Request{URL: &url.URL{Scheme: scheme, Host: addr}})
}

// nextAfter is how long an address has before the next one is tried as well,
// as net.Dialer does between IPv6 and IPv4.
const nextAfter = 300 * time.Millisecond

// dialFirst connects to whichever of ips answers first. The next address is
// tried as soon as one fails or after nextAfter, and none is given up for it:
// one behind a broken IPv6 route holds nobody up, and a slow one still wins.
func (d *guardedDialer) dialFirst(ctx context.Context, network, port string, ips []net.IP) (net.Conn, error) {
	ips = alternate(ips)
	wait := nextAfter
	var cancel context.CancelFunc
	if d.timeout > 0 {
		ctx, cancel = context.WithTimeout(ctx, d.timeout)
		// A short time still has room to start every address.
		wait = min(wait, d.timeout/time.Duration(len(ips)))
	} else {
		ctx, cancel = context.WithCancel(ctx)
	}

	type attempt struct {
		conn net.Conn
		err  error
	}
	done := make(chan attempt, len(ips))
	started, pending := 0, 0
	start := func() {
		to := net.JoinHostPort(ips[started].String(), port)
		started, pending = started+1, pending+1
		recovery.Go("egress: dialing an address", func() {
			a := attempt{err: errNoAttempt}
			defer func() { done <- a }() // also after a panic, or nobody hears of it
			a.conn, a.err = d.dial(ctx, network, to)
		})
	}
	defer func() {
		cancel()
		// One that connects after the first is closed.
		left := pending
		recovery.Go("egress: closing spare connections", func() {
			for range left {
				if a := <-done; a.conn != nil && a.err == nil {
					_ = a.conn.Close()
				}
			}
		})
	}()

	start()
	next := time.NewTimer(wait)
	defer next.Stop()
	var failed error
	for {
		more := next.C
		if started == len(ips) {
			more = nil
		}
		select {
		case <-more:
			start()
			next.Reset(wait)
		case a := <-done:
			pending--
			if a.err == nil {
				return a.conn, nil
			}
			failed = cmp.Or(failed, a.err)
			if started < len(ips) && ctx.Err() == nil {
				start()
				next.Reset(wait)
			} else if pending == 0 {
				return nil, failed
			}
		}
	}
}

// alternate has the two kinds of address take turns, the first one's kind
// first, so that the second attempt is over the other.
func alternate(ips []net.IP) []net.IP {
	var first, other []net.IP
	for _, ip := range ips {
		if (ip.To4() == nil) == (ips[0].To4() == nil) {
			first = append(first, ip)
		} else {
			other = append(other, ip)
		}
	}
	turns := make([]net.IP, 0, len(ips))
	for i := range ips {
		if i < len(first) {
			turns = append(turns, first[i])
		}
		if i < len(other) {
			turns = append(turns, other[i])
		}
	}
	return turns
}

// PublicName is a host name that can be one outside this machine's network: it
// has a dot, is not under a name kept for a network's own, and ends in no
// number, decimal or hex, as a short form of an address does.
func PublicName(host string) bool {
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	last := host[strings.LastIndex(host, ".")+1:]
	return strings.Contains(host, ".") && last != "" && last[0] >= 'a' && last[0] <= 'z' &&
		!slices.Contains(privateSuffixes, last) && !strings.HasSuffix(host, ".home.arpa")
}

// privateSuffixes are the last labels no name outside a network has.
var privateSuffixes = []string{"localhost", "local", "internal", "lan"}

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
	return newGuardedClient(timeout, guardedDialer{allowPrivate: allowPrivate})
}

// PublicClient is GuardedClient for public addresses only, which also leaves a
// public name this machine cannot resolve to the proxy, so a server with no
// DNS for outside names still reaches them through it.
func PublicClient(timeout time.Duration) *http.Client {
	return newGuardedClient(timeout, guardedDialer{proxyResolves: true})
}

func newGuardedClient(timeout time.Duration, d guardedDialer) *http.Client {
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	d.lookup, d.proxy, d.own, d.timeout = net.DefaultResolver.LookupIP, http.ProxyFromEnvironment, net.InterfaceAddrs, timeout
	d.dial = (&net.Dialer{Timeout: timeout}).DialContext
	return guardedClient(&d, timeout)
}

func guardedClient(d *guardedDialer, timeout time.Duration) *http.Client {
	// Proxy stays unset: DialContext opens the tunnel itself, after the
	// address check, which net/http would run on the proxy's own address.
	return &http.Client{
		Transport: schemeInContext{&http.Transport{DialContext: d.DialContext, ForceAttemptHTTP2: true, TLSHandshakeTimeout: timeout, MaxIdleConnsPerHost: 4, IdleConnTimeout: idleTimeout}},
		Timeout:   timeout,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}
