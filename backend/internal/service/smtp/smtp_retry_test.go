// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package smtp

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"net/http/httptest"
	"net/textproto"
	"slices"
	"testing"
	"time"
)

func sendTo(ctx context.Context, port int) error {
	return New(Config{Enabled: true, Host: "127.0.0.1", Port: port, Username: "u", Password: "p", From: "noreply@example.com"}).
		Send(ctx, SendRequest{To: []string{"a@example.com"}, Subject: "s", Body: "b"})
}

// Once the server took the message, a failed goodbye is not a failed send: the
// caller sends again on an error, and the message would arrive twice.
func TestSend_AFailedGoodbyeIsNoFailure(t *testing.T) {
	srv := newFakeServer(t, listenPlain(t))
	srv.failOn, srv.failCode = "QUIT", "421"
	srv.start()
	if err := sendTo(context.Background(), srv.port()); err != nil {
		t.Fatalf("Send: %v", err)
	}
	srv.wait()
}

func TestSend_StartsTLSWhereOffered(t *testing.T) {
	// listenTLS makes this process trust the standard library's test
	// certificate, which the server upgrades with.
	_ = listenTLS(t).Close()
	ts := httptest.NewUnstartedServer(nil)
	ts.StartTLS()
	cert := ts.TLS.Certificates[0]
	ts.Close()

	srv := newFakeServer(t, listenPlain(t))
	srv.startTLS = &tls.Config{Certificates: []tls.Certificate{cert}}
	srv.start()
	if err := sendTo(context.Background(), srv.port()); err != nil {
		t.Fatalf("Send: %v", err)
	}
	srv.wait()
	if want := []string{"EHLO", "STARTTLS", "EHLO", "AUTH", "MAIL", "RCPT", "DATA", "QUIT"}; !slices.Equal(srv.verbs, want) {
		t.Errorf("said %v, want %v", srv.verbs, want)
	}
}

func TestSend_Refusals(t *testing.T) {
	for name, setup := range map[string]func(s *fakeServer){
		"STARTTLS refused": func(s *fakeServer) {
			s.startTLS, s.failOn, s.failCode = &tls.Config{}, "STARTTLS", "454"
		},
		"no AUTH offered": func(s *fakeServer) { s.noAuth = true },
	} {
		t.Run(name, func(t *testing.T) {
			srv := newFakeServer(t, listenPlain(t))
			setup(srv)
			srv.start()
			if err := sendTo(context.Background(), srv.port()); err == nil {
				t.Fatal("Send returned no error")
			}
			srv.wait()
		})
	}
}

// A reply keeps its code, and a server that cannot be reached says it failed
// while dialling: the caller tells from them whether to send again.
func TestSend_ErrorsSayWhatFailed(t *testing.T) {
	srv := newFakeServer(t, listenPlain(t))
	srv.failOn, srv.failCode = "RCPT", "451"
	srv.start()
	var reply *textproto.Error
	if err := sendTo(context.Background(), srv.port()); !errors.As(err, &reply) || reply.Code != 451 {
		t.Errorf("got %v, want a 451 reply", err)
	}
	srv.wait()

	closed := listenPlain(t)
	port := closed.Addr().(*net.TCPAddr).Port
	_ = closed.Close()
	var op *net.OpError
	if err := sendTo(context.Background(), port); !errors.As(err, &op) || op.Op != "dial" {
		t.Errorf("got %v, want a dial failure", err)
	}
}

func TestSend_ARefusedGreetingKeepsItsCode(t *testing.T) {
	srv := newFakeServer(t, listenPlain(t))
	srv.failOn, srv.failCode = "EHLO", "421"
	srv.start()
	var reply *textproto.Error
	if err := sendTo(context.Background(), srv.port()); !errors.As(err, &reply) || reply.Code != 421 {
		t.Errorf("got %v, want a 421 reply", err)
	}
	srv.wait()
}

// A server that stops answering holds the sender only until the deadline.
func TestSend_GivesUpOnASilentServer(t *testing.T) {
	silent := listenPlain(t)
	t.Cleanup(func() { _ = silent.Close() })
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	if err := sendTo(ctx, silent.Addr().(*net.TCPAddr).Port); err == nil {
		t.Fatal("Send returned no error")
	}
}
