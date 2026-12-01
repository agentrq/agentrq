// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/agentrq/agentrq/daemon/internal/config"
	"github.com/agentrq/agentrq/daemon/internal/proxy"
)

// clearProxyEnv leaves the test's environment with no proxy in it.
func clearProxyEnv(t *testing.T) {
	t.Helper()
	for _, k := range []string{"HTTPS_PROXY", "https_proxy", "HTTP_PROXY", "http_proxy", "ALL_PROXY", "all_proxy", "NO_PROXY", "no_proxy"} {
		t.Setenv(k, "")
	}
}

func TestProxyFlags(t *testing.T) {
	cases := []struct {
		name string
		env  map[string]string
		args []string
		want proxy.Settings
	}{
		{"nothing", nil, nil, proxy.Settings{}},
		{"from the environment", map[string]string{"HTTPS_PROXY": "http://p:3128", "NO_PROXY": "a.com"}, nil,
			proxy.Settings{HTTPSProxy: "http://p:3128", NoProxy: "a.com"}},
		{"a flag wins", map[string]string{"HTTPS_PROXY": "http://env:1", "NO_PROXY": "env.com"},
			[]string{"--proxy", "http://flag:2", "--no-proxy", "flag.com"},
			proxy.Settings{HTTPSProxy: "http://flag:2", HTTPProxy: "http://flag:2", NoProxy: "flag.com"}},
		{"an empty flag turns it off", map[string]string{"HTTPS_PROXY": "http://env:1", "HTTP_PROXY": "http://env:1"},
			[]string{"--proxy="}, proxy.Settings{}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			clearProxyEnv(t)
			for k, v := range c.env {
				t.Setenv(k, v)
			}
			fs := newFlags("test")
			settings := proxyFlags(fs)
			if err := fs.Parse(c.args); err != nil {
				t.Fatal(err)
			}
			got, err := settings()
			if err != nil {
				t.Fatal(err)
			}
			if got != c.want {
				t.Fatalf("got %+v, want %+v", got, c.want)
			}
		})
	}
}

// A proxy that could never work stops each command before it does anything.
func TestCommandsRefuseAnUnusableProxy(t *testing.T) {
	clearProxyEnv(t)
	args := []string{"--proxy", "socks5://user:hunter2@p:1080"}
	for name, cmd := range map[string]func(context.Context, []string) error{
		"enroll": func(ctx context.Context, a []string) error {
			return cmdEnrol(ctx, append([]string{"--server", "https://example.com", "--code", "C"}, a...))
		},
		"serve":  cmdServe,
		"update": cmdUpdate,
	} {
		err := cmd(context.Background(), args)
		if !errors.Is(err, proxy.ErrBadProxy) || strings.Contains(err.Error(), "hunter2") {
			t.Errorf("%s: got %v", name, err)
		}
	}
}

