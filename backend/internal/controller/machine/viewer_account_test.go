// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package machine

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gorilla/websocket"
	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/audit"
)

// A terminal of another account is opened and watched by the person: the audit
// names them, and it is their access that may end.
func TestATerminalOfAnotherAccountIsThePersons(t *testing.T) {
	const person, account = int64(4), int64(3)
	logged := captureConnectLog(t)
	reg := NewRegistry("pod-a")
	reg.Add(11, &fakeConn{})
	watched := make(chan int64, 1)
	srv := httptest.NewServer(&ViewerHandler{
		Relay:     NewRelay(reg),
		Lookup:    fakeLookup{at: Attachment{MachineID: 11, InstanceID: "pod-a", PersonID: person, AccountID: account}},
		SessionID: func(*http.Request) uint64 { return 7 },
		KeptOut: func(_ context.Context, userID, _ int64) <-chan struct{} {
			watched <- userID
			return nil
		},
	})
	defer srv.Close()
	ws, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := <-watched; got != person {
		t.Errorf("the sign-out watch is on %d, want the person", got)
	}
	_ = ws.Close()
	for _, action := range []audit.Action{audit.MachineTerminalAttach, audit.MachineTerminalDetach} {
		waitFor(t, func() bool { return len(logged.lines(action)) == 1 }, string(action))
		wantFields(t, logged.lines(action)[0], map[string]any{"user_id": monoflake.ID(person).String()})
	}
}
