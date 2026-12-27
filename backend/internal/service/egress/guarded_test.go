// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package egress

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

var errDown = errors.New("down")

func lookupOf(ips ...string) func(context.Context, string, string) ([]net.IP, error) {
	return func(context.Context, string, string) ([]net.IP, error) {
		out := make([]net.IP, len(ips))
		for i, s := range ips {
			out[i] = net.ParseIP(s)
		}
		return out, nil
	}
}

// noOwn is a server with no address of its own beyond loopback.
func noOwn() ([]net.Addr, error) { return nil, nil }

func TestTheGuardedDialerRefusesSpecialUseAddresses(t *testing.T) {
	ctx := context.Background()
	var dialed string
	dial := func(_ context.Context, _, addr string) (net.Conn, error) { dialed = addr; return nil, errDown }
	noProxy := func(*http.Request) (*url.URL, error) { return nil, nil }

	d := &guardedDialer{lookup: lookupOf("93.184.216.34", "10.0.0.1"), dial: dial, proxy: noProxy, own: noOwn}
	if _, err := d.DialContext(ctx, "tcp", "x.io:443"); err == nil || !strings.Contains(err.Error(), "special-use") {
		t.Errorf("a private address: err = %v", err)
	}
	d.allowPrivate = true
	// Both are tried, the last one last.
	if _, err := d.DialContext(ctx, "tcp", "x.io:443"); !errors.Is(err, errDown) || dialed != "10.0.0.1:443" {
		t.Errorf("allowed: dialed %q, err = %v", dialed, err)
	}
	// Never what only the server's machine should reach: loopback, the
	// unspecified address that reaches it, link-local, where a cloud's
	// metadata service answers, in an IPv6 address too, and the server's
	// own addresses.
	d.own = func() ([]net.Addr, error) {
		return []net.Addr{&net.IPAddr{IP: net.ParseIP("10.9.9.9")}, &net.IPNet{IP: net.ParseIP("10.0.0.5"), Mask: net.CIDRMask(24, 32)}}, nil
	}
	for _, ip := range []string{"127.0.0.1", "::1", "0.0.0.0", "169.254.169.254", "fe80::1", "ff02::1",
		"64:ff9b::a9fe:a9fe", "2002:a9fe:a9fe::1", "64:ff9b::7f00:1", "10.0.0.5"} {
		dialed = ""
		d.lookup = lookupOf("93.184.216.34", ip)
		if _, err := d.DialContext(ctx, "tcp", "x.io:443"); err == nil || !strings.Contains(err.Error(), "only the server's own machine") || dialed != "" {
			t.Errorf("%s, private allowed: dialed %q, err = %v", ip, dialed, err)
		}
	}
	// The other addresses of a private network, and those an IPv6 address
	// carries, are the allowed private network's.
	for _, ip := range []string{"10.0.0.6", "64:ff9b::a00:6", "2002:a00:6::1", "fd00::1"} {
		dialed = ""
		d.lookup = lookupOf(ip)
		if _, err := d.DialContext(ctx, "tcp", "x.io:443"); !errors.Is(err, errDown) || dialed == "" {
			t.Errorf("%s, private allowed: dialed %q, err = %v", ip, dialed, err)
		}
	}
	d.own = func() ([]net.Addr, error) { return nil, errDown }
	if _, err := d.DialContext(ctx, "tcp", "x.io:443"); !errors.Is(err, errDown) || !strings.Contains(err.Error(), "own addresses") {
		t.Errorf("own addresses unknown: err = %v", err)
	}
	d.own = noOwn
	// Each checked address in turn, until one connects; a canceled request
	// tries no more.
	var tried []string
	d.lookup = lookupOf("10.0.0.6", "10.0.0.7", "10.0.0.8")
	d.dial = func(_ context.Context, _, addr string) (net.Conn, error) {
		tried = append(tried, addr)
		if addr == "10.0.0.7:443" {
			return &net.TCPConn{}, nil
		}
		return nil, errDown
	}
	if c, err := d.DialContext(ctx, "tcp", "x.io:443"); err != nil || c == nil || len(tried) != 2 {
		t.Errorf("fallback: tried %v, err = %v", tried, err)
	}
	tried = nil
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := d.DialContext(canceled, "tcp", "x.io:443"); !errors.Is(err, errDown) || len(tried) != 1 {
		t.Errorf("canceled: tried %v, err = %v", tried, err)
	}
	d.dial = dial
	d = &guardedDialer{lookup: lookupOf(), dial: dial, proxy: noProxy, own: noOwn}
	if _, err := d.DialContext(ctx, "tcp", "x.io:443"); err == nil || !strings.Contains(err.Error(), "did not resolve") {
		t.Errorf("no address: err = %v", err)
	}
	d.lookup = func(context.Context, string, string) ([]net.IP, error) { return nil, errDown }
	if _, err := d.DialContext(ctx, "tcp", "x.io:443"); !errors.Is(err, errDown) {
		t.Errorf("lookup: err = %v", err)
	}
	if _, err := d.DialContext(ctx, "tcp", "no-port"); err == nil {
		t.Error("an address without a port was dialed")
	}
	// Through a proxy chosen by the request's scheme.
	var scheme string
	d = &guardedDialer{lookup: lookupOf("93.184.216.34"), dial: dial, proxyTLS: &tls.Config{}, own: noOwn,
		proxy: func(r *http.Request) (*url.URL, error) {
			scheme = r.URL.Scheme
			return url.Parse("http://proxy.local:3128")
		}}
	if _, err := d.DialContext(context.WithValue(ctx, schemeKey{}, "http"), "tcp", "x.io:80"); err == nil || scheme != "http" || dialed != "proxy.local:3128" {
		t.Errorf("proxied: scheme %q, dialed %q, err = %v", scheme, dialed, err)
	}
	d.proxy = func(r *http.Request) (*url.URL, error) { scheme = r.URL.Scheme; return nil, errDown }
	if _, err := d.DialContext(ctx, "tcp", "x.io:443"); !errors.Is(err, errDown) || scheme != "https" {
		t.Errorf("proxy error: scheme %q, err = %v", scheme, err)
	}
}

