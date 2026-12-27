// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package machine

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// A panic after the attach, as a refused id makes while the node lease is
// lapsed, leaves the relay with no viewer.
func TestAPanicAfterAnAttachStillDetachesTheViewer(t *testing.T) {
	reg := NewRegistry("pod-a")
	reg.Add(11, &fakeConn{})
	relay := NewRelay(reg)
	attached := make(chan int, 1)
	h := &ViewerHandler{
		Relay:     relay,
		Lookup:    fakeLookup{at: Attachment{MachineID: 11, InstanceID: "pod-a", PersonID: 3, AccountID: 3}},
		SessionID: func(*http.Request) uint64 { return 7 },
		OnAttach: func(*http.Request, uint64, Attachment) {
			attached <- relay.Viewers(7)
			panic("refused")
		},
	}
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)

	ws := dialViewer(t, srv)
	defer func() { _ = ws.Close() }()
	if got := <-attached; got != 1 {
		t.Fatalf("%d viewers at the attach", got)
	}
	waitFor(t, func() bool { return relay.Viewers(7) == 0 }, "the viewer was never detached")
}
