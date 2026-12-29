// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: Apache-2.0

package link

import (
	"encoding/json"
	"errors"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"

	"github.com/agentrq/agentrq/daemon/internal/stream"
	"github.com/agentrq/agentrq/daemon/internal/supervisor"
	"github.com/agentrq/agentrq/daemon/wire"
)

// Timings for the socket. The read deadline is generous relative to the ping
// period so a slow network costs a round trip rather than the connection.
const (
	writeWait  = 10 * time.Second
	pongWait   = 90 * time.Second
	pingPeriod = 30 * time.Second
	maxFrame   = 1 << 20
)

// keepalive is what each ping carries and its pong carries back, which tells an
// answer from a pong nobody asked for.
const keepalive = "agentrqd"

// SendQueue is how many frames may be waiting to go out.
//
// Bounded, and that bound is the whole point. A terminal producing more than
// the network can carry must not grow this queue until the daemon runs out of
// memory; it is told the send would block, and the pump answers by discarding
// the backlog and repainting the screen instead. Losing intermediate frames
// and keeping a correct screen is the only safe way to shed load from a
// stateful stream.
const SendQueue = 256

// Conn is one connection to the backend.
//
// Writes go through a queue and a single goroutine because gorilla permits one
// concurrent writer, and this socket is written by every session's pump, the
// keepalive and the control replies at once.
type Conn struct {
	ws   *websocket.Conn
	out  chan []byte
	done chan struct{}

	closeOnce sync.Once
	closeErr  error

	// lastScreen is what a session's terminal showed last; nil for none.
	lastScreen func(id uint64) string
	// keepScreen holds a last screen this connection did not take; nil for none.
	keepScreen func(id uint64, text string)
	// live is the link's connection now, nil between connections.
	live func() *Conn
	// waiting is whether the server has yet to take the machine; nil for not.
	waiting func() bool
	// unheard holds the reports no server is known to have read; nil for none.
	unheard *unheard
	// pinged is when the ping still to be answered was sent, in nanoseconds;
	// 0 for none.
	pinged atomic.Int64
	// ending holds a lock for each session that ended, which keeps its last
	// screen ahead of every report of its end.
	ending sync.Map

	pingEvery time.Duration
}

// NewConn wraps an open socket.
func NewConn(ws *websocket.Conn) *Conn {
	return newConn(ws, pingPeriod)
}

func newConn(ws *websocket.Conn, pingEvery time.Duration) *Conn {
	c := &Conn{ws: ws, out: make(chan []byte, SendQueue), done: make(chan struct{}), pingEvery: pingEvery}
	go c.write()
	return c
}

// Send queues a frame.
//
// Never blocks. A full queue is reported as [stream.ErrBackpressure] rather
// than waited on: blocking here would stall the pseudo-terminal read loop,
// which would stall the program on the other end of it — a slow network would
// quietly become a slow machine.
func (c *Conn) Send(f wire.Frame) error {
	b, err := f.Encode()
	if err != nil {
		return err
	}
	// Checked before the send rather than as another case of it: a select
	// whose cases are both ready picks at random, so a closed connection would
	// accept frames about half the time.
	select {
	case <-c.done:
		return websocket.ErrCloseSent
	default:
	}

	select {
	case c.out <- b:
		return nil
	default:
		return stream.ErrBackpressure
	}
}

// ReportSessionState sends a state change, satisfying supervisor.Reporter.
//
// A state no connection takes now is kept for the next, and is no error.
func (c *Conn) ReportSessionState(st wire.SessionState) error {
	screen := ""
	if supervisor.State(st.State).Terminal() {
		// A kill and the exit both report one end. The second waits, or its
		// report could pass the screen the first is sending.
		held, _ := c.now().ending.LoadOrStore(st.SessionID, new(sync.Mutex))
		held.(*sync.Mutex).Lock()
		defer held.(*sync.Mutex).Unlock()
		// The screen goes first: the backend forgets a session on hearing it ended.
		if c.lastScreen != nil {
			screen = c.lastScreen(st.SessionID)
		}
	}
	// On one connection, or kept together: the next one sends the screens first.
	send := func(st wire.SessionState) error {
		conn := c.now()
		if screen != "" {
			if err := conn.sendScreen(st.SessionID, screen); err != nil && c.keepScreen != nil {
				c.keepScreen(st.SessionID, screen)
				return err
			}
		}
		return conn.sendUnlessWaiting(st)
	}
	if c.unheard == nil {
		return send(st)
	}
	c.unheard.report(st, send)
	return nil
}