func TestTheGuardedClientRefusesLoopbackEvenWithPrivateNetworksAllowed(t *testing.T) {
	rcv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Location", "http://elsewhere.invalid/")
		w.WriteHeader(http.StatusFound)
	}))
	t.Cleanup(rcv.Close)
	for _, allowPrivate := range []bool{false, true} {
		_, err := GuardedClient(time.Second, allowPrivate).Post(rcv.URL, "application/json", nil)
		if err == nil || !strings.Contains(err.Error(), "resolves to 127.0.0.1, which only the server's own machine may reach") {
			t.Errorf("allowPrivate %v: err = %v", allowPrivate, err)
		}
	}
	// A private address, allowed: reached through the scheme's proxy choice,
	// and a redirect is answered, not followed. The receiver stands in for
	// 10.0.0.7.
	_, port, _ := net.SplitHostPort(strings.TrimPrefix(rcv.URL, "http://"))
	var scheme string
	d := &guardedDialer{
		lookup: lookupOf("10.0.0.7"),
		dial: func(ctx context.Context, network, addr string) (net.Conn, error) {
			if addr != "10.0.0.7:"+port {
				return nil, fmt.Errorf("dialed %s", addr)
			}
			return (&net.Dialer{}).DialContext(ctx, network, "127.0.0.1:"+port)
		},
		proxy:        func(r *http.Request) (*url.URL, error) { scheme = r.URL.Scheme; return nil, nil },
		allowPrivate: true,
		own:          noOwn,
	}
	res, err := guardedClient(d, time.Second).Post("http://hooks.example:"+port+"/in", "application/json", nil)
	if err != nil || res.StatusCode != http.StatusFound || scheme != "http" {
		t.Fatalf("private, allowed: scheme %q, err = %v", scheme, err)
	}
	res.Body.Close()
}

func TestAGuardedClientWithNoTimeoutHasTheDefault(t *testing.T) {
	c := GuardedClient(0, false)
	if c.Timeout != DefaultTimeout {
		t.Errorf("timeout = %v", c.Timeout)
	}
	if tr := c.Transport.(schemeInContext).next.(*http.Transport); tr.IdleConnTimeout != idleTimeout || tr.TLSHandshakeTimeout != DefaultTimeout {
		t.Errorf("transport = idle %v, handshake %v", tr.IdleConnTimeout, tr.TLSHandshakeTimeout)
	}
}

