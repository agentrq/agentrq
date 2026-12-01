// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package egress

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

	"golang.org/x/net/proxy"
)

// DialFunc opens a TCP connection, net.Dialer's DialContext.
type DialFunc func(ctx context.Context, network, addr string) (net.Conn, error)

// Tunnel opens a connection to addr through the proxy p, for a client that
// dials for itself and so cannot hand net/http the target's name: CONNECT
// through an http or https proxy, or SOCKS5. TLS with the target, if any, is
// the caller's, inside the tunnel. proxyTLS is the base for an https proxy's
// own TLS; nil verifies it against the system roots.
//
// Errors name the proxy as Redact does, never its credentials.
func Tunnel(ctx context.Context, dial DialFunc, p *url.URL, proxyTLS *tls.Config, network, addr string) (net.Conn, error) {
	via := p.Scheme + "://" + address(p)
	if p.Scheme == "socks5" || p.Scheme == "socks5h" {
		var auth *proxy.Auth
		if p.User != nil {
			pass, _ := p.User.Password()
			auth = &proxy.Auth{User: p.User.Username(), Password: pass}
		}
		// SOCKS5 fails only on a network it does not know; addr's is tcp.
		d, _ := proxy.SOCKS5("tcp", address(p), auth, dialer(dial))
		conn, err := d.(proxy.ContextDialer).DialContext(ctx, network, addr)
		if err != nil {
			return nil, fmt.Errorf("through proxy %s to %s: %w", via, addr, err)
		}
		return conn, nil
	}

	conn, err := dial(ctx, network, address(p))
	if err != nil {
		return nil, fmt.Errorf("cannot reach proxy %s: %w", via, err)
	}
	// A proxy that accepts and never answers must not hold the dial open.
	// raw, never reassigned, so the callback reads nothing this goroutine writes.
	raw := conn
	stop := context.AfterFunc(ctx, func() { _ = raw.SetDeadline(time.Now()) })
	defer stop()
	if p.Scheme == "https" {
		cfg := &tls.Config{}
		if proxyTLS != nil {
			cfg = proxyTLS.Clone()
		}
		cfg.ServerName = p.Hostname()
		tc := tls.Client(conn, cfg)
		if err := tc.HandshakeContext(ctx); err != nil {
			_ = conn.Close()
			return nil, fmt.Errorf("cannot reach proxy %s: %w", via, err)
		}
		conn = tc
	}

	req := "CONNECT " + addr + " HTTP/1.1\r\nHost: " + addr + "\r\n"
	if p.User != nil {
		pass, _ := p.User.Password()
		cred := base64.StdEncoding.EncodeToString([]byte(p.User.Username() + ":" + pass))
		req += "Proxy-Authorization: Basic " + cred + "\r\n"
	}
	if _, err := conn.Write([]byte(req + "\r\n")); err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("cannot reach proxy %s: %w", via, err)
	}
	br := bufio.NewReader(conn)
	resp, err := http.ReadResponse(br, &http.Request{Method: http.MethodConnect})
	if err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("proxy %s sent no valid reply to CONNECT %s: %w", via, addr, err)
	}
	if resp.StatusCode/100 != 2 {
		_ = conn.Close()
		return nil, fmt.Errorf("proxy %s refused CONNECT %s: %s", via, addr, resp.Status)
	}
	if !stop() {
		// The context ended as the tunnel opened: its deadline is already set.
		_ = conn.Close()
		return nil, fmt.Errorf("through proxy %s to %s: %w", via, addr, context.Cause(ctx))
	}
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

// dialer is a DialFunc as the proxy package's forward dialer.
type dialer DialFunc

func (d dialer) Dial(network, addr string) (net.Conn, error) {
	return d(context.Background(), network, addr)
}

func (d dialer) DialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	return d(ctx, network, addr)
}