// now is the link's connection now: a launch reports its session's end on the
// one it began on, which a reconnect has since replaced.
func (c *Conn) now() *Conn {
	if c.live != nil && c.closed() {
		if now := c.live(); now != nil {
			return now
		}
	}
	return c
}

// errWaiting is a report kept until the server takes the machine.
var errWaiting = errors.New("link: the server has not taken this machine yet")

// sendUnlessWaiting sends a state, but not that a session runs before the
// server takes the machine: one that holds it drops that, and another would
// count it again once accepted.
func (c *Conn) sendUnlessWaiting(st wire.SessionState) error {
	if c.waiting != nil && c.waiting() && !supervisor.State(st.State).Terminal() {
		return errWaiting
	}
	return c.sendState(st)
}

func (c *Conn) sendState(st wire.SessionState) error {
	return c.Control(wire.Control{Op: wire.OpSessionState, Body: mustJSON(st)})
}

// sendScreen sends the last screen of a session that ended.
func (c *Conn) sendScreen(id uint64, text string) error {
	return c.Control(wire.Control{Op: wire.OpSessionScreen, Body: mustJSON(wire.SessionScreen{SessionID: id, Text: text})})
}

func (c *Conn) closed() bool {
	select {
	case <-c.done:
		return true
	default:
		return false
	}
}

// Control sends a control message.
func (c *Conn) Control(ctl wire.Control) error {
	f, err := wire.ControlFrame(ctl)
	if err != nil {
		return err
	}
	b, err := f.Encode()
	if err != nil {
		return err
	}
	select {
	case <-c.done:
		return websocket.ErrCloseSent
	default:
	}

	// Control messages are low-rate and each one means something — a refused
	// start, a session that ended. They wait rather than being dropped, which
	// is the opposite of the choice made for terminal output, because there is
	// no later frame that supersedes them.
	select {
	case <-c.done:
		return websocket.ErrCloseSent
	case c.out <- b:
		return nil
	case <-time.After(writeWait):
		return errors.New("link: control send timed out")
	}
}

// Close ends the connection. Safe to call more than once.
func (c *Conn) Close() error {
	c.closeOnce.Do(func() {
		close(c.done)
		c.closeErr = c.ws.Close()
	})
	return c.closeErr
}

// write is the single writer.
func (c *Conn) write() {
	ping := time.NewTicker(c.pingEvery)
	defer ping.Stop()
	for {
		select {
		case <-c.done:
			return
		case b := <-c.out:
			if !c.writeFrame(b) {
				return
			}
		case <-ping.C:
			// What was queued goes first, so the pong says that it was read.
			at := time.Now().UnixNano()
			for range len(c.out) {
				if !c.writeFrame(<-c.out) {
					return
				}
			}
			c.pinged.CompareAndSwap(0, at)
			// The keepalive is what turns a machine that has been unplugged
			// into a connection that eventually fails, rather than one that
			// stays open forever on both sides.
			_ = c.ws.SetWriteDeadline(time.Now().Add(writeWait))
			if err := c.ws.WriteMessage(websocket.PingMessage, []byte(keepalive)); err != nil {
				_ = c.Close()
				return
			}
		}
	}
}

func (c *Conn) writeFrame(b []byte) bool {
	_ = c.ws.SetWriteDeadline(time.Now().Add(writeWait))
	if err := c.ws.WriteMessage(websocket.BinaryMessage, b); err != nil {
		_ = c.Close()
		return false
	}
	return true
}

func mustJSON(v any) json.RawMessage {
	b, err := json.Marshal(v)
	if err != nil {
		// Every value marshalled here is a struct of scalars defined in wire.
		// There is no input that makes this fail.
		return json.RawMessage(`{}`)
	}
	return b
}
