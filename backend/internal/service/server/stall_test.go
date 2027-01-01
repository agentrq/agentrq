// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package server

import (
	"crypto/tls"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

// smallSendBuffers makes a connection's socket fill before the client's HTTP/2
// window does.
type smallSendBuffers struct{ net.Listener }

func (l smallSendBuffers) Accept() (net.Conn, error) {
	c, err := l.Listener.Accept()
	if err == nil {
		_ = c.(*net.TCPConn).SetWriteBuffer(16 << 10)
	}
	return c, err
}

// frozenConn is a client's connection that stops reading while frozen.
type frozenConn struct {
	net.Conn
	frozen *atomic.Bool
}

func (c frozenConn) Read(b []byte) (int, error) {
	for c.frozen.Load() {
		time.Sleep(5 * time.Millisecond)
	}
	return c.Conn.Read(b)
}

// frozenDownload serves write over HTTP/2 to a client that reads nothing from
// its socket until frozen is false again, once write has begun.
func frozenDownload(t *testing.T, write func(w http.ResponseWriter)) (body io.Reader, frozen *atomic.Bool) {
	t.Helper()
	certPEM, keyPEM := newTestPair(t, []string{"localhost"}, time.Hour)
	cert, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		t.Fatal(err)
	}
	frozen = new(atomic.Bool)
	start := make(chan struct{})
	srv := &http.Server{ConnContext: withStallConn, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sw := newStatusResponseWriter(w, r)
		sw.Flush()
		<-start
		write(sw)
	})}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		_ = srv.Serve(tls.NewListener(stallListener{smallSendBuffers{ln}}, &tls.Config{Certificates: []tls.Certificate{cert}, NextProtos: []string{"h2"}}))
	}()
	t.Cleanup(func() { srv.Close() })

	client := &http.Client{Transport: &http.Transport{
		ForceAttemptHTTP2: true,
		TLSClientConfig:   &tls.Config{InsecureSkipVerify: true},
		HTTP2:             &http.HTTP2Config{MaxReceiveBufferPerStream: 3 << 20, MaxReceiveBufferPerConnection: 3 << 20},
		Dial: func(network, addr string) (net.Conn, error) {
			c, err := net.Dial(network, addr)
			if err != nil {
				return nil, err
			}
			_ = c.(*net.TCPConn).SetReadBuffer(16 << 10)
			return frozenConn{Conn: c, frozen: frozen}, nil
		},
	}}
	t.Cleanup(func() { frozen.Store(false); client.CloseIdleConnections() })

	res, err := client.Get("https://" + ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { res.Body.Close() })
	if res.ProtoMajor != 2 {
		t.Fatalf("spoke %s, want HTTP/2", res.Proto)
	}
	frozen.Store(true)
	close(start)
	return res.Body, frozen
}

// An HTTP/2 client that stops reading its socket holds no handler that set a
// write deadline for good, whatever its flow-control window still allows.
func TestTLSServerGivesUpAStalledHTTP2Connection(t *testing.T) {
	failed := make(chan error, 1)
	frozenDownload(t, func(w http.ResponseWriter) {
		rc := http.NewResponseController(w)
		chunk := make([]byte, 64<<10)
		for {
			_ = rc.SetWriteDeadline(time.Now().Add(300 * time.Millisecond))
			_, err := w.Write(chunk)
			if err == nil {
				err = rc.Flush()
			}
			if err != nil {
				failed <- err
				return
			}
		}
	})
	select {
	case <-failed:
	case <-time.After(10 * time.Second):
		t.Fatal("the handler is still writing to a client that reads nothing")
	}
}

// A download sets no deadline, and one its client pauses goes on from there.
func TestTLSServerKeepsAPausedDownload(t *testing.T) {
	const size = 2 << 20
	wrote := make(chan error, 1)
	body, frozen := frozenDownload(t, func(w http.ResponseWriter) {
		_, err := w.Write(make([]byte, size))
		wrote <- err
	})
	select {
	case err := <-wrote:
		t.Fatalf("the client took all of it, or was cut off: %v", err)
	case <-time.After(time.Second):
	}
	frozen.Store(false)
	if n, err := io.Copy(io.Discard, body); n != size || err != nil {
		t.Fatalf("got %d of %d bytes: %v", n, size, err)
	}
}

