// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package acpv1

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/internal/controller/agentlink"
)

// A turn queued for a closed account waits for it to be open, and goes with
// the connection if that ends first: its message then still waits in its row,
// for the next connection to be handed.
func TestAClosedAccountsAgentIsGivenNothing(t *testing.T) {
	shrink(t, &closedLook, 10*time.Millisecond)
	rec := &recorder{}
	a := startAgent(t, rec)
	l := a.ready(rec, `{"sessionId":"idle-1"}`)

	rec.shut.Store(true)
	l.DeliverTask(context.Background(), 42, "go")
	a.quiet()

	rec.shut.Store(false)
	a.answer(a.expect("session/prompt"), `{"stopReason":"end_turn"}`)
	rec.wait(t, func() bool { return rec.ends(42) == 1 })

	rec.shut.Store(true)
	l.DeliverTask(agentlink.WithMessages(context.Background(), 7), 42, "once more")
	a.control(`{"agentrqBridge":"exit","code":1}`)
	rec.wait(t, func() bool { return len(rec.detached) == 1 })
	rec.read(func() {
		if len(rec.has) != 0 {
			t.Errorf("the agent is said to have %v", rec.has)
		}
	})
}

// An allow given before a turn was taken over waits for a closed account, and
// the agent is told what stands once it is open.
func TestAnAllowTakenOverWaitsForTheAccount(t *testing.T) {
	ask := `{"jsonrpc":"2.0","id":"1:5","method":"session/request_permission",` + askLs
	const card = "acp1:gone:old-1:c9"
	for name, c := range map[string]struct {
		then       func(a *agent, rec *recorder)
		says, left string
	}{
		"opened":          {func(a *agent, rec *recorder) { rec.shut.Store(false) }, `"optionId":"yes"`, ""},
		"opened, to a no": {func(a *agent, rec *recorder) { rec.stands = "deny"; rec.shut.Store(false) }, `"optionId":"no"`, ""},
		"closed again as it is written": {func(_ *agent, rec *recorder) {
			rec.onStatus = func() { rec.shut.Store(true) }
			rec.shut.Store(false)
		}, `"optionId":"no"`, ""},
		"taken over by another while it waits": {func(_ *agent, rec *recorder) {
			rec.mu.Lock()
			rec.cut[0].CarryOns++
			rec.mu.Unlock()
			rec.shut.Store(false)
		}, `"outcome":"cancelled"`, ""},
		"not to be read who has it": {func(_ *agent, rec *recorder) {
			rec.mu.Lock()
			rec.failures = map[string]int{"HolderOfTurn": 1 << 30}
			rec.mu.Unlock()
			rec.shut.Store(false)
		}, `"outcome":"cancelled"`, card},
		"withdrawn while it waits": {func(a *agent, _ *recorder) {
			a.write(`{"jsonrpc":"2.0","method":"$/cancel_request","params":{"requestId":"1:5"}}`)
		}, "-32800", card},
		"the turn moves": {func(a *agent, _ *recorder) { a.hub.CloseAll("bye") }, "", ""},
	} {
		t.Run(name, func(t *testing.T) {
			shrink(t, &closedLook, 10*time.Millisecond)
			shrink(t, &readWait, time.Millisecond)
			shrink(t, &readMost, 20*time.Millisecond)
			rec := running()
			rec.openRequest, rec.heldVerdict = card, "allow"
			rec.past.Calls = map[string][]agentlink.TakenCall{"c9": {{Row: 7, Status: "pending"}}}
			rec.shut.Store(true)
			a, _ := takenOver(t, rec)
			a.write(ask)
			rec.wait(t, func() bool { return len(rec.takenAsks) == 1 })
			a.quiet()

			c.then(a, rec)
			if c.says == "" {
				rec.gone(t)
			} else {
				m := a.next()
				got := string(m.Result)
				if m.Error != nil {
					got = fmt.Sprint(m.Error.Code)
				}
				if !strings.Contains(got, c.says) {
					t.Fatalf("answered %s, want %s", got, c.says)
				}
			}
			if name == "taken over by another while it waits" {
				rec.read(func() {
					if len(rec.callStatus) != 0 {
						t.Errorf("the former holder wrote %q", rec.callStatus)
					}
				})
			}
			if name == "opened, to a no" || name == "withdrawn while it waits" {
				// Its agent reports the refused call failed: the row is not moved.
				a.write(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"old-1","update":{"sessionUpdate":"tool_call_update","toolCallId":"c9","status":"failed"}}}`)
				a.quiet()
				rec.read(func() {
					if want := map[string][]string{"opened, to a no": {"7|denied"}}[name]; !slices.Equal(rec.callStatus, want) {
						t.Errorf("the row was moved %q", rec.callStatus)
					}
				})
			}
			rec.read(func() {
				if want := strings.Fields(c.left); !slices.Equal(rec.leftRequests, want) {
					t.Errorf("left %v, want %v", rec.leftRequests, want)
				}
			})
		})
	}
}

// What is sent again to a closed account's agent allows nothing, even where the
// workspace no longer says whether the answer stands.
func TestNothingSentAgainAllowsAClosedAccount(t *testing.T) {
	rec := &recorder{}
	rec.shut.Store(true)
	e := &engineV1{ws: rec, ctx: context.Background()}
	s := &session{proj: newProjector(100, 100, 10)}
	req := requestPermissionRequest{Options: []permissionOption{{OptionID: "yes", Kind: "allow_once"}, {OptionID: "no", Kind: "reject_once"}}}
	held := e.answered(s, "v1", req, "", outcomeFor(req.Options, "allow"))
	if got := held.now(context.Background()).(requestPermissionResponse); got.Outcome.OptionID != "no" {
		t.Errorf("the request is answered %+v", got)
	}
	// One that offers no way to say no is told the request was cancelled.
	only := requestPermissionRequest{Options: []permissionOption{{OptionID: "y", Name: "Yes", Kind: "other"}}}
	held = e.answered(s, "v3", only, "", outcomeFor(only.Options, "allow"))
	if got := held.now(context.Background()).(requestPermissionResponse); got.Outcome != (permissionOutcome{Outcome: "cancelled"}) {
		t.Errorf("with no refusal offered it is answered %+v", got)
	}
	question := e.elicited(agentlink.Answer{ID: "v2", Action: "accept"}).(standing)
	if got := question.now(context.Background()).(createElicitationResponse); got.Action != "cancel" {
		t.Errorf("the question is answered %+v", got)
	}
}
