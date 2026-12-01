// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: Apache-2.0

package proxy

import (
	"bufio"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeProxy answers CONNECT by tunnelling to upstream, whatever the target,
// or with reply, written raw, when that is set.
type fakeProxy struct {
	upstream string
	reply    string

	mu     sync.Mutex
	target string
	auth   string
}

func (f *fakeProxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodConnect {
		http.Error(w, "CONNECT only", http.StatusMethodNotAllowed)
		return
	}
	f.mu.Lock()
	f.target, f.auth = r.Host, r.Header.Get("Proxy-Authorization")
	f.mu.Unlock()
	c, _, err := w.(http.Hijacker).Hijack()
	if err != nil {
		return
	}
	defer c.Close()
	if f.reply != "" {
		_, _ = c.Write([]byte(f.reply))
		return
	}
	up, err := net.Dial("tcp", f.upstream)
	if err != nil {
		_, _ = c.Write([]byte("HTTP/1.1 502 Bad Gateway\r\n\r\n"))
		return
	}
	defer up.Close()
	_, _ = c.Write([]byte("HTTP/1.1 200 Connection established\r\n\r\n"))
	go func() { _, _ = io.Copy(up, c) }()
	_, _ = io.Copy(c, up)
}

func (f *fakeProxy) seen() (string, string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.target, f.auth
}

// backend is a TLS server whose certificate names example.com, and the
// roots that trust it.
func backend(t *testing.T) (*httptest.Server, *tls.Config) {
	t.Helper()
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "hello from "+r.Host)
	}))
	t.Cleanup(srv.Close)
	pool := x509.NewCertPool()
	pool.AddCert(srv.Certificate())
	return srv, &tls.Config{RootCAs: pool}
}

func startProxy(t *testing.T, f *fakeProxy) string {
	t.Helper()
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	return srv.Listener.Addr().String()
}

func ctx(t *testing.T) context.Context {
	c, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	t.Cleanup(cancel)
	return c
}

// get speaks HTTP over conn and returns the body.
func get(t *testing.T, conn net.Conn, host string) string {
	t.Helper()
	defer conn.Close()
	if _, err := io.WriteString(conn, "GET / HTTP/1.1\r\nHost: "+host+"\r\nConnection: close\r\n\r\n"); err != nil {
		t.Fatal(err)
	}
	resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(resp.Body)
	return string(b)
}

// deadAddr is an address nothing listens on.
func deadAddr(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	_ = l.Close()
	return addr
}

func stageOf(t *testing.T, err error) *Error {
	t.Helper()
	var e *Error
	if !errors.As(err, &e) {
		t.Fatalf("got %v, want a *proxy.Error", err)
	}
	return e
}

func TestConnectThenTLSToTheTargetsOwnName(t *testing.T) {
	srv, roots := backend(t)
	f := &fakeProxy{upstream: srv.Listener.Addr().String()}
	addr := startProxy(t, f)

	d := &Dialer{Settings: Settings{HTTPSProxy: "http://user:p%40ss@" + addr}, TLS: roots}
	conn, err := d.DialTLSContext(ctx(t), "tcp", "example.com:443")
	if err != nil {
		t.Fatal(err)
	}
	if sn := conn.(*tls.Conn).ConnectionState().ServerName; sn != "example.com" {
		t.Fatalf("SNI %q, want the backend's name, not the proxy's", sn)
	}
	if body := get(t, conn, "example.com"); body != "hello from example.com" {
		t.Fatalf("body %q", body)
	}
	target, auth := f.seen()
	if target != "example.com:443" {
		t.Fatalf("CONNECT %q", target)
	}
	if want := "Basic " + base64.StdEncoding.EncodeToString([]byte("user:p@ss")); auth != want {
		t.Fatalf("Proxy-Authorization %q, want %q", auth, want)
	}
}

func TestNoCredentialsNoProxyAuthorization(t *testing.T) {
	srv, roots := backend(t)
	f := &fakeProxy{upstream: srv.Listener.Addr().String()}
	d := &Dialer{Settings: Settings{HTTPSProxy: startProxy(t, f)}, TLS: roots}
	conn, err := d.DialTLSContext(ctx(t), "tcp", "example.com:443")
	if err != nil {
		t.Fatal(err)
	}
	_ = conn.Close()
	if _, auth := f.seen(); auth != "" {
		t.Fatalf("sent %q with no credentials", auth)
	}
}

