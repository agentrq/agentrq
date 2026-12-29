// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package acpv1

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/gorilla/websocket"
	zlog "github.com/rs/zerolog/log"

	"github.com/agentrq/agentrq/backend/internal/service/recovery"
)

// upgrader accepts the bridge. CheckOrigin allows every origin, and that is
// correct here rather than lax: the endpoint authenticates with a bearer token,
// never a cookie, so no page can use it on somebody's behalf.
var upgrader = websocket.Upgrader{
	ReadBufferSize:  32 << 10,
	WriteBufferSize: 32 << 10,
	Subprotocols:    []string{takeoverSubprotocol, bridgeSubprotocol},
	CheckOrigin:     func(*http.Request) bool { return true },
}

// Handler serves GET /api/acp/v1, on the stdlib mux (Fiber cannot hijack the
// connection) and never also as a Fiber route.
type Handler struct {
	Hub       *Hub
	Auth      TokenAuth
	NewEngine func(c *connection) engine // sets OnFrame, OnControl and OnState
}

// resumeHeader is "<connection id>:<ACP frames the bridge received>". The id is
// what rand.Text mints; the count stops short of overflowing an int.
var resumeHeader = regexp.MustCompile(`^([A-Z2-7]{26}):([0-9]{1,18})$`)

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	// Auth before the upgrade check, on purpose: the bridge's plain-GET
	// preflight then learns everything (401/403, or 426 = go ahead)
	// before opening a socket, whose failed upgrade it cannot read.
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok || token == "" {
		w.Header().Set("WWW-Authenticate", `Bearer realm="agentrq"`)
		http.Error(w, "a workspace access token is required", http.StatusUnauthorized)
		return
	}
	workspaceID, userID, err := h.Auth.WorkspaceForToken(r.Context(), token)
	switch {
	case errors.Is(err, ErrForbidden):
		http.Error(w, "no access to this workspace", http.StatusForbidden)
		return
	case errors.Is(err, ErrArchived):
		http.Error(w, "workspace is archived", http.StatusForbidden)
		return
	case errors.Is(err, ErrOtherRegion):
		http.Error(w, err.Error(), http.StatusForbidden)
		return
	case errors.Is(err, ErrUnavailable):
		zlog.Warn().Err(err).Msg("acp v1: could not check a token")
		http.Error(w, ErrUnavailable.Error(), http.StatusServiceUnavailable)
		return
	case err != nil:
		w.Header().Set("WWW-Authenticate", `Bearer realm="agentrq"`)
		http.Error(w, "not a workspace access token", http.StatusUnauthorized)
		return
	}
	token = strings.Clone(token) // the connection keeps it past the request
	if !websocket.IsWebSocketUpgrade(r) {
		w.Header().Set("Upgrade", "websocket")
		http.Error(w, "this endpoint only speaks WebSocket", http.StatusUpgradeRequired)
		return
	}
	if !slices.ContainsFunc(websocket.Subprotocols(r), func(p string) bool { return p == bridgeSubprotocol || p == takeoverSubprotocol }) {
		http.Error(w, "the bridge must offer the "+bridgeSubprotocol+" subprotocol", http.StatusBadRequest)
		return
	}
	meta, err := parseMeta(r.Header)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	if a, ok := h.Auth.(endsWhenGone); ok {
		if meta.member, ok = a.Member(token); !ok {
			http.Error(w, "not a workspace access token", http.StatusUnauthorized)
			return
		}
	}

	// A resume that names a connection we hold skips the limits: it is not a
	// new connection. Anything else is a fresh one, never an error (§14.3).
	var resumeFrom, fresh *connection
	var peerReceived int
	if m := resumeHeader.FindStringSubmatch(r.Header.Get("X-AgentRQ-Resume")); m != nil {
		if c, ok := h.Hub.lookup(m[1], workspaceID, userID, meta.member); ok {
			peerReceived, _ = strconv.Atoi(m[2])
			resumeFrom = c
		}
	}
	if resumeFrom == nil {
		if fresh, err = h.Hub.admit(workspaceID, userID, token, meta); err != nil {
			http.Error(w, err.Error(), http.StatusTooManyRequests)
			return
		}
	}

	ws, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		if fresh != nil {
			fresh.End(err)
		}
		return // Upgrade has answered already
	}

	if resumeFrom != nil {
		if err := resumeFrom.attach(ws, int64(peerReceived), true); err == nil {
			return
		}
		// Too much was missed, or it ended meanwhile: the old connection is
		// over, and the bridge starts its agent again on a fresh one.
		resumeFrom.End(errReplaced)
		fresh = h.Hub.replace(resumeFrom, token, meta)
	}
	fresh.takesOver = ws.Subprotocol() == takeoverSubprotocol
	h.start(fresh, ws)
}

