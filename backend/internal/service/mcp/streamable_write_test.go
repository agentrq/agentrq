// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/internal/service/mcp/jsonrpc"
)

// shRawStream opens a GET stream on a socket the test reads by hand, and
// returns once the stream's first bytes are in.
func shRawStream(t *testing.T, addr, id string) (net.Conn, *bufio.Reader) {
	t.Helper()
	u, _ := url.Parse(addr)
	conn, err := net.Dial("tcp", u.Host)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	_, _ = io.WriteString(conn, "GET / HTTP/1.1\r\nHost: "+u.Host+"\r\nAccept: text/event-stream\r\nMcp-Session-Id: "+id+"\r\n\r\n")
	r := bufio.NewReaderSize(conn, 64<<10)
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			t.Fatal(err)
		}
		if line == ": ok\n" {
			return conn, r
		}
	}
}

func shWriteTimeoutServer(t *testing.T, timeout time.Duration) (*Server, string, string) {
	t.Helper()
	before := streamWriteTimeout
	streamWriteTimeout = timeout
	// Restored after the server has closed, which its cleanup below does first.
	t.Cleanup(func() { streamWriteTimeout = before })
	srv := shServer(nil)
	h := shHandler(srv, &StreamableHTTPOptions{SessionIDs: newSHIDs()})
	hs := httptest.NewServer(h)
	t.Cleanup(hs.Close)
	resp, _ := shPost(t, hs.URL, shInit(1, "2025-11-25", "c"), "Mcp-Protocol-Version", "2025-11-25")
	return srv, hs.URL, resp.Header.Get("Mcp-Session-Id")
}

// A client that has stopped reading holds no sender for good: the write
// fails, so what it carried counts as undelivered, and the session's stream
// is free for the client that comes back.
func TestStreamableWriteTimeoutClientStopsReading(t *testing.T) {
	srv, addr, id := shWriteTimeoutServer(t, 300*time.Millisecond)
	shRawStream(t, addr, id)
	ss := shSession(t, srv, id)

	failed := make(chan error, 1)
	go func() {
		big := map[string]any{"v": strings.Repeat("x", 1<<20)}
		for {
			if err := ss.Notify(context.Background(), "notifications/x", big); err != nil {
				failed <- err
				return
			}
		}
	}()
	select {
	case err := <-failed:
		if !strings.Contains(err.Error(), "undelivered message") {
			t.Fatalf("got %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("a send to a client that reads nothing is still held after 10s")
	}

	deadline := time.Now().Add(5 * time.Second)
	for {
		s := shOpen(t, addr, http.MethodGet, "", "Mcp-Session-Id", id)
		if s.resp.StatusCode == http.StatusOK {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("the stream is still taken: %d", s.resp.StatusCode)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// The limit is on progress, not on a message: one that takes several times
// the limit to arrive still does, and the stream stays usable afterwards.
func TestStreamableWriteTimeoutSlowClient(t *testing.T) {
	const timeout = time.Second
	srv, addr, id := shWriteTimeoutServer(t, timeout)
	_, r := shRawStream(t, addr, id)
	ss := shSession(t, srv, id)

	const size = 24 << 20
	sent := make(chan error, 1)
	start := time.Now()
	go func() {
		sent <- ss.Notify(context.Background(), "notifications/x", map[string]any{"v": strings.Repeat("x", size)})
	}()
	buf := make([]byte, 64<<10)
	for got := 0; got < size; {
		n, err := io.ReadFull(r, buf[:min(len(buf), size-got)])
		if err != nil {
			t.Fatalf("after %d bytes: %v", got, err)
		}
		got += n
		time.Sleep(10 * time.Millisecond)
	}
	if err := <-sent; err != nil {
		t.Fatalf("a client that kept reading was cut off: %v", err)
	}
	if took := time.Since(start); took < 2*timeout {
		t.Fatalf("took only %v: the test did not outlast the limit", took)
	}

	// The deadline is not left behind: the idle stream outlives it.
	time.Sleep(timeout + 200*time.Millisecond)
	if err := ss.Notify(context.Background(), "notifications/y", nil); err != nil {
		t.Fatalf("an idle stream was cut off: %v", err)
	}
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(line, `"method":"notifications/y"`) {
			return
		}
	}
}

// shUnflushable takes a write and fails the flush, as a connection that has
// gone does with anything small enough to be buffered.
type shUnflushable struct{ *httptest.ResponseRecorder }

func (shUnflushable) FlushError() error { return errors.New("broken pipe") }

func TestStreamableFailedFlushIsUndelivered(t *testing.T) {
	st := newStream(shUnflushable{httptest.NewRecorder()}, nil, false, false)
	if err := st.write([]byte("{}"), jsonrpc.ID{}, 0); err == nil || err.Error() != "broken pipe" {
		t.Fatalf("got %v", err)
	}
}

// shUnflushed is a ResponseWriter that cannot flush at all.
type shUnflushed struct{ w http.ResponseWriter }

func (u shUnflushed) Header() http.Header         { return u.w.Header() }
func (u shUnflushed) Write(b []byte) (int, error) { return u.w.Write(b) }
func (u shUnflushed) WriteHeader(status int)      { u.w.WriteHeader(status) }

// A writer with no flush and no deadline takes a message as it always did.
func TestStreamableWriterWithoutFlush(t *testing.T) {
	w := httptest.NewRecorder()
	st := newStream(shUnflushed{w}, nil, false, false)
	if err := st.write([]byte("{}"), jsonrpc.ID{}, 0); err != nil || w.Body.String() != "event: message\ndata: {}\n\n" {
		t.Fatalf("wrote %q, error %v", w.Body.String(), err)
	}
}

// A protocol error sent as plain JSON keeps its length.
func TestStreamableStatusErrorHasALength(t *testing.T) {
	w := httptest.NewRecorder()
	st := newStream(w, nil, true, false)
	if err := st.write([]byte("{}"), jsonrpc.ID{}, http.StatusBadRequest); err != nil || w.Header().Get("Content-Length") != "2" {
		t.Fatalf("Content-Length %q, error %v", w.Header().Get("Content-Length"), err)
	}
}
