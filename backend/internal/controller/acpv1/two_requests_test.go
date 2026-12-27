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

	"github.com/agentrq/agentrq/backend/internal/controller/agentlink"
)

func asksToRun(session, title string) string {
	return fmt.Sprintf(`{"sessionId":%q,"toolCall":{"toolCallId":"c1","title":%q,"rawInput":{"cmd":%q}},"options":[{"optionId":"yes","kind":"allow_once"},{"optionId":"no","kind":"reject_once"}]}`, session, title, title)
}

// asked is the request about title, once n are asked.
func (r *recorder) asked(t *testing.T, n int, title string) agentlink.PermissionRequest {
	t.Helper()
	all := r.permissionRequests(t, n)
	return all[slices.IndexFunc(all, func(p agentlink.PermissionRequest) bool { return p.Description == title })]
}

// Two requests at once under one tool call id are two: with an id and a row
// each, and the answer to one is its own.
func TestTwoRequestsUnderOneToolCallID(t *testing.T) {
	ctx := context.Background()
	for _, first := range []string{"cat a", "cat b"} {
		for _, allow := range []string{"cat a", "cat b"} {
			t.Run(first+" first, "+allow+" allowed", func(t *testing.T) {
				rec, a, l := midTurn(t, agentOpts{})
				a.request(5, methodRequestPermission, asksToRun("sess-1", "cat a"))
				a.request(6, methodRequestPermission, asksToRun("sess-1", "cat b"))
				asks := map[string]agentlink.PermissionRequest{"cat a": rec.asked(t, 2, "cat a"), "cat b": rec.asked(t, 2, "cat b")}
				if x, y := asks["cat a"], asks["cat b"]; x.RequestID == y.RequestID || x.ToolCallRowID == y.ToolCallRowID || x.ToolCallRowID*y.ToolCallRowID == 0 {
					t.Fatalf("asked %+v and %+v", x, y)
				}
				order := []string{"cat a", "cat b"}
				if first == "cat b" {
					slices.Reverse(order)
				}
				for _, title := range order {
					behavior, option := "deny", `"no"`
					if title == allow {
						behavior, option = "allow", `"yes"`
					}
					if !l.DeliverVerdict(ctx, asks[title], behavior) {
						t.Fatalf("nobody waits for %s", title)
					}
					id := map[string]string{"cat a": "5", "cat b": "6"}[title]
					if m := a.next(); string(m.ID) != id || !strings.Contains(string(m.Result), option) {
						t.Fatalf("%s: answered %s with %s, want %s", title, m.ID, m.Result, option)
					}
				}
				// The call fails: that is for the row of the one allowed.
				a.update("sess-1", `{"sessionUpdate":"tool_call_update","toolCallId":"c1","status":"failed"}`)
				want := fmt.Sprintf("%d|failed", asks[allow].ToolCallRowID)
				rec.wait(t, func() bool {
					return slices.ContainsFunc(rec.callStatus, func(s string) bool { return strings.HasPrefix(s, want) })
				})
				rec.read(func() {
					if len(rec.callStatus) != 1 {
						t.Errorf("moved %q", rec.callStatus)
					}
				})
			})
		}
	}
}

// One withdrawn as another is asked under its id closes its own card alone.
func TestAWithdrawnRequestClosesItsOwnCard(t *testing.T) {
	rec, a, l := midTurn(t, agentOpts{})
	a.request(5, methodRequestPermission, asksToRun("sess-1", "cat a"))
	one := rec.asked(t, 1, "cat a")
	a.write(`{"jsonrpc":"2.0","method":"$/cancel_request","params":{"requestId":5}}`)
	a.request(6, methodRequestPermission, asksToRun("sess-1", "cat b"))
	two := rec.asked(t, 2, "cat b")
	rec.wait(t, func() bool { return len(rec.closed) > 0 })
	rec.read(func() {
		if !slices.Equal(rec.closed, []string{one.RequestID}) {
			t.Errorf("closed %q, want %q", rec.closed, one.RequestID)
		}
	})
	if !l.DeliverVerdict(context.Background(), two, "allow") {
		t.Error("the second is not waiting")
	}
}

// The very same request asked again is one: the first is cancelled, and the
// answer is for the second.
func TestTheSameRequestAskedAgain(t *testing.T) {
	rec, a, l := midTurn(t, agentOpts{})
	a.request(5, methodRequestPermission, asksToRun("sess-1", "cat a"))
	rec.asked(t, 1, "cat a")
	a.request(6, methodRequestPermission, asksToRun("sess-1", "cat a"))
	if m := a.next(); string(m.ID) != "5" || !strings.Contains(string(m.Result), "cancelled") {
		t.Fatalf("the first was answered %s %s", m.ID, m.Result)
	}
	all := rec.permissionRequests(t, 2)
	if all[0] != all[1] {
		t.Fatalf("asked %+v", all)
	}
	if !l.DeliverVerdict(context.Background(), all[1], "allow") {
		t.Fatal("nobody waits")
	}
	if m := a.next(); string(m.ID) != "6" || !strings.Contains(string(m.Result), `"yes"`) {
		t.Fatalf("answered %s %s", m.ID, m.Result)
	}
}

// Asked again after their turn was taken over, in any order, each has the row
// that says what it asks.
func TestTwoRequestsTakenOver(t *testing.T) {
	for _, tc := range []struct {
		order []string
		rows  map[string]int64
	}{
		{[]string{"cat a", "cat b"}, map[string]int64{"cat a": 7, "cat b": 8}},
		{[]string{"cat b", "cat a"}, map[string]int64{"cat a": 7, "cat b": 8}},
		{[]string{"cat b", "cat b", "cat a"}, map[string]int64{"cat a": 7, "cat b": 8}},
		{[]string{"cat c", "cat b"}, map[string]int64{"cat c": 7, "cat b": 8}}, // the first has the call's, whatever it says
	} {
		t.Run(strings.Join(tc.order, ", "), func(t *testing.T) {
			rec := running()
			rec.past.Calls = map[string][]agentlink.TakenCall{"c1": {{Row: 7, Status: "pending", Description: "cat a"}, {Row: 8, Status: "denied", Description: "cat b"}}}
			a, _ := takenOver(t, rec)
			for i, title := range tc.order {
				a.request(5+i, methodRequestPermission, asksToRun("old-1", title))
				rec.wait(t, func() bool { return len(rec.takenAsks) == i+1 })
				rec.read(func() {
					if p := rec.takenAsks[i]; p.ToolCallRowID != tc.rows[title] || p.Answered != (p.ToolCallRowID == 8) {
						t.Errorf("%s looked for with %+v, want row %d", title, p, tc.rows[title])
					}
				})
			}
			rec.read(func() {
				if len(rec.toolCalls) != 0 {
					t.Errorf("recorded %+v", rec.toolCalls)
				}
			})
		})
	}
}