// start runs a fresh connection's engine. The engine factory runs before the
// first frame can arrive, so its callbacks miss nothing.
func (h *Handler) start(c *connection, ws *websocket.Conn) {
	e := h.NewEngine(c)
	_ = c.attach(ws, 0, false) // cannot fail: nothing was sent and nothing ended it
	h.watch(c)
	stopped := c.engineRunning()
	go func() {
		defer close(stopped)
		defer recovery.Log("acp: running a connection", c.fail)
		err := e.run(context.Background(), c)
		zlog.Info().Str("connection", c.ID()).Int64("workspace_id", c.WorkspaceID()).Err(err).Msg("acp v1: connection ended")
		c.End(err)
	}()
}

// endsWhenGone is an Authenticator whose tokens can stop holding while their
// connection is open: Gone closes its channel then, and is nil for one that
// cannot. Member is who a token it accepted was made for, empty for the
// account's own, and false when it cannot be read.
type endsWhenGone interface {
	Member(token string) (string, bool)
	Gone(ctx context.Context, token string) <-chan struct{}
}

// watch ends c once its token no longer holds.
func (h *Handler) watch(c *connection) {
	a, ok := h.Auth.(endsWhenGone)
	if !ok {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	gone := a.Gone(ctx, c.token)
	if gone == nil {
		cancel()
		return
	}
	// The account's own agent is started again with a new token: only a
	// member's is gone for good.
	why := errAccessEnded
	if c.meta.member == "" {
		why = errTokenRetired
	}
	go func() {
		defer cancel()
		// Ended: a connection nothing asks about is not left open.
		defer recovery.Log("acp: watching a connection's token", func() { c.End(why) })
		select {
		case <-gone:
			c.endWith(websocket.ClosePolicyViolation, why.Error(), why)
		case <-c.Done():
		}
	}()
}

// errAccessEnded ends a connection whose member was removed, and
// errTokenRetired one whose token was ended when somebody left the account.
const (
	errAccessEnded  err = "access to this account has ended"
	errTokenRetired err = "somebody left this account: the agent's token was ended"
)

// errHeaderTooLong follows the name of a header longer than parseMeta keeps.
const errHeaderTooLong err = "is too long"

// parseMeta reads the bridge's transport headers (spec §5.1). Every value is
// cloned: header strings must not outlive the request they came in.
func parseMeta(h http.Header) (bridgeMeta, error) {
	m := bridgeMeta{PermissionTimeout: -1}
	for _, f := range []struct {
		name string
		max  int
		to   *string
	}{
		{"X-AgentRQ-Bridge-Version", 32, &m.BridgeVersion},
		{"X-AgentRQ-Agent", 128, &m.Agent},
		{"X-AgentRQ-Agent-Model", 128, &m.Model},
		{"X-AgentRQ-Agent-Effort", 64, &m.Effort},
		{"X-AgentRQ-Agent-Mode", 64, &m.Mode},
		{"X-AgentRQ-Auth-Method", 128, &m.AuthMethod},
		{"X-AgentRQ-Platform", 64, &m.Platform},
	} {
		v := strings.TrimSpace(h.Get(f.name))
		if len(v) > f.max {
			return m, fmt.Errorf("%s %w", f.name, errHeaderTooLong)
		}
		*f.to = strings.Clone(v)
	}
	if n, err := strconv.Atoi(h.Get("X-AgentRQ-Permission-Timeout")); err == nil && n >= 0 && n <= 24*60 {
		m.PermissionTimeout = time.Duration(n) * time.Minute
	}
	m.session, _ = strconv.ParseInt(h.Get("X-AgentRQ-Machine-Session"), 10, 64)
	return m, nil
}
