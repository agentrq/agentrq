// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package machine

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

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

// It is the account's closing that ends it, not the person's.
func TestATerminalClosesAsItsAccountDoes(t *testing.T) {
	const person, account = int64(4), int64(3)
	reg := NewRegistry("pod-a")
	reg.Add(11, &fakeConn{})
	shut := make(chan struct{})
	asked := make(chan int64, 4)
	srv := httptest.NewServer(&ViewerHandler{
		Relay:     NewRelay(reg),
		Lookup:    fakeLookup{at: Attachment{MachineID: 11, InstanceID: "pod-a", PersonID: person, AccountID: account}},
		SessionID: func(*http.Request) uint64 { return 7 },
		Shut: func(_ context.Context, accountID int64, _ <-chan struct{}) <-chan struct{} {
			asked <- accountID
			return shut
		},
	})
	defer srv.Close()
	ws, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ws.Close()
	if got := <-asked; got != account {
		t.Errorf("the closing watched is of %d, want the account", got)
	}
	close(shut)
	_ = ws.SetReadDeadline(time.Now().Add(5 * time.Second))
	for err == nil {
		_, _, err = ws.ReadMessage()
	}
	if ne, ok := err.(interface{ Timeout() bool }); ok && ne.Timeout() {
		t.Error("the terminal stayed open")
	}
}

// One whose account closed while it was looked up is never attached.
func TestNoTerminalIsAttachedForAnAccountThatClosedMeanwhile(t *testing.T) {
	const person, account = int64(4), int64(3)
	reg := NewRegistry("pod-a")
	reg.Add(11, &fakeConn{})
	shut := make(chan struct{})
	close(shut)
	attached := false
	srv := httptest.NewServer(&ViewerHandler{
		Relay:     NewRelay(reg),
		Lookup:    fakeLookup{at: Attachment{MachineID: 11, InstanceID: "pod-a", PersonID: person, AccountID: account}},
		SessionID: func(*http.Request) uint64 { return 7 },
		Shut:      func(context.Context, int64, <-chan struct{}) <-chan struct{} { return shut },
		OnAttach:  func(*http.Request, uint64, Attachment) { attached = true },
	})
	defer srv.Close()
	ws, res, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http"), nil)
	if err == nil {
		ws.Close()
		t.Fatal("the terminal opened")
	}
	if res == nil || res.StatusCode != http.StatusForbidden || attached {
		t.Errorf("answered %v, attached %v", res, attached)
	}
}
