// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package server

import (
	"crypto/tls"
	"net"
	"net/http"
	"sync/atomic"
	"testing"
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

// frozenConn is a client's connection that stops reading once frozen.
type frozenConn struct {
	net.Conn
	frozen *atomic.Bool
	thaw   chan struct{}
}

func (c frozenConn) Read(b []byte) (int, error) {
	if c.frozen.Load() {
		<-c.thaw
		return 0, net.ErrClosed
	}
	return c.Conn.Read(b)
}

// An HTTP/2 client that stops reading its socket holds no handler for good,
// whatever its flow-control window still allows.
func TestTLSServerGivesUpAStalledHTTP2Connection(t *testing.T) {
	certPEM, keyPEM := newTestPair(t, []string{"localhost"}, time.Hour)
	cert, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		t.Fatal(err)
	}
	var frozen atomic.Bool
	start, failed := make(chan struct{}), make(chan error, 1)
	srv := newTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rc := http.NewResponseController(w)
		_ = rc.Flush()
		<-start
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
	}), 300*time.Millisecond)

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		_ = srv.Serve(tls.NewListener(smallSendBuffers{ln}, &tls.Config{Certificates: []tls.Certificate{cert}, NextProtos: []string{"h2"}}))
	}()
	t.Cleanup(func() { srv.Close() })

	thaw := make(chan struct{})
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
			return frozenConn{Conn: c, frozen: &frozen, thaw: thaw}, nil
		},
	}}
	t.Cleanup(func() { close(thaw); client.CloseIdleConnections() })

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

	select {
	case <-failed:
	case <-time.After(10 * time.Second):
		t.Fatal("the handler is still writing to a client that reads nothing")
	}
}