func TestEmbeddedIPv4(t *testing.T) {
	for ip, want := range map[string]string{
		"64:ff9b::a9fe:a9fe": "169.254.169.254", "2002:a9fe:a9fe::1": "169.254.169.254",
		"2001:db8::1": "", "169.254.169.254": "", "::ffff:10.0.0.1": "",
	} {
		got := embeddedIPv4(net.ParseIP(ip))
		if (want == "" && got != nil) || (want != "" && !got.Equal(net.ParseIP(want))) {
			t.Errorf("embeddedIPv4(%s) = %v, want %q", ip, got, want)
		}
	}
	if embeddedIPv4(net.IP{1, 2, 3}) != nil {
		t.Error("a malformed address carried one")
	}
}

func TestIsLoopback(t *testing.T) {
	for ip, want := range map[string]bool{
		"127.0.0.1": true, "127.8.9.10": true, "::1": true, "0.0.0.0": true, "::": true, "::ffff:127.0.0.1": true,
		"10.0.0.1": false, "93.184.216.34": false,
	} {
		if got := IsLoopback(net.ParseIP(ip)); got != want {
			t.Errorf("IsLoopback(%s) = %v, want %v", ip, got, want)
		}
	}
}

// A dial function of its own turns a transport's HTTP/2 off; a push service
// may want it.
func TestAGuardedClientSpeaksHTTP2(t *testing.T) {
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	srv.EnableHTTP2 = true
	srv.StartTLS()
	defer srv.Close()
	d := &guardedDialer{
		lookup: lookupOf("93.184.216.34"),
		dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, network, srv.Listener.Addr().String())
		},
		proxy: func(*http.Request) (*url.URL, error) { return nil, nil },
		own:   noOwn,
	}
	c := guardedClient(d, time.Second)
	c.Transport.(schemeInContext).next.(*http.Transport).TLSClientConfig = srv.Client().Transport.(*http.Transport).TLSClientConfig.Clone()
	res, err := c.Get("https://example.com/")
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.ProtoMajor != 2 {
		t.Errorf("spoke %s", res.Proto)
	}
}

// dials is a host's addresses answered one by one, as how says, and what was
// dialed in which order.
type dials struct {
	mu   sync.Mutex
	seen []string
}

func (d *dials) dialer(timeout time.Duration, how func(ctx context.Context, addr string) (net.Conn, error), ips ...string) *guardedDialer {
	return &guardedDialer{
		lookup: lookupOf(ips...),
		dial: func(ctx context.Context, _, addr string) (net.Conn, error) {
			d.mu.Lock()
			d.seen = append(d.seen, addr)
			d.mu.Unlock()
			return how(ctx, addr)
		},
		proxy:   func(*http.Request) (*url.URL, error) { return nil, nil },
		own:     noOwn,
		timeout: timeout,
	}
}

func (d *dials) dialed() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return slices.Clone(d.seen)
}

// silent never answers, as over a broken IPv6 route.
func silent(ctx context.Context) (net.Conn, error) {
	<-ctx.Done()
	return nil, ctx.Err()
}

// The other kind of address is tried a moment after one that does not answer,
// which is given up once another has the connection.
func TestASilentAddressHoldsNobodyUp(t *testing.T) {
	var d dials
	given := make(chan struct{}, 2)
	conn, _ := net.Pipe()
	g := d.dialer(10*time.Second, func(ctx context.Context, addr string) (net.Conn, error) {
		if addr == "93.184.216.34:443" {
			return conn, nil
		}
		defer func() { given <- struct{}{} }()
		return silent(ctx)
	}, "2606:4700::1", "2606:4700::2", "93.184.216.34")
	start := time.Now()
	got, err := g.DialContext(context.Background(), "tcp", "x.io:443")
	if err != nil || got != conn || time.Since(start) > 2*time.Second {
		t.Fatalf("got %v in %v: %v", got, time.Since(start), err)
	}
	if want := []string{"[2606:4700::1]:443", "93.184.216.34:443"}; !slices.Equal(d.dialed(), want) {
		t.Errorf("dialed %q, want %q", d.dialed(), want)
	}
	select {
	case <-given:
	case <-time.After(2 * time.Second):
		t.Error("the silent address is still dialed")
	}
}

