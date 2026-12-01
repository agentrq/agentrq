// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package egress

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// connectProxy is a fake CONNECT proxy: it records each request, answers
// with reply, and on a 2xx pipes the tunnel to upstream, whatever the target.
type connectProxy struct {
	ln       net.Listener
	reply    string
	upstream string

	mu       sync.Mutex
	targets  []string
	authHdrs []string
}

func newConnectProxy(t *testing.T, ln net.Listener, reply, upstream string) *connectProxy {
	t.Helper()
	if ln == nil {
		var err error
		if ln, err = net.Listen("tcp", "127.0.0.1:0"); err != nil {
			t.Fatal(err)
		}
	}
	p := &connectProxy{ln: ln, reply: reply, upstream: upstream}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go p.serve(c)
		}
	}()
	return p
}

func (p *connectProxy) serve(c net.Conn) {
	defer c.Close()
	br := bufio.NewReader(c)
	req, err := http.ReadRequest(br)
	if err != nil {
		return
	}
	p.mu.Lock()
	p.targets = append(p.targets, req.Method+" "+req.Host)
	p.authHdrs = append(p.authHdrs, req.Header.Get("Proxy-Authorization"))
	p.mu.Unlock()
	if _, err := io.WriteString(c, p.reply); err != nil || !strings.HasPrefix(p.reply, "HTTP/1.1 2") {
		return
	}
	up, err := net.Dial("tcp", p.upstream)
	if err != nil {
		return
	}
	defer up.Close()
	go func() { _, _ = io.Copy(up, br) }()
	_, _ = io.Copy(c, up)
}

func (p *connectProxy) seen() ([]string, []string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]string(nil), p.targets...), append([]string(nil), p.authHdrs...)
}

// echo is a TCP server that writes back each line it reads.
func echo(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() { defer c.Close(); _, _ = io.Copy(c, c) }()
		}
	}()
	return ln.Addr().String()
}

func roundTrip(t *testing.T, c net.Conn) {
	t.Helper()
	defer c.Close()
	if _, err := io.WriteString(c, "ping\n"); err != nil {
		t.Fatal(err)
	}
	line, err := bufio.NewReader(c).ReadString('\n')
	if err != nil || line != "ping\n" {
		t.Fatalf("read %q, %v through the tunnel", line, err)
	}
}

var netDial = (&net.Dialer{Timeout: 5 * time.Second}).DialContext

func mustURL(t *testing.T, raw string) *url.URL {
	t.Helper()
	u, err := Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	return u
}

const ok200 = "HTTP/1.1 200 Connection established\r\n\r\n"

func TestTunnelConnectsThroughAnHTTPProxy(t *testing.T) {
	p := newConnectProxy(t, nil, ok200, echo(t))
	for _, tc := range []struct{ raw, auth string }{
		{"http://" + p.ln.Addr().String(), ""},
		{"http://u:secret@" + p.ln.Addr().String(), "Basic dTpzZWNyZXQ="},
	} {
		c, err := Tunnel(context.Background(), netDial, mustURL(t, tc.raw), nil, "tcp", "203.0.113.7:443")
		if err != nil {
			t.Fatal(err)
		}
		roundTrip(t, c)
		targets, auths := p.seen()
		if last := targets[len(targets)-1]; last != "CONNECT 203.0.113.7:443" {
			t.Fatalf("proxy saw %q", last)
		}
		if last := auths[len(auths)-1]; last != tc.auth {
			t.Fatalf("Proxy-Authorization = %q, want %q", last, tc.auth)
		}
	}
}

func TestTunnelConnectsThroughAnHTTPSProxy(t *testing.T) {
	ts := httptest.NewTLSServer(http.NotFoundHandler())
	defer ts.Close()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	tlsLn := tls.NewListener(ln, &tls.Config{Certificates: ts.TLS.Certificates})
	p := newConnectProxy(t, tlsLn, ok200, echo(t))
	u := mustURL(t, "https://"+ln.Addr().String())

	roots := ts.Client().Transport.(*http.Transport).TLSClientConfig
	c, err := Tunnel(context.Background(), netDial, u, roots, "tcp", "203.0.113.7:443")
	if err != nil {
		t.Fatal(err)
	}
	roundTrip(t, c)

	// The system roots do not know the test proxy's certificate.
	_, err = Tunnel(context.Background(), netDial, u, nil, "tcp", "203.0.113.7:443")
	if err == nil || !strings.HasPrefix(err.Error(), "cannot reach proxy https://"+ln.Addr().String()+": ") {
		t.Fatalf("err = %v", err)
	}
	if targets, _ := p.seen(); len(targets) != 1 {
		t.Fatalf("proxy saw %v, want only the trusted CONNECT", targets)
	}
}

