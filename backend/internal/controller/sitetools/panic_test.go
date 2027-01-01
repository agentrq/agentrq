// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package sitetools

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/agentrq/agentrq/backend/internal/service/recovery/recoverytest"
)

// Each of these panics, having nothing to work with: without its recover the
// test binary ends.
func TestAPanicKeepingOrRecheckingASocketClosesIt(t *testing.T) {
	ws := liveSocket(t)
	recoverytest.Want(t, "[sitetools] keeping a socket", func() {
		keepalive(context.Background(), nil, &wsConn{ws: ws}, -time.Second)
	})
	wantClosed(t, ws)

	ws = liveSocket(t)
	recoverytest.Want(t, "[sitetools] rechecking a socket", func() {
		(&socket{conn: &wsConn{ws: ws}}).recheck(context.Background())
	})
	wantClosed(t, ws)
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
