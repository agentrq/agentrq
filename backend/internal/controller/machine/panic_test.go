// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package machine

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/gorilla/websocket"

	"github.com/agentrq/agentrq/backend/internal/service/recovery"

	"github.com/agentrq/agentrq/backend/internal/service/recovery/recoverytest"
)

// Each of these panics, having nothing to work with: without its recover the
// test binary ends.
func TestAPanicInALookupIsAnError(t *testing.T) {
	recoverytest.Want(t, "machine: a lookup", func() {
		if _, _, err := guardedFetch(context.Background(), nil); !errors.Is(err, recovery.ErrPanicked) {
			t.Errorf("guardedFetch = %v", err)
		}
	})
}

// A connection nothing pings any more is closed, and is made again.
func TestAPanicPingingClosesTheConnection(t *testing.T) {
	ws := liveSocket(t)
	var none context.Context // what there is to panic on
	recoverytest.Want(t, "[machine] pinging a machine", func() { (&Handler{}).ping(none, nil, ws) })
	wantClosed(t, ws)

	ws = liveSocket(t)
	keptOut := make(chan struct{})
	close(keptOut)
	recoverytest.Want(t, "[terminal] keeping a viewer", func() { (&ViewerHandler{}).ping(nil, keptOut, nil, ws) })
	wantClosed(t, ws)
}

func TestAPanicDroppingAConnectionIsRecovered(t *testing.T) {
	r := NewRegistry("a")
	r.conns[1] = nil
	recoverytest.Want(t, "[machine] dropping a connection", func() { StopAll(r, nil, []int64{1}) })
}

// The ping's write, now one helper with its lock: sent while the connection
// is open, and ends the pinging once it is closed.
func TestPingingEndsWithTheConnection(t *testing.T) {
	open, shut := liveSocket(t), liveSocket(t)
	if !(&wsConn{}).writePing(open) || !(&viewerConn{}).writePing(open) {
		t.Error("a ping on an open connection was not sent")
	}
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 3*pingPeriod)
		defer cancel()
		(&Handler{}).ping(ctx, &wsConn{closed: true}, shut)
		closed := &viewerConn{}
		closed.closed.Store(true)
		(&ViewerHandler{}).ping(ctx.Done(), nil, closed, shut)
		if err := ctx.Err(); err != nil {
			t.Errorf("still pinging a closed connection: %v", err)
		}
	})
}

// liveSocket is a client's end of an open WebSocket.
func liveSocket(t *testing.T) *websocket.Conn {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if c, err := (&websocket.Upgrader{}).Upgrade(w, r, nil); err == nil {
			defer c.Close()
			_, _, _ = c.ReadMessage()
		}
	}))
	t.Cleanup(srv.Close)
	ws, rs, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	rs.Body.Close()
	t.Cleanup(func() { _ = ws.Close() })
	return ws
}

// wantClosed requires ws to have been closed on this side.
func wantClosed(t *testing.T, ws *websocket.Conn) {
	t.Helper()
	if err := ws.WriteMessage(websocket.TextMessage, nil); err == nil {
		t.Error("the connection was left open")
	}
}
