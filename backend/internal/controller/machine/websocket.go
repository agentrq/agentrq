// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package machine

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	"github.com/mustafaturan/monoflake"
	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"

	"github.com/agentrq/agentrq/backend/audit"
	"github.com/agentrq/agentrq/backend/internal/service/clusterauth"
	"github.com/agentrq/agentrq/backend/internal/service/recovery"
	"github.com/agentrq/agentrq/daemon/wire"
)

const errSocketClosed err = "machine: socket closed"

// wsConn adapts a WebSocket to [Conn].
//
// The write mutex is not optional: gorilla permits one concurrent writer, and
// this socket is written to by the relay delivering terminal input, by control
// messages, and by the keepalive ticker. Without it those interleave and
// corrupt a frame — which surfaces as a terminal that garbles under load, far
// from the code that caused it.
type wsConn struct {
	ws *websocket.Conn

	mu     sync.Mutex
	closed bool
}

func (c *wsConn) Send(f wire.Frame) error {
	b, err := f.Encode()
	if err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return errSocketClosed
	}
	_ = c.ws.SetWriteDeadline(time.Now().Add(writeWait))
	return c.ws.WriteMessage(websocket.BinaryMessage, b)
}

func (c *wsConn) Close() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return nil
	}
	c.closed = true
	return c.ws.Close()
}

const (
	// writeWait bounds a single write. A daemon on a bad connection must not
	// hold a goroutine forever.
	writeWait = 10 * time.Second
	// tellWait is how long a machine whose account is served elsewhere has to
	// say hello, hear its account and go.
	tellWait = 10 * time.Second
	// pongWait is how long to wait for a daemon to answer a ping before the
	// connection is considered dead.
	pongWait = 2 * HeartbeatInterval
	// pingPeriod must be shorter than pongWait, or the connection is declared
	// dead between pings that were never sent.
	pingPeriod = pongWait * 9 / 10
	// maxFrame bounds an inbound message, matching the protocol's own cap so
	// a peer cannot make the server allocate on demand.
	maxFrame = wire.HeaderSize + wire.MaxPayload
)

// Handler serves the daemon's WebSocket endpoint.
type Handler struct {
	Registry *Registry
	Auth     Authenticator
	// DecodeID turns a base62 id header into its numeric form, for the header
	// cross-check. Injected so this package does not depend on the id scheme.
	DecodeID func(string) int64
	// Stamped is the account the cluster proxy brought the connect here for,
	// and false for one that no trusted proxy stamped. Optional.
	Stamped func(*http.Request) (int64, bool)
	// Serves reports whether this server is the one that serves the account's
	// pages. Asked only of a connect Stamped knows; needed with it.
	Serves func(userID int64) bool
	// OnFrame handles a frame from the daemon. Returning an error ends the
	// connection.
	OnFrame func(ctx context.Context, s *Session, f wire.Frame) error
	// Gone is told that a machine's connection here ended with none replacing
	// it. Optional.
	Gone func(machineID int64)
}

// upgrader accepts the connection.
//
// CheckOrigin always allows, and that is correct here rather than lax: this
// endpoint authenticates with a bearer token, not a cookie, so it is not
// reachable by a browser acting on someone's behalf. Origin checks exist to
// stop a page using ambient credentials; there are none to use.
var upgrader = websocket.Upgrader{
	ReadBufferSize:  4096,
	WriteBufferSize: 4096,
	CheckOrigin:     func(*http.Request) bool { return true },
}

