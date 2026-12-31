// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package machine

import (
	"testing"
	"time"
)

// A deleted person or account loses the terminals open here, and nobody else
// does.
func TestCloseAccountClosesAnOpenTerminal(t *testing.T) {
	const sessionID = 7
	for _, deleted := range []int64{3, 4} {
		srv, relay, _ := viewerServerFor(t, sessionID, 4)
		ws := dialViewer(t, srv)
		waitFor(t, func() bool { return relay.Viewers(sessionID) == 1 }, "the viewer never attached")

		relay.CloseAccount(5)
		time.Sleep(20 * time.Millisecond)
		if relay.Viewers(sessionID) != 1 {
			t.Fatal("another account's deletion closed the terminal")
		}

		relay.CloseAccount(deleted)
		waitFor(t, func() bool { return relay.Viewers(sessionID) == 0 }, "the terminal stayed attached")
		_ = ws.SetReadDeadline(time.Now().Add(5 * time.Second))
		var err error
		for err == nil {
			_, _, err = ws.ReadMessage()
		}
		if ne, ok := err.(interface{ Timeout() bool }); ok && ne.Timeout() {
			t.Error("the terminal stayed open")
		}
	}
}

// One that passed its lookup just before the deletion is not attached.
func TestNoAttachAfterCloseAccount(t *testing.T) {
	const sessionID = 7
	srv, relay, _ := viewerServer(t, sessionID)
	relay.CloseAccount(3)
	ws := dialViewer(t, srv)
	_ = ws.SetReadDeadline(time.Now().Add(5 * time.Second))
	_, _, err := ws.ReadMessage()
	if ne, ok := err.(interface{ Timeout() bool }); err == nil || ok && ne.Timeout() {
		t.Errorf("the terminal stayed open: %v", err)
	}
	if n := relay.Viewers(sessionID); n != 0 {
		t.Errorf("%d viewers attached", n)
	}
}

// One that stays may open its terminals again.
func TestCloseOpenLeavesNoMark(t *testing.T) {
	const sessionID = 7
	srv, relay, _ := viewerServer(t, sessionID)
	dialViewer(t, srv)
	waitFor(t, func() bool { return relay.Viewers(sessionID) == 1 }, "the viewer never attached")
	relay.CloseOpen(3)
	waitFor(t, func() bool { return relay.Viewers(sessionID) == 0 }, "the terminal stayed attached")
	dialViewer(t, srv)
	waitFor(t, func() bool { return relay.Viewers(sessionID) == 1 }, "it could not be opened again")
}

// A browser that stopped reading leaves a write waiting for its deadline;
// closing its terminal does not wait with it.
func TestClosingATerminalDoesNotWaitForItsWrite(t *testing.T) {
	v := &viewerConn{ws: liveSocket(t)}
	v.mu.Lock() // as a write holds it
	defer v.mu.Unlock()
	done := make(chan error, 1)
	go func() { done <- v.Close() }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("closing waited for the write")
	}
}

// Maintenance closes every terminal open here, whosever.
func TestCloseEveryClosesEveryTerminal(t *testing.T) {
	const sessionID = 7
	srv, relay, _ := viewerServerFor(t, sessionID, 4)
	dialViewer(t, srv)
	dialViewer(t, srv)
	waitFor(t, func() bool { return relay.Viewers(sessionID) == 2 }, "the viewers never attached")
	relay.CloseEvery()
	waitFor(t, func() bool { return relay.Viewers(sessionID) == 0 }, "a terminal stayed attached")
}