func TestTunnelKeepsWhatTheProxySentPastItsReply(t *testing.T) {
	p := newConnectProxy(t, nil, ok200+"early\n", echo(t))
	c, err := Tunnel(context.Background(), netDial, mustURL(t, "http://"+p.ln.Addr().String()), nil, "tcp", "203.0.113.7:443")
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	line, err := bufio.NewReader(c).ReadString('\n')
	if err != nil || line != "early\n" {
		t.Fatalf("read %q, %v; want the bytes sent with the reply", line, err)
	}
}

func TestTunnelErrorsAreClearAndCarryNoPassword(t *testing.T) {
	refusing := newConnectProxy(t, nil, "HTTP/1.1 407 Proxy Authentication Required\r\n\r\n", "")
	garbled := newConnectProxy(t, nil, "SSH-2.0-not-a-proxy\r\n", "")
	closed, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	gone := closed.Addr().String()
	_ = closed.Close()

	for _, tc := range []struct {
		name, proxy, want string
	}{
		{"refused", refusing.ln.Addr().String(), "proxy http://" + refusing.ln.Addr().String() + " refused CONNECT 203.0.113.7:443: 407 Proxy Authentication Required"},
		{"not a proxy", garbled.ln.Addr().String(), "proxy http://" + garbled.ln.Addr().String() + " sent no valid reply to CONNECT 203.0.113.7:443: "},
		{"unreachable", gone, "cannot reach proxy http://" + gone + ": "},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Tunnel(context.Background(), netDial, mustURL(t, "http://u:secret@"+tc.proxy), nil, "tcp", "203.0.113.7:443")
			if err == nil || !strings.HasPrefix(err.Error(), tc.want) {
				t.Fatalf("err = %v, want %q", err, tc.want)
			}
			if strings.Contains(err.Error(), "secret") {
				t.Fatalf("error repeats the password: %v", err)
			}
		})
	}
}

func TestTunnelReportsAProxyItCannotWriteTo(t *testing.T) {
	client, server := net.Pipe()
	_ = server.Close()
	dial := func(context.Context, string, string) (net.Conn, error) { return client, nil }
	_, err := Tunnel(context.Background(), dial, mustURL(t, "http://egress:3128"), nil, "tcp", "203.0.113.7:443")
	if err == nil || !strings.HasPrefix(err.Error(), "cannot reach proxy http://egress:3128: ") {
		t.Fatalf("err = %v", err)
	}
}

func TestTunnelGivesUpOnASilentProxyWhenTheContextEnds(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		c, err := ln.Accept()
		if err == nil {
			defer c.Close()
			_, _ = io.Copy(io.Discard, c) // reads CONNECT, never answers
		}
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err = Tunnel(ctx, netDial, mustURL(t, "http://"+ln.Addr().String()), nil, "tcp", "203.0.113.7:443")
	if err == nil || !strings.Contains(err.Error(), "sent no valid reply") {
		t.Fatalf("err = %v", err)
	}
	if time.Since(start) > 5*time.Second {
		t.Fatal("the dial outlived its context")
	}
}

// cancelOnRead ends a context once the proxy's reply has been read.
type cancelOnRead struct {
	net.Conn
	cancel context.CancelFunc
}

func (c cancelOnRead) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	c.cancel()
	return n, err
}

func TestTunnelGivesNoTunnelWhenTheContextEndsAsItOpens(t *testing.T) {
	p := newConnectProxy(t, nil, ok200, echo(t))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	dial := func(ctx context.Context, network, addr string) (net.Conn, error) {
		c, err := netDial(ctx, network, addr)
		return cancelOnRead{Conn: c, cancel: cancel}, err
	}
	c, err := Tunnel(ctx, dial, mustURL(t, "http://"+p.ln.Addr().String()), nil, "tcp", "203.0.113.7:443")
	if c != nil || !errors.Is(err, context.Canceled) {
		t.Fatalf("Tunnel = %v, %v; want no connection and the context's error", c, err)
	}
}