// A slow address is not given up when the next one is tried, and wins if it
// is the one that answers.
func TestASlowAddressStillWins(t *testing.T) {
	var d dials
	conn, _ := net.Pipe()
	g := d.dialer(10*time.Second, func(ctx context.Context, addr string) (net.Conn, error) {
		if addr != "93.184.216.34:443" {
			return silent(ctx)
		}
		select {
		case <-time.After(2 * nextAfter):
			return conn, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}, "93.184.216.34", "93.184.216.35")
	if got, err := g.DialContext(context.Background(), "tcp", "x.io:443"); err != nil || got != conn || len(d.dialed()) != 2 {
		t.Errorf("got %v after dialing %q: %v", got, d.dialed(), err)
	}
}

// A failure starts the next at once, and the first one's error is told.
func TestAFailedAddressLeavesTheNextItsTurnAtOnce(t *testing.T) {
	var d dials
	second := errors.New("refused too")
	g := d.dialer(0, func(_ context.Context, addr string) (net.Conn, error) {
		if addr == "93.184.216.34:443" {
			return nil, errDown
		}
		return nil, second
	}, "93.184.216.34", "93.184.216.35")
	start := time.Now()
	if _, err := g.DialContext(context.Background(), "tcp", "x.io:443"); !errors.Is(err, errDown) || len(d.dialed()) != 2 || time.Since(start) >= nextAfter {
		t.Errorf("dialed %q in %v: %v", d.dialed(), time.Since(start), err)
	}
}

// A time too short to wait nextAfter still has every address tried.
func TestADeadAddressLeavesTheNextItsTurn(t *testing.T) {
	var d dials
	g := d.dialer(200*time.Millisecond, func(ctx context.Context, addr string) (net.Conn, error) {
		if addr == "[2606:4700::1]:443" {
			return silent(ctx)
		}
		return nil, errDown
	}, "2606:4700::1", "93.184.216.34")
	start := time.Now()
	if _, err := g.DialContext(context.Background(), "tcp", "x.io:443"); !errors.Is(err, errDown) || len(d.dialed()) != 2 || time.Since(start) > 2*time.Second {
		t.Errorf("dialed %q in %v: %v", d.dialed(), time.Since(start), err)
	}
}

// A connection made after another has won is closed, and a dial that panics is
// one that failed.
func TestASpareConnectionIsClosedAndAPanicHeard(t *testing.T) {
	var d dials
	won, _ := net.Pipe()
	spare, peer := net.Pipe()
	release := make(chan struct{})
	g := d.dialer(10*time.Second, func(_ context.Context, addr string) (net.Conn, error) {
		if addr == "93.184.216.34:443" {
			<-release
			return spare, nil
		}
		return won, nil
	}, "93.184.216.34", "93.184.216.35")
	if got, err := g.DialContext(context.Background(), "tcp", "x.io:443"); err != nil || got != won {
		t.Fatalf("got %v: %v", got, err)
	}
	close(release)
	_ = peer.SetReadDeadline(time.Now().Add(2 * time.Second))
	if _, err := peer.Read(make([]byte, 1)); !errors.Is(err, io.EOF) {
		t.Errorf("the spare connection reads %v, want it closed", err)
	}

	g = d.dialer(10*time.Second, func(context.Context, string) (net.Conn, error) { panic("boom") }, "93.184.216.34")
	if _, err := g.DialContext(context.Background(), "tcp", "x.io:443"); !errors.Is(err, errNoAttempt) {
		t.Errorf("a dial that panics: %v", err)
	}
}

// On a network with no IPv4 of its own, NAT64 stands for the address it
// carries: a public one is reached.
func TestNAT64IsJudgedByTheAddressItCarries(t *testing.T) {
	d := &guardedDialer{
		lookup: lookupOf("64:ff9b::5db8:d822"), // 93.184.216.34
		dial:   func(context.Context, string, string) (net.Conn, error) { return nil, errDown },
		proxy:  func(*http.Request) (*url.URL, error) { return nil, nil },
		own:    noOwn,
	}
	if _, err := d.DialContext(context.Background(), "tcp", "x.io:443"); !errors.Is(err, errDown) {
		t.Errorf("a public address over NAT64: %v", err)
	}
}

// A server behind a proxy may have no DNS for outside names: a public name it
// cannot resolve goes to the proxy, for a client that says so, and nothing
// else does.
func TestAProxyResolvesWhatThisMachineCannot(t *testing.T) {
	noSuch := func(context.Context, string, string) ([]net.IP, error) { return nil, errDown }
	proxied := func(*http.Request) (*url.URL, error) { return url.Parse("http://proxy.example:3128") }
	direct := func(*http.Request) (*url.URL, error) { return nil, nil }
	for name, tc := range map[string]struct {
		host   string
		proxy  func(*http.Request) (*url.URL, error)
		lets   bool
		dialed string
	}{
		"a public name":                 {"push.example.com", proxied, true, "proxy.example:3128"},
		"no proxy":                      {"push.example.com", direct, true, ""},
		"a client that does not say so": {"push.example.com", proxied, false, ""},
		"a name with no dot":            {"intranet", proxied, true, ""},
		"under localhost":               {"api.localhost", proxied, true, ""},
		"a short form of an address":    {"127.1", proxied, true, ""},
		"one in hex":                    {"0xa.0x0.0x0.0x1", proxied, true, ""},
		"one ending in hex":             {"10.0.0.0x1", proxied, true, ""},
		"a network's own name":          {"wiki.corp.internal", proxied, true, ""},
		"one of a home":                 {"nas.home.arpa.", proxied, true, ""},
		"a name of digits and letters":  {"push.123.xn--p1ai", proxied, true, "proxy.example:3128"},
	} {
		dialed := ""
		d := &guardedDialer{
			lookup: noSuch, proxy: tc.proxy, own: noOwn, proxyResolves: tc.lets,
			dial: func(_ context.Context, _, addr string) (net.Conn, error) { dialed = addr; return nil, errDown },
		}
		_, err := d.DialContext(context.Background(), "tcp", tc.host+":443")
		if !errors.Is(err, errDown) || dialed != tc.dialed {
			t.Errorf("%s: dialed %q, %v", name, dialed, err)
		}
	}
}

func TestThePublicClientLeavesNamesToTheProxy(t *testing.T) {
	c := PublicClient(time.Second)
	if c.Timeout != time.Second {
		t.Errorf("timeout = %v", c.Timeout)
	}
}

// DNS that never answers for outside names leaves the proxy time to take one;
// with no proxy it has all of the time.
func TestASilentDNSLeavesTheProxyItsTime(t *testing.T) {
	const timeout = 400 * time.Millisecond
	for name, proxied := range map[string]bool{"a proxy": true, "none": false} {
		dialed, waited := "", time.Duration(0)
		d := &guardedDialer{
			own: noOwn, proxyResolves: true, timeout: timeout,
			lookup: func(ctx context.Context, _, _ string) ([]net.IP, error) {
				start := time.Now()
				<-ctx.Done()
				waited = time.Since(start)
				return nil, ctx.Err()
			},
			proxy: func(*http.Request) (*url.URL, error) {
				if proxied {
					return url.Parse("http://proxy.example.com:3128")
				}
				return nil, nil
			},
			dial: func(ctx context.Context, _, addr string) (net.Conn, error) {
				if ctx.Err() == nil {
					dialed = addr
				}
				return nil, errDown
			},
		}
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		_, err := d.DialContext(ctx, "tcp", "push.example.com:443")
		cancel()
		if proxied != (dialed == "proxy.example.com:3128") || proxied != errors.Is(err, errDown) || proxied != (waited < timeout*3/4) {
			t.Errorf("%s: dialed %q after %v, %v", name, dialed, waited, err)
		}
	}
}

// A proxy that accepts and never answers is let go of within the client's
// time, not only given up on: the connection and what waits on it are freed.
func TestASilentProxyIsLetGo(t *testing.T) {
	for name, lookup := range map[string]func(context.Context, string, string) ([]net.IP, error){
		"a name it resolves": lookupOf("93.184.216.34"),
		"one it cannot":      func(context.Context, string, string) ([]net.IP, error) { return nil, errDown },
	} {
		t.Run(name, func(t *testing.T) {
			l, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			defer l.Close()
			freed := make(chan struct{})
			go func() {
				conn, err := l.Accept()
				if err != nil {
					return
				}
				defer conn.Close()
				_, _ = io.Copy(io.Discard, conn) // until the other side closes
				close(freed)
			}()
			client := guardedClient(&guardedDialer{
				lookup: lookup, own: noOwn, proxyResolves: true, timeout: 200 * time.Millisecond,
				dial:  (&net.Dialer{}).DialContext,
				proxy: func(*http.Request) (*url.URL, error) { return &url.URL{Scheme: "http", Host: l.Addr().String()}, nil },
			}, 200*time.Millisecond)
			if _, err := client.Get("https://push.example.com/x"); err == nil {
				t.Fatal("a proxy that never answers answered")
			}
			select {
			case <-freed:
			case <-time.After(2 * time.Second):
				t.Error("the connection to the proxy is still held")
			}
		})
	}
}