// slowSocket is a socket with a full send buffer: each write waits until its
// deadline, and has then sent what takes returns.
type slowSocket struct {
	net.Conn
	takes    func() int
	deadline time.Time
}

func (s *slowSocket) SetWriteDeadline(t time.Time) error { s.deadline = t; return nil }

func (s *slowSocket) Write(p []byte) (int, error) {
	time.Sleep(time.Until(s.deadline))
	n := min(s.takes(), len(p))
	if n == len(p) {
		return n, nil
	}
	return n, os.ErrDeadlineExceeded
}

func TestStallConnLimitsAWriteThatGetsNothingOut(t *testing.T) {
	const size = 1 << 20
	for name, tc := range map[string]struct {
		limit, deadline time.Duration
		takes           func(since time.Duration) int
		fails           time.Duration // 0 when it does not
	}{
		"a slow line gets it all, in more than the limit": {limit: time.Minute, takes: func(time.Duration) int { return 64 << 10 }},
		"a client that takes nothing":                     {limit: time.Minute, takes: func(time.Duration) int { return 0 }, fails: time.Minute},
		"one that stops half way": {limit: time.Minute, fails: 90 * time.Second, takes: func(since time.Duration) int {
			if since <= 30*time.Second {
				return 1
			}
			return 0
		}},
		"no limit, and a pause of an hour": {takes: func(since time.Duration) int {
			if since < time.Hour {
				return 0
			}
			return size
		}},
		"the caller's own deadline": {deadline: 7 * time.Second, takes: func(time.Duration) int { return 1 }, fails: 7 * time.Second},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				start := time.Now()
				c := &stallConn{Conn: &slowSocket{takes: func() int { return tc.takes(time.Since(start)) }}}
				c.limitStalls(tc.limit)
				if tc.deadline > 0 {
					_ = c.SetWriteDeadline(start.Add(tc.deadline))
				}
				n, err := c.Write(make([]byte, size))
				if tc.fails == 0 {
					if n != size || err != nil {
						t.Fatalf("wrote %d of %d: %v", n, size, err)
					}
					return
				}
				if took := time.Since(start); !errors.Is(err, os.ErrDeadlineExceeded) || took != tc.fails {
					t.Fatalf("failed with %v after %v, want %v", err, took, tc.fails)
				}
			})
		})
	}
}

// A deadline set while a write is stuck ends it at once, as Close relies on.
func TestStallConnDeadlineEndsTheWriteUnderWay(t *testing.T) {
	ours, theirs := net.Pipe()
	defer theirs.Close()
	c := &stallConn{Conn: ours}
	failed := make(chan error, 1)
	go func() { _, err := c.Write([]byte("x")); failed <- err }()
	for {
		if err := c.SetDeadline(time.Now()); err != nil {
			t.Fatal(err)
		}
		select {
		case err := <-failed:
			if !errors.Is(err, os.ErrDeadlineExceeded) {
				t.Fatal(err)
			}
			ours.Close()
			if c.SetDeadline(time.Now()) == nil {
				t.Fatal("a closed connection took a deadline")
			}
			return
		case <-time.After(10 * time.Millisecond):
		}
	}
}

func TestStallConnClosesItsWriteSide(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	client, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	c, err := stallListener{ln}.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if err := c.(*stallConn).CloseWrite(); err != nil {
		t.Fatal(err)
	}
	if n, err := client.Read(make([]byte, 1)); n != 0 || err != io.EOF {
		t.Fatalf("read %d, %v, want the end", n, err)
	}
	ln.Close()
	if _, err := (stallListener{ln}).Accept(); err == nil {
		t.Fatal("a closed listener accepted")
	}
	if err := (&stallConn{Conn: &slowSocket{}}).CloseWrite(); !errors.Is(err, errors.ErrUnsupported) {
		t.Fatalf("got %v", err)
	}
}