// socksProxy is a minimal SOCKS5 server for CONNECT with an IPv4 target:
// no auth, or the username and password it is given. It records the target.
func socksProxy(t *testing.T, user, pass, upstream string) (string, chan string) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	targets := make(chan string, 4)
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				hdr := make([]byte, 2)
				_, _ = io.ReadFull(c, hdr)
				_, _ = io.ReadFull(c, make([]byte, hdr[1]))
				if user == "" {
					_, _ = c.Write([]byte{5, 0})
				} else {
					_, _ = c.Write([]byte{5, 2})
					b := make([]byte, 2)
					_, _ = io.ReadFull(c, b)
					u := make([]byte, b[1])
					_, _ = io.ReadFull(c, u)
					_, _ = io.ReadFull(c, b[:1])
					pw := make([]byte, b[0])
					_, _ = io.ReadFull(c, pw)
					if string(u) != user || string(pw) != pass {
						_, _ = c.Write([]byte{1, 1})
						return
					}
					_, _ = c.Write([]byte{1, 0})
				}
				req := make([]byte, 10) // ver cmd rsv atyp=1 ip4 port
				_, _ = io.ReadFull(c, req)
				targets <- net.JoinHostPort(net.IP(req[4:8]).String(), strconv.Itoa(int(binary.BigEndian.Uint16(req[8:]))))
				_, _ = c.Write([]byte{5, 0, 0, 1, 0, 0, 0, 0, 0, 0})
				up, err := net.Dial("tcp", upstream)
				if err != nil {
					return
				}
				defer up.Close()
				go func() { _, _ = io.Copy(up, c) }()
				_, _ = io.Copy(c, up)
			}()
		}
	}()
	return ln.Addr().String(), targets
}

func TestTunnelConnectsThroughASOCKS5Proxy(t *testing.T) {
	up := echo(t)
	for _, tc := range []struct{ user, pass, prefix string }{
		{"", "", "socks5://"},
		{"u", "secret", "socks5h://u:secret@"},
	} {
		addr, targets := socksProxy(t, tc.user, tc.pass, up)
		c, err := Tunnel(context.Background(), netDial, mustURL(t, tc.prefix+addr), nil, "tcp", "203.0.113.7:443")
		if err != nil {
			t.Fatal(err)
		}
		roundTrip(t, c)
		if got := <-targets; got != "203.0.113.7:443" {
			t.Fatalf("socks proxy saw %q", got)
		}
	}
}

func TestTunnelNamesAnUnreachableSOCKS5Proxy(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	gone := ln.Addr().String()
	_ = ln.Close()
	_, err = Tunnel(context.Background(), netDial, mustURL(t, "socks5://u:secret@"+gone), nil, "tcp", "203.0.113.7:443")
	if err == nil || !strings.HasPrefix(err.Error(), "through proxy socks5://"+gone+" to 203.0.113.7:443: ") || strings.Contains(err.Error(), "secret") {
		t.Fatalf("err = %v", err)
	}
}

func TestDialerServesTheForwardDial(t *testing.T) {
	up := echo(t)
	c, err := dialer(netDial).Dial("tcp", up)
	if err != nil {
		t.Fatal(err)
	}
	roundTrip(t, c)
}

// The default transport, which every client here and the SDKs share, sends
// https requests through ALL_PROXY once Start has run, with the proxy's
// credentials, and NO_PROXY's hosts directly. net/http reads the environment
// once per process, so this runs in a child process of its own.
func TestStartTakesTheDefaultTransportThroughTheProxy(t *testing.T) {
	if os.Getenv("EGRESS_E2E_CHILD") == "1" {
		e2eChild(t)
		return
	}
	backend := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "via "+r.Host)
	}))
	defer backend.Close()
	p := newConnectProxy(t, nil, ok200, backend.Listener.Addr().String())

	cmd := exec.Command(os.Args[0], "-test.run=^TestStartTakesTheDefaultTransportThroughTheProxy$", "-test.v")
	cmd.Env = append(os.Environ(),
		"EGRESS_E2E_CHILD=1",
		"HTTPS_PROXY=", "https_proxy=", "HTTP_PROXY=", "http_proxy=", "no_proxy=",
		"ALL_PROXY=http://u:secret@"+p.ln.Addr().String(),
		"NO_PROXY=direct.test",
		"EGRESS_E2E_BACKEND="+backend.Listener.Addr().String(),
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("child: %v\n%s", err, out)
	}
	targets, auths := p.seen()
	if len(targets) != 1 || targets[0] != "CONNECT proxied.test:443" || auths[0] != "Basic dTpzZWNyZXQ=" {
		t.Fatalf("proxy saw %v %v, want only proxied.test with credentials", targets, auths)
	}
}

func e2eChild(t *testing.T) {
	if _, err := Start(); err != nil {
		t.Fatal(err)
	}
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.TLSClientConfig = &tls.Config{InsecureSkipVerify: true} // the test backend's certificate
	backend := os.Getenv("EGRESS_E2E_BACKEND")
	tr.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		switch {
		case strings.HasPrefix(addr, "127.0.0.1:"): // the proxy
			return netDial(ctx, network, addr)
		case addr != "direct.test:443":
			t.Errorf("dialled %s directly", addr)
		}
		return netDial(ctx, network, backend)
	}
	client := &http.Client{Transport: tr}
	for _, host := range []string{"proxied.test", "direct.test"} {
		res, err := client.Get("https://" + host + "/")
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(res.Body)
		_ = res.Body.Close()
		if string(body) != "via "+host {
			t.Fatalf("%s answered %q", host, body)
		}
	}
}
