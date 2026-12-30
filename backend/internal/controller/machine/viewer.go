// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package machine

import (
	"context"
	"errors"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"github.com/agentrq/agentrq/backend/audit"
	"github.com/agentrq/agentrq/backend/internal/service/auth"
	"github.com/agentrq/agentrq/backend/internal/service/authz"
	"github.com/agentrq/agentrq/backend/internal/service/recovery"
	"github.com/gorilla/websocket"
	"github.com/mustafaturan/monoflake"
	"github.com/rs/zerolog/log"

	"github.com/agentrq/agentrq/daemon/wire"
)

// Attachment is what an authorised attach resolves to.
type Attachment struct {
	// MachineID is the machine holding the session, and InstanceID the
	// backend process that machine's socket is on.
	MachineID  int64
	InstanceID string
	// PersonID is who is attaching, for the audit record and the sign-out
	// watch, and AccountID the account whose session it is, for the count.
	// Neither is shown to the other viewers: they see ViewerName.
	PersonID  int64
	AccountID int64
	// WorkspaceID is what the session is working in, carried so the attach can
	// be counted against it. Zero is tolerable and means "not attributed",
	// never "do not serve".
	WorkspaceID int64
	// ViewerName is the display name the other viewers see.
	ViewerName string
	// Watch is what this attach is watched by while it is open; nil without
	// an add-on that decides what a person may do.
	Watch Watch
}

// Watch answers a channel that closes when also does, or once the person may
// no longer watch this terminal, until ctx ends.
type Watch func(ctx context.Context, also <-chan struct{}) <-chan struct{}

// SessionLookup resolves a session to its machine, for the caller who owns the
// database. Narrow so this package stays testable without one.
type SessionLookup interface {
	// LookupSession authorises the request and describes the attach. An error
	// means the caller may not see this session — the reason is the caller's
	// to decide, not this package's to leak.
	LookupSession(r *http.Request, sessionID uint64) (Attachment, error)
}

// viewerConn adapts a browser's WebSocket to [Viewer].
//
// Same write mutex as the daemon side, for the same reason: gorilla permits
// one concurrent writer, and this socket is written by the relay and the
// keepalive at once.
type viewerConn struct {
	ws   *websocket.Conn
	name string
	// personID is who is watching, and accountID whose terminal it is.
	personID, accountID int64

	out    chan []byte
	queued atomic.Int64

	// mu orders the writes. Closing does not take it: a write to a browser
	// that stopped reading holds it until its deadline.
	mu     sync.Mutex
	closed atomic.Bool
}

// Name is what the other viewers of this session are shown.
func (c *viewerConn) Name() string { return c.name }

func (c *viewerConn) heldBy(id int64) bool { return id == c.personID || id == c.accountID }

func (c *viewerConn) Send(f wire.Frame) error {
	b, err := f.Encode()
	if err != nil {
		return err
	}
	if c.closed.Load() {
		return websocket.ErrCloseSent
	}
	size := int64(len(b))
	if c.queued.Add(size) <= 2*maxFrame {
		select {
		case c.out <- b:
			return nil
		default:
		}
	}
	c.queued.Add(-size)
	_ = c.Close() // also on presence, where the relay ignores send errors
	return errViewerSlow
}

// Far behind is measured in bytes. The count is only a backstop: a busy
// terminal sends small frames some forty times a second, and a phone that
// stalls for a few seconds, or a daemon's backlog, must not be cut off for it.
const viewerQueueSize = 1024

const errViewerSlow err = "machine: terminal viewer fell behind"

// A stalled browser must never hold up the daemon or a presence announcement.
func (c *viewerConn) writeLoop(done <-chan struct{}) {
	defer recovery.Log("[terminal] writing to a viewer")
	defer c.Close()
	for {
		select {
		case <-done:
			return
		case b := <-c.out:
			c.queued.Add(-int64(len(b)))
			if err := c.write(b); err != nil {
				return
			}
		}
	}
}

func (c *viewerConn) write(b []byte) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	_ = c.ws.SetWriteDeadline(time.Now().Add(writeWait))
	return c.ws.WriteMessage(websocket.BinaryMessage, b)
}

