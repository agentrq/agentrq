// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package server

import (
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"testing"
	"time"
)

// A sender who says nothing, or never ends its headers, holds no connection
// for good, and a handler can bound how long a body is read for.
func TestASlowSenderIsGivenUp(t *testing.T) {
	oldHeader, oldIdle := readHeaderTimeout, idleTimeout
	readHeaderTimeout, idleTimeout = 300*time.Millisecond, 300*time.Millisecond
	t.Cleanup(func() { readHeaderTimeout, idleTimeout = oldHeader, oldIdle })

	port := freePort(t)
	read := make(chan error, 1)
	svc, err := New(Params{
		Config: Config{Port: port},
		Router: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodPost {
				return
			}
			err := http.NewResponseController(w).SetReadDeadline(time.Now().Add(300 * time.Millisecond))
			if err == nil {
				_, err = io.ReadAll(r.Body)
			}
			read <- err
		}),
	})
	if err != nil {
		t.Fatal(err)
	}
	s := svc.(*service)
	done := make(chan error, 1)
	go func() { done <- s.Run() }()
	t.Cleanup(func() { shutdown(t, s, done) })

	addr := fmt.Sprintf("127.0.0.1:%d", port)
	dial := func(send string) net.Conn {
		var conn net.Conn
		retryUntil(t, "connect", func() (err error) {
			conn, err = net.Dial("tcp", addr)
			return err
		})
		_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
		if _, err := io.WriteString(conn, send); err != nil {
			t.Fatal(err)
		}
		return conn
	}
	for name, send := range map[string]string{
		"nothing":     "",
		"half a head": "GET / HTTP/1.1\r\nHost: localhost\r\nX-A: ",
		"idle":        "GET / HTTP/1.1\r\nHost: localhost\r\n\r\n",
	} {
		conn := dial(send)
		// Ends when the server closes, and fails on the deadline otherwise.
		if _, err := io.ReadAll(conn); errors.Is(err, os.ErrDeadlineExceeded) {
			t.Errorf("%s: the connection was held", name)
		}
		conn.Close()
	}

	conn := dial("POST / HTTP/1.1\r\nHost: localhost\r\nContent-Length: 10\r\n\r\nabc")
	defer conn.Close()
	select {
	case err := <-read:
		if !errors.Is(err, os.ErrDeadlineExceeded) {
			t.Errorf("reading the body: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Error("the body was read for ever")
	}
}