// ServeHTTP authenticates a daemon and runs its connection.
func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	token, err := BearerToken(r.Header.Get("Authorization"))
	if err != nil {
		refuseConnect(r, "token_missing").Msg("machine connection refused")
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}

	id, err := h.Auth.AuthenticateMachine(r.Context(), token)
	if err != nil {
		if errors.Is(err, ErrMachineDisabled) {
			refuseConnect(r, "machine_disabled").Msg("machine connection refused")
			// Said out loud, because it is the kill switch and the person who
			// turned it off is probably watching. An unknown token gets no
			// such explanation.
			http.Error(w, "machine disabled", http.StatusForbidden)
			return
		}
		if !errors.Is(err, ErrUnknownToken) {
			refuseConnect(r, "not_checked").Err(err).Msg("machine connection refused")
			http.Error(w, "try again", http.StatusServiceUnavailable)
			return
		}
		refuseConnect(r, "token_unknown").Msg("machine connection refused")
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}

	// The headers are routing and correlation; the token decided who this is.
	// A mismatch has no legitimate cause, so it is refused and logged rather
	// than ignored.
	if err := CheckIdentityHeaders(id,
		r.Header.Get("X-AgentRQ-Machine-Id"),
		r.Header.Get("X-AgentRQ-User-Id"),
		h.DecodeID,
	); err != nil {
		log.Warn().
			Int64("machine_id", id.MachineID).
			Str("claimed_machine", r.Header.Get("X-AgentRQ-Machine-Id")).
			Str("claimed_user", r.Header.Get("X-AgentRQ-User-Id")).
			Msg("[machine] identity headers contradict the token")
		connectLine(refuseConnect(r, "identity_mismatch"), id).Msg("machine connection refused")
		http.Error(w, "identity mismatch", http.StatusForbidden)
		return
	}

	if named := r.Header.Get("X-AgentRQ-User-Id"); named != "" {
		id.NamesFormer = h.DecodeID(named) != id.UserID
	}

	// Its account moved, and agentrqd names the one it left: this server serves
	// that one, and the machine's pages may be another's. A proxy that can bring
	// it there is told where. Behind any other it is told itself, and stays only
	// if its pages are here: they would show it online, and could not use it.
	elsewhere := false
	if h.Stamped != nil {
		if stamped, ok := h.Stamped(r); ok && stamped != id.UserID {
			if r.Header.Get(clusterauth.HeaderFollowsMoves) == "1" {
				connectLine(refuseConnect(r, "account_moved"), id).Msg("machine connection sent on")
				w.Header().Set(clusterauth.HeaderMovedTo, strconv.FormatInt(id.UserID, 10))
				http.Error(w, "account moved", http.StatusMisdirectedRequest)
				return
			}
			elsewhere = !h.Serves(id.UserID)
		}
	}

	// This server says when it takes a machine, so a daemon can wait to hear it.
	ws, err := upgrader.Upgrade(w, r, http.Header{wire.AcceptsHeader: {"1"}})
	if err != nil {
		// Upgrade has already written its own response.
		return
	}
	if elsewhere {
		connectLine(refuseConnect(r, "account_elsewhere"), id).Msg("machine connection told its account and closed")
		tellAccount(&wsConn{ws: ws}, id)
		return
	}

	// The peer's address, or what a trusted proxy said it is (clientip).
	if id.From, _, err = net.SplitHostPort(r.RemoteAddr); err != nil {
		id.From = r.RemoteAddr
	}

	conn := &wsConn{ws: ws}
	session, err := NewSession(r.Context(), h.Registry, h.Auth, id, conn)
	if err != nil {
		_ = conn.Close()
		return
	}
	session.gone = h.Gone

	connectLine(audit.RequestSuccess(r, audit.MachineConnect, audit.ActorMachine, audit.RequestSourceAPI), id).Msg("machine connected")
	h.run(session, ws, conn)
	connectLine(audit.RequestSuccess(r, audit.MachineDisconnect, audit.ActorMachine, audit.RequestSourceAPI), id).Msg("machine disconnected")
}

// tellAccount tells a machine the account it is in now and ends the connection,
// which was never the machine's: nothing shows it online. An agentrqd too old to
// keep the account tries again, and waits longer each time, as no ping of its
// was answered and it is not told the server is going away.
func tellAccount(conn *wsConn, id Identity) {
	defer func() { _ = conn.Close() }()
	ws := conn.ws
	ws.SetReadLimit(maxFrame)
	_ = ws.SetReadDeadline(time.Now().Add(tellWait))
	for {
		typ, data, err := ws.ReadMessage()
		// It has closed its end, or did not in time.
		if err != nil {
			return
		}
		hello, ok := helloIn(typ, data)
		if !ok {
			continue
		}
		// A write that fails is seen by the next read.
		if slices.Contains(hello.Capabilities, wire.CapabilityAccountMoved) {
			_ = conn.Send(AccountMovedFrame(monoflake.ID(id.UserID).String()))
			continue
		}
		_ = ws.SetWriteDeadline(time.Now().Add(writeWait))
		_ = ws.WriteMessage(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.CloseTryAgainLater, "account moved"))
	}
}

