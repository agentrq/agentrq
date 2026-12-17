// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package server

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rs/zerolog"
	zlog "github.com/rs/zerolog/log"
)

// retryUntil calls try until it succeeds or 10s pass, for a server Run is
// still bringing up on its own goroutine.
func retryUntil(t *testing.T, what string, try func() error) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		err := try()
		if err == nil {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s: %v", what, err)
		}
		select {
		case <-time.After(20 * time.Millisecond):
		}
	}
}

func shutdown(t *testing.T, s *service, done chan error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := s.Shutdown(ctx); err != nil {
		t.Fatalf("Shutdown: %v", err)
	}
	select {
	case err := <-done:
		if !errors.Is(err, http.ErrServerClosed) {
			t.Errorf("Run returned %v, want http.ErrServerClosed", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not return after Shutdown")
	}
}

// Without SSL, Run serves plain HTTP on the configured port until Shutdown.
func TestRunServesPlainHTTP(t *testing.T) {
	port := freePort(t)
	svc, err := New(Params{
		Config: Config{Port: port},
		Router: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, "ok") }),
	})
	if err != nil {
		t.Fatal(err)
	}
	s := svc.(*service)
	done := make(chan error, 1)
	go func() { done <- s.Run() }()

	retryUntil(t, "GET over plain HTTP", func() error {
		res, err := http.Get(fmt.Sprintf("http://127.0.0.1:%d/", port))
		if err != nil {
			return err
		}
		defer res.Body.Close()
		body, _ := io.ReadAll(res.Body)
		if res.StatusCode != http.StatusOK || string(body) != "ok" {
			t.Fatalf("got %d %q, want 200 \"ok\"", res.StatusCode, body)
		}
		return nil
	})

	shutdown(t, s, done)
}

// Listening runs once the port is bound, never when it is taken, and its
// error stops the server and frees the port.
func TestRunListening(t *testing.T) {
	busy, err := net.Listen("tcp", ":0")
	if err != nil {
		t.Fatal(err)
	}
	defer busy.Close()
	called := 0
	failing := errors.New("not recorded")
	run := func(port int) error {
		svc, err := New(Params{Config: Config{Port: port}, Listening: func() error { called++; return failing }})
		if err != nil {
			t.Fatal(err)
		}
		return svc.Run()
	}
	if err := run(busy.Addr().(*net.TCPAddr).Port); err == nil || called != 0 {
		t.Fatalf("Run on a taken port = %v, Listening called %d times", err, called)
	}
	port := freePort(t)
	if err := run(port); !errors.Is(err, failing) || called != 1 {
		t.Fatalf("Run = %v, Listening called %d times", err, called)
	}
	ln, err := net.Listen("tcp", fmt.Sprintf(":%d", port))
	if err != nil {
		t.Fatalf("the port was not freed: %v", err)
	}
	ln.Close()
}

func TestRunSSLSetupFailures(t *testing.T) {
	t.Run("no domain", func(t *testing.T) {
		s := &service{cfg: Config{SSLEnabled: true}}
		err := s.Run()
		if err == nil || !strings.Contains(err.Error(), "domain is not set") {
			t.Fatalf("Run = %v, want the missing domain refused", err)
		}
	})

	t.Run("cache dir cannot be created", func(t *testing.T) {
		file := filepath.Join(t.TempDir(), "a-file")
		if err := os.WriteFile(file, nil, 0600); err != nil {
			t.Fatal(err)
		}
		s := &service{cfg: Config{SSLEnabled: true, Config: onDomain("example.com"), SSLCacheDir: filepath.Join(file, "certs")}}
		err := s.Run()
		if err == nil || !strings.Contains(err.Error(), "failed to create ssl cache dir") {
			t.Fatalf("Run = %v, want the cache dir failure", err)
		}
	})
}

// With no certificate on disk, Run still starts (the certificate manager
// obtains one), but a port it cannot listen on is an error.
func TestRunSSLPortTaken(t *testing.T) {
	busy, err := net.Listen("tcp", ":0")
	if err != nil {
		t.Fatal(err)
	}
	defer busy.Close()
	port := busy.Addr().(*net.TCPAddr).Port

	obtained := make(chan struct{}, 1)
	s := &service{
		cfg:      Config{SSLEnabled: true, Port: freePort(t), SSLPort: port, Config: onDomain("example.com"), SSLCacheDir: t.TempDir()},
		obtainer: &fakeObtainer{err: errors.New("CA unavailable"), called: obtained},
	}

	err = s.Run()
	if err == nil || !strings.Contains(err.Error(), "TLS listener setup failed") {
		t.Fatalf("Run = %v, want the TLS listener failure", err)
	}

	// The missing local certificate sends the manager to the CA.
	select {
	case <-obtained:
	case <-time.After(5 * time.Second):
		t.Fatal("the certificate manager never asked the CA")
	}
	if err := s.Shutdown(context.Background()); err != nil {
		t.Fatalf("Shutdown: %v", err)
	}
}

// Without its HTTP port no certificate could be renewed: the server refuses to
// start, and does not ask the CA.
func TestRunSSLNeedsTheHTTPPort(t *testing.T) {
	busy, err := net.Listen("tcp", ":0")
	if err != nil {
		t.Fatal(err)
	}
	defer busy.Close()
	obtained := make(chan struct{}, 1)
	s := &service{
		cfg:      Config{SSLEnabled: true, Port: busy.Addr().(*net.TCPAddr).Port, SSLPort: freePort(t), Config: onDomain("example.com"), SSLCacheDir: t.TempDir()},
		obtainer: &fakeObtainer{err: errors.New("CA unavailable"), called: obtained},
	}
	if err := s.Run(); err == nil || !strings.Contains(err.Error(), "HTTP listener setup failed") {
		t.Fatalf("Run = %v, want the HTTP listener failure", err)
	}
	select {
	case <-obtained:
		t.Error("the CA was asked")
	case <-time.After(50 * time.Millisecond):
	}
}