func (c *viewerConn) Close() error {
	if c.closed.Swap(true) {
		return nil
	}
	return c.ws.Close()
}

// ViewerHandler serves a browser watching a session's terminal.
type ViewerHandler struct {
	Relay  *Relay
	Lookup SessionLookup
	// SessionID pulls the session out of the request path.
	SessionID func(*http.Request) uint64
	// OnAttach and OnDetach report a viewer arriving and leaving, for whoever
	// wants to count it.
	//
	// Function fields rather than an interface, and optional: this package
	// copies bytes between two sockets and owns no database and no bus, which
	// is exactly what lets it be tested without either. Nil means nobody is
	// counting, which is what every test here does.
	OnAttach func(r *http.Request, sessionID uint64, at Attachment)
	OnDetach func(r *http.Request, sessionID uint64, at Attachment)
	// KeptOut closes its channel once a person with a terminal open may no
	// longer be here, which closes the terminal. Optional too.
	KeptOut func(ctx context.Context, personID, accountID int64) <-chan struct{}
	// Shut is also, closed too once the account whose session it is closes.
	// Optional too.
	Shut func(ctx context.Context, accountID int64, also <-chan struct{}) <-chan struct{}
}

// ServeHTTP attaches a browser to a session.
func (h *ViewerHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	sessionID := h.SessionID(r)
	if sessionID == 0 {
		http.Error(w, "invalid session", http.StatusUnprocessableEntity)
		return
	}

	at, err := h.Lookup.LookupSession(r, sessionID)
	switch {
	case errors.Is(err, authz.ErrUnavailable):
		log.Error().Err(err).Msg("[viewer] the add-on that decides what a person may do did not answer")
		http.Error(w, authz.ErrUnavailable.Error(), http.StatusServiceUnavailable)
		return
	case errors.Is(err, auth.ErrUnavailable):
		log.Error().Err(err).Msg("[viewer] the add-on that signs people in did not answer")
		http.Error(w, auth.ErrUnavailable.Error(), http.StatusServiceUnavailable)
		return
	case auth.AccountRefused(err) != "", errors.Is(err, auth.ErrPageAccount):
		status := http.StatusForbidden
		if errors.Is(err, auth.ErrPageAccount) {
			status = http.StatusConflict
		}
		w.Header().Set(auth.RefusalHeader, err.Error())
		http.Error(w, err.Error(), status)
		return
	case err != nil: // or authz.ErrForbidden, which must not stand out
		// One that is not there and one the add-on refuses are answered here.
		http.Error(w, "not found", http.StatusNotFound)
		return
	}

	// Refused with a reason rather than opening a socket that will never carry
	// anything. A terminal panel that connects and then shows nothing is the
	// worst version of this failure, because it looks like the agent is quiet.
	if _, regErr := h.Relay.registry.Get(at.MachineID); regErr != nil {
		log.Info().
			Int64("machine_id", at.MachineID).
			Str("held_by", at.InstanceID).
			Str("this_instance", h.Relay.registry.InstanceID()).
			Msg("[viewer] attach for a machine this instance does not hold")
		http.Error(w, "that machine is connected to another server instance", http.StatusConflict)
		return
	}

	ctx, cancel := context.WithCancel(context.WithoutCancel(r.Context()))
	defer cancel()
	// Asked again before anything is attached: the lookup may have taken long.
	if h.Shut != nil {
		select {
		case <-h.Shut(ctx, at.AccountID, nil):
			http.Error(w, "the account is closed", http.StatusForbidden)
			return
		default:
		}
	}

	if !h.Relay.reserve(at.PersonID, sessionID) {
		http.Error(w, "too many terminal viewers", http.StatusTooManyRequests)
		return
	}
	defer h.Relay.release(at.PersonID, sessionID)

	ws, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	conn := &viewerConn{
		ws: ws, out: make(chan []byte, viewerQueueSize),
		name: at.ViewerName, personID: at.PersonID, accountID: at.AccountID,
	}

	// Written from before the attach: output starts to queue with it.
	done := make(chan struct{})
	defer close(done)
	go conn.writeLoop(done)

	if err := h.Relay.Attach(sessionID, at.MachineID, conn); err != nil {
		_ = conn.Close()
		return
	}

	// Deferred before anything that can panic, as a refused id does: the
	// relay must not keep a viewer whose handler is gone.
	reported := false
	defer func() {
		h.Relay.Detach(sessionID, conn)
		_ = conn.Close()
		if !reported {
			return
		}
		audit.RequestSuccess(r, audit.MachineTerminalDetach, audit.ActorUser, audit.RequestSourceAPI).
			Str("user_id", monoflake.ID(at.PersonID).String()).
			Str("account_id", monoflake.ID(at.AccountID).String()).
			Uint64("session_id", sessionID).
			Str("machine_id", monoflake.ID(at.MachineID).String()).
			Msg("terminal detached")
		// Counted in the same defer as the audit line, so the two cannot
		// disagree about whether somebody left: every way out of this handler
		// after the attach runs both or neither.
		if h.OnDetach != nil {
			h.OnDetach(r, sessionID, at)
		}
	}()

	// The audit record is the attach, and only the attach.
	//
	// Keystrokes are what somebody types into a shell: credentials, tokens,
	// the contents of files. Recording them would build the most sensitive log
	// in the system to answer a question nobody asked. That a person opened
	// this session, and when they left, is the fact worth keeping.
	audit.RequestSuccess(r, audit.MachineTerminalAttach, audit.ActorUser, audit.RequestSourceAPI).
		Str("user_id", monoflake.ID(at.PersonID).String()).
		Str("account_id", monoflake.ID(at.AccountID).String()).
		Uint64("session_id", sessionID).
		Str("machine_id", monoflake.ID(at.MachineID).String()).
		Msg("terminal attached")
	reported = true
	if h.OnAttach != nil {
		h.OnAttach(r, sessionID, at)
	}

	ws.SetReadLimit(maxFrame)
	_ = ws.SetReadDeadline(time.Now().Add(pongWait))
	ws.SetPongHandler(func(string) error {
		_ = ws.SetReadDeadline(time.Now().Add(pongWait))
		return nil
	})

	var keptOut <-chan struct{}
	if h.KeptOut != nil {
		keptOut = h.KeptOut(ctx, at.PersonID, at.AccountID)
	}
	if h.Shut != nil {
		keptOut = h.Shut(ctx, at.AccountID, keptOut)
	}
	if at.Watch != nil {
		keptOut = at.Watch(ctx, keptOut)
	}
	go h.ping(done, keptOut, conn, ws)

	for {
		typ, data, err := ws.ReadMessage()
		if err != nil {
			return
		}
		if typ != websocket.BinaryMessage {
			return
		}
		// Decoded with the session check relaxed, because this is the side
		// that decides the session: a browser holds base62 ids and cannot name
		// one on the wire, and whatever it sent would be overwritten in the
		// next line anyway.
		f, err := wire.DecodeFromViewer(data)
		if err != nil {
			return
		}
		// The session a viewer may drive is the one it attached to, whatever
		// the frame claims. Without this, an attached browser could type into
		// any session on that machine by changing a number.
		f.SessionID = sessionID
		if err := h.Relay.FromViewer(sessionID, conn, f); err != nil {
			return
		}
	}
}

// writePing writes one ping, false once the connection is closed or gone.
func (c *viewerConn) writePing(ws *websocket.Conn) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed.Load() {
		return false
	}
	_ = ws.SetWriteDeadline(time.Now().Add(writeWait))
	return ws.WriteMessage(websocket.PingMessage, nil) == nil
}

func (h *ViewerHandler) ping(done, keptOut <-chan struct{}, conn *viewerConn, ws *websocket.Conn) {
	// Closed: nothing else would end it once its right to watch is taken.
	defer recovery.Log("[terminal] keeping a viewer", func() { _ = ws.Close() })
	t := time.NewTicker(pingPeriod)
	defer t.Stop()
	for {
		select {
		case <-done:
			return
		case <-keptOut:
			_ = conn.Close() // ends the read loop
			return
		case <-t.C:
			if !conn.writePing(ws) {
				return
			}
		}
	}
}