// The serve an enrolment starts keeps the proxy it was given, in its
// environment and never on its command line.
func TestEnrolPassesItsProxyToServeThroughTheEnvironment(t *testing.T) {
	clearProxyEnv(t)
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv("HOME", dir)
	t.Setenv("APPDATA", dir)
	var args []string
	var env proxy.Settings
	previous := serveEnrolled
	t.Cleanup(func() { serveEnrolled = previous })
	serveEnrolled = func(_ context.Context, a []string) error {
		args, env = a, proxy.FromEnv(os.Getenv)
		return nil
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"machineId":"m1","userId":"u1","machineToken":"t1"}`))
	}))
	defer srv.Close()

	// The server is on this machine, which no proxy carries.
	if err := cmdEnrol(context.Background(), []string{"--server", srv.URL, "--code", "ABCD",
		"--proxy", "http://user:hunter2@p:3128", "--no-proxy", "a.com"}); err != nil {
		t.Fatal(err)
	}
	if len(args) != 0 {
		t.Fatalf("serve args %q: the password would be in ps", args)
	}
	want := proxy.Settings{HTTPSProxy: "http://user:hunter2@p:3128", HTTPProxy: "http://user:hunter2@p:3128", NoProxy: "a.com"}
	if env != want {
		t.Fatalf("serve's environment %+v, want %+v", env, want)
	}
}

// An empty --proxy on enroll keeps the serve it starts direct too.
func TestProxyEnvTurnsTheEnvironmentsProxyOff(t *testing.T) {
	clearProxyEnv(t)
	t.Setenv("HTTPS_PROXY", "http://env:1")
	t.Setenv("all_proxy", "http://env:2")
	fs := newFlags("test")
	_ = proxyFlags(fs)
	if err := fs.Parse([]string{"--proxy="}); err != nil {
		t.Fatal(err)
	}
	proxyEnv(fs)
	if got := proxy.FromEnv(os.Getenv); got != (proxy.Settings{}) {
		t.Fatalf("got %+v", got)
	}
}

// A proxy in the environment that cannot tunnel is skipped, not fatal.
func TestAnUnusableEnvironmentProxyIsSkipped(t *testing.T) {
	clearProxyEnv(t)
	t.Setenv("ALL_PROXY", "socks5://127.0.0.1:7890")
	t.Setenv("HTTPS_PROXY", "http://p:3128")
	fs := newFlags("test")
	settings := proxyFlags(fs)
	if err := fs.Parse(nil); err != nil {
		t.Fatal(err)
	}
	got, err := settings()
	if err != nil {
		t.Fatal(err)
	}
	if want := (proxy.Settings{HTTPSProxy: "http://p:3128"}); got != want {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}

func TestProxiedTransport(t *testing.T) {
	tr := proxied(proxy.Settings{HTTPSProxy: "http://p:3128", NoProxy: "direct.com"}).(*http.Transport)
	for target, want := range map[string]string{
		"https://github.com/x":   "http://p:3128",
		"https://direct.com/x":   "",
		"http://plain.com/x":     "",
		"https://localhost:3000": "",
	} {
		u, _ := url.Parse(target)
		p, err := tr.Proxy(&http.Request{URL: u})
		if err != nil {
			t.Fatal(err)
		}
		got := ""
		if p != nil {
			got = proxy.Redact(p)
		}
		if got != want {
			t.Errorf("%s: proxy %q, want %q", target, got, want)
		}
	}
}

func TestLogProxyNamesTheProxyNotItsCredentials(t *testing.T) {
	var buf bytes.Buffer
	log := slog.New(slog.NewTextHandler(&buf, nil))
	s := proxy.Settings{HTTPSProxy: "http://user:hunter2@proxy.internal:3128", NoProxy: "direct.com"}

	logProxy(log, "default", s, "wss://app.agentrq.com/api/v1/daemon/connect")
	out := buf.String()
	if !strings.Contains(out, "proxy=http://proxy.internal:3128") || strings.Contains(out, "hunter2") || strings.Contains(out, "user") {
		t.Fatalf("logged %q", out)
	}

	buf.Reset()
	logProxy(log, "default", s, "wss://direct.com/api/v1/daemon/connect")
	if buf.Len() != 0 {
		t.Fatalf("logged %q for a direct connection", buf.String())
	}
}

// tunnel answers CONNECT by tunnelling to upstream, whatever the target,
// and sends each target it was asked for on connects.
func tunnel(t *testing.T, upstream string, connects chan<- string) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if connects != nil {
			connects <- r.Method + " " + r.Host
		}
		c, _, _ := w.(http.Hijacker).Hijack()
		defer c.Close()
		up, err := net.Dial("tcp", upstream)
		if err != nil {
			return
		}
		defer up.Close()
		_, _ = c.Write([]byte("HTTP/1.1 200 Connection established\r\n\r\n"))
		go func() { _, _ = io.Copy(up, c) }()
		_, _ = io.Copy(c, up)
	}))
	t.Cleanup(srv.Close)
	return srv.Listener.Addr().String()
}

func TestDialerConnectsThroughTheProxy(t *testing.T) {
	ws := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
		if err != nil {
			return
		}
		_ = c.WriteMessage(websocket.TextMessage, []byte("hello "+r.Host))
		_ = c.Close()
	}))
	defer ws.Close()

	d := dialer{proxy: proxy.Settings{HTTPProxy: "http://" + tunnel(t, ws.Listener.Addr().String(), nil)}}
	conn, _, err := d.Dial("ws://backend.example/api/v1/daemon/connect", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_, msg, err := conn.ReadMessage()
	if err != nil || string(msg) != "hello backend.example" {
		t.Fatalf("read %q, %v", msg, err)
	}
}

func TestDialerErrorsSayWhereItFailed(t *testing.T) {
	notWS := httptest.NewServer(http.NotFoundHandler())
	defer notWS.Close()

	// Connected, and the backend did not upgrade: the backend's protocol.
	_, resp, err := dialer{}.Dial("ws"+strings.TrimPrefix(notWS.URL, "http")+"/api/v1/daemon/connect", nil)
	if err == nil || !strings.HasPrefix(err.Error(), "backend handshake: ") || resp == nil || resp.StatusCode != http.StatusNotFound {
		t.Fatalf("got %v", err)
	}

	// The proxy's own failure is reported as the proxy's, not the backend's.
	l, _ := net.Listen("tcp", "127.0.0.1:0")
	dead := l.Addr().String()
	_ = l.Close()
	_, _, err = dialer{proxy: proxy.Settings{HTTPProxy: "http://" + dead}}.Dial("ws://backend.example/x", nil)
	var pe *proxy.Error
	if !errors.As(err, &pe) || pe.Stage != proxy.StageDial || strings.HasPrefix(err.Error(), "backend handshake") {
		t.Fatalf("got %v", err)
	}

	_, _, err = dialer{proxy: proxy.Settings{HTTPProxy: "socks5://p:1"}}.Dial("ws://backend.example/x", nil)
	if !errors.Is(err, proxy.ErrBadProxy) || strings.HasPrefix(err.Error(), "backend handshake") {
		t.Fatalf("got %v", err)
	}
}

// The acceptance test: a daemon whose only way out is the proxy reaches the
// backend through it, and says so without naming the proxy's password.
func TestServeConnectsThroughTheProxy(t *testing.T) {
	clearProxyEnv(t)
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv("HOME", dir)
	t.Setenv("APPDATA", dir)

	hello := make(chan string, 1)
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/daemon/connect" {
			http.NotFound(w, r)
			return
		}
		c, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer c.Close()
		_, msg, err := c.ReadMessage()
		if err == nil {
			select {
			case hello <- r.Host + " " + string(msg):
			default:
			}
		}
		for {
			if _, _, err := c.ReadMessage(); err != nil {
				return
			}
		}
	}))
	defer backend.Close()

	connects := make(chan string, 8)
	proxyAddr := tunnel(t, backend.Listener.Addr().String(), connects)

	st, err := stores()
	if err != nil {
		t.Fatal(err)
	}
	f, err := (config.File{}).Add(config.Profile{
		ID:        "default",
		ServerURL: "http://backend.example",
		MachineID: "m1",
		UserID:    "u1",
		Insecure:  true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.save(f); err != nil {
		t.Fatal(err)
	}
	if err := st.tokens.Set("default", "t1"); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- cmdServe(ctx, []string{"--foreground", "--proxy", "http://user:hunter2@" + proxyAddr})
	}()

	select {
	case got := <-hello:
		if !strings.HasPrefix(got, "backend.example ") || !strings.Contains(got, "hello") {
			t.Fatalf("the backend heard %q", got)
		}
	case err := <-done:
		t.Fatalf("serve returned before connecting: %v", err)
	case <-time.After(10 * time.Second):
		t.Fatal("serve never reached the backend")
	}
	if got := <-connects; got != "CONNECT backend.example:80" {
		t.Fatalf("the proxy was asked %q", got)
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}