// helloIn is the hello a message carries, and false for any other message.
func helloIn(typ int, data []byte) (hello wire.Hello, ok bool) {
	if typ != websocket.BinaryMessage {
		return hello, false
	}
	f, err := wire.Decode(data)
	if err != nil {
		return hello, false
	}
	c, err := wire.ParseControl(f)
	if err != nil || c.Op != wire.OpHello {
		return hello, false
	}
	return hello, json.Unmarshal(c.Body, &hello) == nil
}

// refuseConnect starts the line of a refused agentrqd connection. reason is a
// fixed code; the token is never logged.
func refuseConnect(r *http.Request, reason string) *zerolog.Event {
	return audit.RequestFailure(r, audit.MachineConnect, audit.ActorMachine, audit.RequestSourceAPI, reason)
}

// connectLine names the machine the token belongs to, and its account.
func connectLine(e *zerolog.Event, id Identity) *zerolog.Event {
	return e.Str("user_id", monoflake.ID(id.UserID).String()).Str("machine_id", monoflake.ID(id.MachineID).String())
}

// run drives one connection until it ends.
func (h *Handler) run(s *Session, ws *websocket.Conn, conn *wsConn) {
	// A context of its own: the request's is cancelled the moment ServeHTTP
	// returns, and this connection outlives that by design.
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	defer func() {
		if err := s.Close(ctx); err != nil {
			log.Debug().Err(err).Int64("machine_id", s.Identity.MachineID).Msg("[machine] close")
		}
	}()

	ws.SetReadLimit(maxFrame)
	_ = ws.SetReadDeadline(time.Now().Add(pongWait))
	ws.SetPongHandler(func(string) error {
		// Every pong is evidence the daemon is alive, so it extends the
		// deadline and counts as a heartbeat. A machine sending nothing but
		// pongs is still online.
		_ = ws.SetReadDeadline(time.Now().Add(pongWait))
		err := s.Heartbeat(ctx)
		// Ends the read here: a frame may be buffered behind the pong.
		if Revoked(err) {
			return err
		}
		if err != nil {
			log.Debug().Err(err).Msg("[machine] heartbeat")
		}
		return nil
	})

	go h.ping(ctx, conn, ws)

	for {
		typ, data, err := ws.ReadMessage()
		if err != nil || !s.registry.current(s.Identity.MachineID, s.conn) {
			return
		}
		if typ != websocket.BinaryMessage {
			// The protocol is binary. A text frame is a client that has
			// misunderstood it, and continuing would mean guessing.
			return
		}

		f, err := wire.Decode(data)
		if err != nil {
			log.Warn().Err(err).Int64("machine_id", s.Identity.MachineID).Msg("[machine] undecodable frame")
			return
		}
		if h.OnFrame == nil {
			continue
		}
		if err := h.OnFrame(ctx, s, f); err != nil {
			log.Warn().Err(err).Int64("machine_id", s.Identity.MachineID).Msg("[machine] frame rejected")
			return
		}
	}
}

// writePing writes one ping, false once the connection is closed or gone.
func (c *wsConn) writePing(ws *websocket.Conn) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return false
	}
	_ = ws.SetWriteDeadline(time.Now().Add(writeWait))
	return ws.WriteMessage(websocket.PingMessage, nil) == nil
}

// Ping asks the daemon to answer now.
func (c *wsConn) Ping() { c.writePing(c.ws) }

// ping keeps the connection warm and notices a daemon that has gone silent.
//
// A TCP connection to a machine that has been unplugged stays open on this
// side indefinitely; the ping is what turns that into a read deadline that
// eventually fires.
func (h *Handler) ping(ctx context.Context, conn *wsConn, ws *websocket.Conn) {
	// Closed, so the daemon connects again rather than going unpinged.
	defer recovery.Log("[machine] pinging a machine", func() { _ = ws.Close() })
	t := time.NewTicker(pingPeriod)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if !conn.writePing(ws) {
				return
			}
		}
	}
}