func TestTLSIsCheckedAgainstTheTarget(t *testing.T) {
	srv, roots := backend(t)
	addr := startProxy(t, &fakeProxy{upstream: srv.Listener.Addr().String()})
	d := &Dialer{Settings: Settings{HTTPSProxy: "http://" + addr}, TLS: roots}
	_, err := d.DialTLSContext(ctx(t), "tcp", "not-the-backend.test:443")
	e := stageOf(t, err)
	if e.Stage != StageTLS || !strings.Contains(err.Error(), "tls with not-the-backend.test:443 through proxy http://"+addr) {
		t.Fatalf("got %v", err)
	}
	var cert *tls.CertificateVerificationError
	if !errors.As(err, &cert) {
		t.Fatalf("want the certificate error underneath, got %v", err)
	}
}

func TestConnectRefused(t *testing.T) {
	addr := startProxy(t, &fakeProxy{reply: "HTTP/1.1 407 Proxy Authentication Required\r\nContent-Length: 0\r\n\r\n"})
	d := &Dialer{Settings: Settings{HTTPSProxy: "http://user:hunter2@" + addr}}
	_, err := d.DialTLSContext(ctx(t), "tcp", "example.com:443")
	e := stageOf(t, err)
	if e.Stage != StageConnect || e.Status != "407 Proxy Authentication Required" {
		t.Fatalf("got %+v", e)
	}
	want := "proxy http://" + addr + " refused CONNECT example.com:443: 407 Proxy Authentication Required"
	if err.Error() != want {
		t.Fatalf("got %q, want %q", err, want)
	}
	if strings.Contains(err.Error(), "hunter2") || strings.Contains(err.Error(), "user") {
		t.Fatalf("the error names the credentials: %v", err)
	}
}

func TestProxyUnreachable(t *testing.T) {
	addr := deadAddr(t)
	d := &Dialer{Settings: Settings{HTTPSProxy: "http://user:hunter2@" + addr}}
	_, err := d.DialTLSContext(ctx(t), "tcp", "example.com:443")
	e := stageOf(t, err)
	if e.Stage != StageDial || !strings.HasPrefix(err.Error(), "cannot reach proxy http://"+addr+": ") {
		t.Fatalf("got %v", err)
	}
	if strings.Contains(err.Error(), "hunter2") {
		t.Fatalf("the error names the password: %v", err)
	}
}

func TestMalformedProxyReply(t *testing.T) {
	addr := startProxy(t, &fakeProxy{reply: "SSH-2.0-OpenSSH_9.6\r\n\r\n"})
	d := &Dialer{Settings: Settings{HTTPSProxy: addr}}
	_, err := d.DialTLSContext(ctx(t), "tcp", "example.com:443")
	e := stageOf(t, err)
	if e.Stage != StageProxyReply || !strings.HasPrefix(err.Error(), "proxy http://"+addr+" sent no valid reply to CONNECT example.com:443: ") {
		t.Fatalf("got %v", err)
	}
}

func TestCONNECTWriteFails(t *testing.T) {
	d := &Dialer{
		Settings: Settings{HTTPSProxy: "http://proxy.internal:3128"},
		dial: func(context.Context, string, string) (net.Conn, error) {
			a, b := net.Pipe()
			_ = b.Close()
			return a, nil
		},
	}
	_, err := d.DialTLSContext(ctx(t), "tcp", "example.com:443")
	e := stageOf(t, err)
	if e.Stage != StageDial || e.Proxy != "http://proxy.internal:3128" {
		t.Fatalf("got %+v", e)
	}
}

func TestNoProxyBypassDialsTheTargetDirectly(t *testing.T) {
	srv, roots := backend(t)
	var dialled []string
	d := &Dialer{
		Settings: Settings{HTTPSProxy: "http://" + deadAddr(t), NoProxy: "example.com"},
		TLS:      roots,
		dial: func(ctx context.Context, network, addr string) (net.Conn, error) {
			dialled = append(dialled, addr)
			var nd net.Dialer
			return nd.DialContext(ctx, network, srv.Listener.Addr().String())
		},
	}
	conn, err := d.DialTLSContext(ctx(t), "tcp", "api.example.com:443")
	if err != nil {
		t.Fatal(err)
	}
	if body := get(t, conn, "example.com"); body != "hello from example.com" {
		t.Fatalf("body %q", body)
	}
	if len(dialled) != 1 || dialled[0] != "api.example.com:443" {
		t.Fatalf("dialled %v, want the target alone", dialled)
	}
}

