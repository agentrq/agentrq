// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package server

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"os"
	"sync"
	"time"
)

// stallListener's connections are stallConns.
type stallListener struct{ net.Listener }

func (l stallListener) Accept() (net.Conn, error) {
	c, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	return &stallConn{Conn: c}, nil
}

// writeRetry is how often a blocked write is tried again. Linux wakes a
// blocked writer only once a third of the send buffer is free, over a minute
// on a slow line, but takes more bytes as soon as any have left.
const writeRetry = 5 * time.Second

// stallConn is a connection that tells a slow client from one that takes
// nothing: a write that still gets bytes out goes on however long it takes.
type stallConn struct {
	net.Conn
	mu       sync.Mutex
	deadline time.Time     // the caller's own, zero for none
	try      time.Time     // when the write under way is tried again
	limit    time.Duration // how long a write may get nothing out, 0 for good
}

// limitStalls ends the connection once a write gets nothing out for d.
func (c *stallConn) limitStalls(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.limit = d
}

// nextTry sets the socket's deadline for one try, and returns whether the
// write has any time left: it began, or last got bytes out, at moved.
func (c *stallConn) nextTry(moved time.Time) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := time.Now()
	if c.limit > 0 && now.Sub(moved) >= c.limit {
		return false
	}
	c.try = now.Add(writeRetry)
	if c.limit > 0 && c.try.After(moved.Add(c.limit)) {
		c.try = moved.Add(c.limit)
	}
	if !c.deadline.IsZero() && c.try.After(c.deadline) {
		c.try = c.deadline
	}
	_ = c.Conn.SetWriteDeadline(c.try)
	return c.deadline.IsZero() || now.Before(c.deadline)
}

func (c *stallConn) Write(p []byte) (int, error) {
	n, moved := 0, time.Now()
	for c.nextTry(moved) {
		m, err := c.Conn.Write(p[n:])
		n += m
		if !errors.Is(err, os.ErrDeadlineExceeded) {
			return n, err
		}
		if m > 0 {
			moved = time.Now()
		}
	}
	return n, os.ErrDeadlineExceeded
}

func (c *stallConn) SetWriteDeadline(t time.Time) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.deadline = t
	if t.IsZero() || t.After(c.try) {
		return nil // the write under way finds it at its next try
	}
	return c.Conn.SetWriteDeadline(t)
}

func (c *stallConn) SetDeadline(t time.Time) error {
	if err := c.Conn.SetReadDeadline(t); err != nil {
		return err
	}
	return c.SetWriteDeadline(t)
}

// CloseWrite is how net/http lets a client read an answer sent before its
// request was read whole.
func (c *stallConn) CloseWrite() error {
	if w, ok := c.Conn.(interface{ CloseWrite() error }); ok {
		return w.CloseWrite()
	}
	return errors.ErrUnsupported
}

type stallConnKey struct{}

// withStallConn keeps a TLS connection's stallConn in its requests' context.
func withStallConn(ctx context.Context, c net.Conn) context.Context {
	if t, ok := c.(*tls.Conn); ok {
		c = t.NetConn()
	}
	return context.WithValue(ctx, stallConnKey{}, c)
}