// A port-80 server that stops on its own is logged, and one shut down is not.
func TestLogRedirectError(t *testing.T) {
	var out bytes.Buffer
	old := zlog.Logger
	zlog.Logger = zerolog.New(&out)
	defer func() { zlog.Logger = old }()
	logRedirectError(http.ErrServerClosed)
	if out.Len() != 0 {
		t.Errorf("a shutdown was logged: %s", out.String())
	}
	logRedirectError(errors.New("accept failed"))
	if !strings.Contains(out.String(), "accept failed") {
		t.Errorf("logged %q, want the failure", out.String())
	}
}

// The port-80 server is behind the guard it is given.
func TestRunGuardsTheHTTPPort(t *testing.T) {
	port := freePort(t)
	listening := make(chan struct{})
	svc, err := New(Params{
		Config:    Config{SSLEnabled: true, Port: port, SSLPort: freePort(t), Config: onDomain("example.com"), SSLCacheDir: t.TempDir()},
		Listening: func() error { close(listening); return nil },
		HTTPPortGuard: func(http.Handler) http.Handler {
			return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusTooManyRequests) })
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	s := svc.(*service)
	s.obtainer = &fakeObtainer{err: errors.New("CA unavailable")}
	done := make(chan error, 1)
	go func() { done <- s.Run() }()
	<-listening
	retryUntil(t, "a guarded port 80", func() error {
		res, err := http.Get(fmt.Sprintf("http://127.0.0.1:%d%stoken", port, challengePath))
		if err != nil {
			return err
		}
		defer res.Body.Close()
		if res.StatusCode != http.StatusTooManyRequests {
			return fmt.Errorf("status %d", res.StatusCode)
		}
		return nil
	})
	shutdown(t, s, done)
}

// An unset SSL port means 443.
func TestRunSSLDefaultsToPort443(t *testing.T) {
	// Where the test may bind :443 it holds it, so Run cannot; elsewhere Run
	// is refused it just as the test was.
	if hold, err := net.Listen("tcp", ":443"); err == nil {
		defer hold.Close()
	}

	obtained := make(chan struct{}, 1)
	s := &service{
		cfg:      Config{SSLEnabled: true, Port: freePort(t), Config: onDomain("example.com"), SSLCacheDir: t.TempDir()},
		obtainer: &fakeObtainer{err: errors.New("CA unavailable"), called: obtained},
	}
	err := s.Run()
	if err == nil || !strings.Contains(err.Error(), ":443") {
		t.Fatalf("Run = %v, want the failure to listen on :443", err)
	}
	select {
	case <-obtained:
	case <-time.After(5 * time.Second):
		t.Fatal("the certificate manager never asked the CA")
	}
	if err := s.Shutdown(context.Background()); err != nil {
		t.Fatalf("Shutdown: %v", err)
	}
}

// The TLS server hands its certificate only to the app's own names, and to
// nobody while it has none.
func TestRunTLSRefusesUnknownHostsAndAMissingCertificate(t *testing.T) {
	dir := t.TempDir()
	certPEM, keyPEM := newTestPair(t, testDomains, 90*24*time.Hour)
	if err := os.WriteFile(filepath.Join(dir, certFileName), certPEM, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, keyFileName), keyPEM, 0600); err != nil {
		t.Fatal(err)
	}

	port := freePort(t)
	s := &service{
		cfg:      Config{SSLEnabled: true, Port: freePort(t), SSLPort: port, Config: onDomain("example.com"), SSLCacheDir: dir},
		router:   http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, "ok") }),
		obtainer: &fakeObtainer{err: errors.New("the CA must not be asked")},
	}
	done := make(chan error, 1)
	go func() { done <- s.Run() }()

	handshake := func(serverName string) error {
		conn, err := tls.Dial("tcp", fmt.Sprintf("127.0.0.1:%d", port), &tls.Config{ServerName: serverName, InsecureSkipVerify: true})
		if err != nil {
			return err
		}
		return conn.Close()
	}
	retryUntil(t, "TLS handshake for app.example.com", func() error { return handshake("app.example.com") })

	if err := handshake("attacker.com"); err == nil {
		t.Error("a handshake for a host outside the domain succeeded")
	}

	s.certMu.Lock()
	s.currCert = nil
	s.certMu.Unlock()
	if err := handshake("app.example.com"); err == nil {
		t.Error("a handshake succeeded with no certificate loaded")
	}

	shutdown(t, s, done)
}

type hijackableRecorder struct {
	*httptest.ResponseRecorder
	hijacked bool
}

func (h *hijackableRecorder) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	h.hijacked = true
	return nil, nil, nil
}

// Hijack reaches the wrapped writer when it can be hijacked, and says so when
// it cannot, rather than panicking.
func TestStatusResponseWriterHijack(t *testing.T) {
	inner := &hijackableRecorder{ResponseRecorder: httptest.NewRecorder()}
	if _, _, err := (&statusResponseWriter{ResponseWriter: inner}).Hijack(); err != nil {
		t.Fatalf("Hijack: %v", err)
	}
	if !inner.hijacked {
		t.Error("Hijack did not reach the wrapped writer")
	}

	_, _, err := (&statusResponseWriter{ResponseWriter: httptest.NewRecorder()}).Hijack()
	if err == nil || !strings.Contains(err.Error(), "cannot be hijacked") {
		t.Fatalf("Hijack on a plain writer = %v, want an error", err)
	}
}