func TestDirectWhenNoProxyIsSet(t *testing.T) {
	srv, roots := backend(t)
	d := &Dialer{TLS: roots}
	conn, err := d.DialTLSContext(ctx(t), "tcp", srv.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	if body := get(t, conn, "example.com"); body != "hello from example.com" {
		t.Fatalf("body %q", body)
	}
}

func TestDirectFailures(t *testing.T) {
	dead := deadAddr(t)
	_, err := (&Dialer{}).DialTLSContext(ctx(t), "tcp", dead)
	if e := stageOf(t, err); e.Stage != StageDial || !strings.HasPrefix(err.Error(), "cannot reach "+dead+": ") {
		t.Fatalf("got %v", err)
	}

	// Something that is not TLS.
	plain := httptest.NewServer(http.NotFoundHandler())
	defer plain.Close()
	addr := plain.Listener.Addr().String()
	_, err = (&Dialer{}).DialTLSContext(ctx(t), "tcp", addr)
	if e := stageOf(t, err); e.Stage != StageTLS || !strings.HasPrefix(err.Error(), "tls with "+addr+": ") {
		t.Fatalf("got %v", err)
	}
}

func TestBadProxySetting(t *testing.T) {
	d := &Dialer{Settings: Settings{HTTPSProxy: "socks5://user:hunter2@p:1080"}}
	_, err := d.DialTLSContext(ctx(t), "tcp", "example.com:443")
	if !errors.Is(err, ErrBadProxy) || strings.Contains(err.Error(), "hunter2") {
		t.Fatalf("got %v", err)
	}
}

func TestHTTPSProxy(t *testing.T) {
	srv, roots := backend(t)
	f := &fakeProxy{upstream: srv.Listener.Addr().String()}
	psrv := httptest.NewTLSServer(f)
	defer psrv.Close()
	proxyRoots := x509.NewCertPool()
	proxyRoots.AddCert(psrv.Certificate())

	d := &Dialer{
		Settings: Settings{HTTPSProxy: psrv.URL},
		TLS:      roots,
		ProxyTLS: &tls.Config{RootCAs: proxyRoots},
	}
	conn, err := d.DialTLSContext(ctx(t), "tcp", "example.com:443")
	if err != nil {
		t.Fatal(err)
	}
	if body := get(t, conn, "example.com"); body != "hello from example.com" {
		t.Fatalf("body %q", body)
	}

	// A proxy whose own certificate is not trusted is a proxy not reached.
	d.ProxyTLS = nil
	_, err = d.DialTLSContext(ctx(t), "tcp", "example.com:443")
	if e := stageOf(t, err); e.Stage != StageDial || !strings.HasPrefix(err.Error(), "cannot reach proxy "+psrv.URL) {
		t.Fatalf("got %v", err)
	}
}

func TestPlainTunnelKeepsBytesReadPastTheReply(t *testing.T) {
	addr := startProxy(t, &fakeProxy{reply: "HTTP/1.1 200 OK\r\n\r\nearly bytes"})
	d := &Dialer{Settings: Settings{HTTPProxy: addr}}
	conn, err := d.DialContext(ctx(t), "tcp", "example.com:80")
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	b, _ := io.ReadAll(conn)
	if string(b) != "early bytes" {
		t.Fatalf("read %q", b)
	}
}

func TestPlainTunnel(t *testing.T) {
	plain := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "plain "+r.Host)
	}))
	defer plain.Close()
	f := &fakeProxy{upstream: plain.Listener.Addr().String()}
	d := &Dialer{Settings: Settings{HTTPProxy: startProxy(t, f)}}
	conn, err := d.DialContext(ctx(t), "tcp", "example.com:80")
	if err != nil {
		t.Fatal(err)
	}
	if body := get(t, conn, "example.com"); body != "plain example.com" {
		t.Fatalf("body %q", body)
	}
	if target, _ := f.seen(); target != "example.com:80" {
		t.Fatalf("CONNECT %q", target)
	}
}
