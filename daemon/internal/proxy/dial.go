// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: Apache-2.0

package proxy

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/base64"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"time"
)

// Stage is the step of a connection that failed, so a log tells a proxy that
// cannot be reached from one that refused, and both from a bad certificate.
type Stage string

const (
	// StageDial is the TCP (and, for an https proxy, TLS) connection to the
	// proxy, or to the target when there is none.
	StageDial Stage = "dial"
	// StageConnect is a proxy that answered CONNECT with anything but 2xx.
	StageConnect Stage = "connect"
	// StageProxyReply is a proxy whose answer to CONNECT was not HTTP.
	StageProxyReply Stage = "proxy reply"
	// StageTLS is the TLS handshake with the target, inside the tunnel.
	StageTLS Stage = "tls"
)

// Error is a failed connection: where it failed and through which proxy.
// Proxy is Redact's form, never the credentials.
type Error struct {
	Stage  Stage
	Target string
	Proxy  string
	Status string
	Err    error
}

func (e *Error) Error() string {
	via := ""
	if e.Proxy != "" {
		via = " through proxy " + e.Proxy
	}
	switch e.Stage {
	case StageDial:
		if e.Proxy != "" {
			return fmt.Sprintf("cannot reach proxy %s: %v", e.Proxy, e.Err)
		}
		return fmt.Sprintf("cannot reach %s: %v", e.Target, e.Err)
	case StageConnect:
		return fmt.Sprintf("proxy %s refused CONNECT %s: %s", e.Proxy, e.Target, e.Status)
	case StageProxyReply:
		return fmt.Sprintf("proxy %s sent no valid reply to CONNECT %s: %v", e.Proxy, e.Target, e.Err)
	default:
		return fmt.Sprintf("tls with %s%s: %v", e.Target, via, e.Err)
	}
}

func (e *Error) Unwrap() error { return e.Err }

// Dialer opens connections to the backend, through the proxy Settings name
// for the target or directly. Its methods fit websocket.Dialer's
// NetDialContext and NetDialTLSContext.
type Dialer struct {
	Settings Settings
	// TLS is the base for the target's TLS; ServerName is always replaced
	// by the target's host. Nil verifies against the system roots.
	TLS *tls.Config
	// ProxyTLS is the same for an https proxy, with the proxy's host.
	ProxyTLS *tls.Config

	// dial opens TCP connections; nil is net.Dialer's. A test's seam.
	dial func(ctx context.Context, network, addr string) (net.Conn, error)
}

// DialContext opens a plain connection to addr: a ws target.
func (d *Dialer) DialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	conn, _, err := d.open(ctx, "http", network, addr)
	return conn, err
}

// DialTLSContext opens a TLS connection to addr, a wss target. Through a
// proxy, TLS starts inside the tunnel and is checked against the target's
// name, never the proxy's.
func (d *Dialer) DialTLSContext(ctx context.Context, network, addr string) (net.Conn, error) {
	conn, via, err := d.open(ctx, "https", network, addr)
	if err != nil {
		return nil, err
	}
	host, _, _ := net.SplitHostPort(addr) // open has dialled it: it has a port
	tc := tls.Client(conn, withServerName(d.TLS, host))
	if err := tc.HandshakeContext(ctx); err != nil {
		_ = conn.Close()
		return nil, &Error{Stage: StageTLS, Target: addr, Proxy: via, Err: err}
	}
	return tc, nil
}

// open is a connection to addr, the tunnel's far end when a proxy applies,
// and the proxy's redacted name, or "" for a direct connection.
func (d *Dialer) open(ctx context.Context, scheme, network, addr string) (net.Conn, string, error) {
	p, err := d.Settings.For(scheme, addr)
	if err != nil {
		return nil, "", err
	}
	dial := d.dial
	if dial == nil {
		dial = (&net.Dialer{}).DialContext
	}
	if p == nil {
		conn, err := dial(ctx, network, addr)
		if err != nil {
			return nil, "", &Error{Stage: StageDial, Target: addr, Err: err}
		}
		return conn, "", nil
	}
	via := Redact(p)
	conn, err := dial(ctx, network, address(p))
	if err != nil {
		return nil, via, &Error{Stage: StageDial, Target: addr, Proxy: via, Err: err}
	}
	if p.Scheme == "https" {
		tc := tls.Client(conn, withServerName(d.ProxyTLS, p.Hostname()))
		if err := tc.HandshakeContext(ctx); err != nil {
			_ = conn.Close()
			return nil, via, &Error{Stage: StageDial, Target: addr, Proxy: via, Err: err}
		}
		conn = tc
	}
	tunnel, cerr := connect(ctx, conn, p, addr)
	if cerr != nil {
		_ = conn.Close()
		cerr.Proxy = via
		return nil, via, cerr
	}
	return tunnel, via, nil
}

// connect asks the proxy for a tunnel to addr and waits for its 2xx.
func connect(ctx context.Context, conn net.Conn, p *url.URL, addr string) (net.Conn, *Error) {
	// A proxy that accepts and never answers must not hold the dial open.
	if dl, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(dl)
	}

	req := "CONNECT " + addr + " HTTP/1.1\r\nHost: " + addr + "\r\n"
	if p.User != nil {
		pass, _ := p.User.Password()
		cred := base64.StdEncoding.EncodeToString([]byte(p.User.Username() + ":" + pass))
		req += "Proxy-Authorization: Basic " + cred + "\r\n"
	}
	if _, err := conn.Write([]byte(req + "\r\n")); err != nil {
		return nil, &Error{Stage: StageDial, Target: addr, Err: err}
	}

	br := bufio.NewReader(conn)
	resp, err := http.ReadResponse(br, &http.Request{Method: http.MethodConnect})
	if err != nil {
		return nil, &Error{Stage: StageProxyReply, Target: addr, Err: err}
	}
	if resp.StatusCode/100 != 2 {
		return nil, &Error{Stage: StageConnect, Target: addr, Status: resp.Status}
	}
	_ = conn.SetDeadline(time.Time{})
	if br.Buffered() > 0 {
		// Whatever the proxy sent past its reply belongs to the target.
		return &buffered{Conn: conn, r: br}, nil
	}
	return conn, nil
}

// buffered reads what the CONNECT reader already holds before the socket.
type buffered struct {
	net.Conn
	r *bufio.Reader
}

func (b *buffered) Read(p []byte) (int, error) { return b.r.Read(p) }

func withServerName(base *tls.Config, host string) *tls.Config {
	cfg := &tls.Config{}
	if base != nil {
		cfg = base.Clone()
	}
	cfg.ServerName = host
	return cfg
}
