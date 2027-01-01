// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package acpv1

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strconv"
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

// taken is a row of a turn taken over that records a request.
func taken(row int64, status, title, cmd string) agentlink.TakenCall {
	return agentlink.TakenCall{Row: row, Status: status, ToolName: "Unknown Tool", Description: title, InputPreview: `{"cmd":"` + cmd + `"}`}
}

func beside(title, cmd string) string {
	return agentlink.RequestCallID("c1", whatAsks(agentlink.PermissionRequest{ToolName: "Unknown Tool", Description: title, InputPreview: `{"cmd":"` + cmd + `"}`}, toolCallUpdate{}))
}

// Asked again after their turn was taken over, in any order, each has the row
// that says what it asks, also when only their input tells them apart. The
// first has the call's, which may have been recorded before it had a title.
func TestTwoRequestsTakenOver(t *testing.T) {
	for i, order := range [][]string{{"1", "2"}, {"2", "1"}, {"2", "2", "1"}, {"1", "2"}, {"2", "1"}} {
		title := "Edit it"
		if i > 2 {
			title = "Edit"
		}
		t.Run(title+" "+strings.Join(order, ", "), func(t *testing.T) {
			rec := running()
			rec.past.Calls = map[string][]agentlink.TakenCall{
				"c1": {taken(7, "pending", title, "1")}, beside("Edit it", "2"): {taken(8, "denied", "Edit it", "2")}}
			a, _ := takenOver(t, rec)
			for i, cmd := range order {
				a.request(5+i, methodRequestPermission, strings.ReplaceAll(asksToRun("old-1", cmd), `"title":"`+cmd, `"title":"Edit it`))
				rec.wait(t, func() bool { return len(rec.takenAsks) == i+1 })
				want := map[string]int64{"1": 7, "2": 8}[cmd]
				rec.read(func() {
					if p := rec.takenAsks[i]; p.ToolCallRowID != want || p.Answered != (want == 8) {
						t.Errorf("%s looked for with %+v, want row %d", cmd, p, want)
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

// A request made after the take-over has a row of its own, not the answered one
// of another under its id; asked again, it has its own.
func TestANewRequestAfterATakeOver(t *testing.T) {
	for title, own := range map[string]bool{"cat a": true, "cat b": false} {
		rec := running()
		rec.past.Calls = map[string][]agentlink.TakenCall{"c1": {taken(7, "allowed", "cat a", "cat a")}}
		a, _ := takenOver(t, rec)
		a.update("old-1", `{"sessionUpdate":"tool_call","toolCallId":"c1","title":"cat a","status":"pending"}`)
		a.caughtUp()
		a.request(5, methodRequestPermission, asksToRun("old-1", title))
		if p := rec.permissionRequests(t, 1)[0]; (p.ToolCallRowID == 7) != own || p.ToolCallRowID == 0 {
			t.Errorf("%s has row %d", title, p.ToolCallRowID)
		}
	}
}

// What a call reports after a take-over is for the row of the request allowed
// last, and its id used again has none of the rows of its first use.
func TestACallWithTwoRequestsGoesOnAfterATakeOver(t *testing.T) {
	rec := running()
	rec.past.Calls = map[string][]agentlink.TakenCall{
		"c1":                     {taken(7, "denied", "cat a", "cat a"), {Row: 9, Status: "running"}},
		beside("cat b", "cat b"): {taken(8, "allowed", "cat b", "cat b")}}
	a, _ := takenOver(t, rec)
	a.update("old-1", `{"sessionUpdate":"tool_call","toolCallId":"c1","title":"cat","status":"pending"}`)
	a.update("old-1", `{"sessionUpdate":"tool_call_update","toolCallId":"c1","status":"failed"}`)
	a.update("old-1", `{"sessionUpdate":"tool_call","toolCallId":"c1","title":"ls","status":"in_progress"}`)
	a.update("old-1", `{"sessionUpdate":"tool_call_update","toolCallId":"c1","status":"completed"}`)
	rec.wait(t, func() bool { return len(rec.callStatus) == 2 })
	rec.read(func() {
		if !strings.HasPrefix(rec.callStatus[0], "8|failed") || rec.callStatus[1] != "9|completed" || len(rec.toolCalls) != 0 {
			t.Errorf("moved %q, recorded %+v", rec.callStatus, rec.toolCalls)
		}
	})
}

// What a request shows of its call, such as the diff to approve, goes with its
// own row, also once a turn taken over has caught up.
func TestEachRequestShowsItsOwnDiff(t *testing.T) {
	edit := func(session, file string) string {
		return fmt.Sprintf(`{"sessionId":%q,"toolCall":{"toolCallId":"c1","title":"Edit %s","kind":"edit","content":[{"type":"diff","path":%q,"oldText":"x","newText":"y"}]},"options":[]}`, session, file, file)
	}
	shows := func(t *testing.T, rec *recorder, rows map[string]int64) {
		t.Helper()
		rec.wait(t, func() bool { return len(rec.activity) >= 2 })
		rec.read(func() {
			for _, s := range rec.activity {
				for file, row := range rows {
					if strings.Contains(s.a.Diff, file) != (s.row == row) {
						t.Errorf("row %d shows %q", s.row, s.a.Diff)
					}
				}
			}
		})
	}
	t.Run("the diff alone tells them apart", func(t *testing.T) {
		rec, a, l := midTurn(t, agentOpts{})
		a.request(5, methodRequestPermission, strings.Replace(edit("sess-1", "a.go"), "Edit a.go", "Edit", 1))
		a.request(6, methodRequestPermission, strings.Replace(edit("sess-1", "b.go"), "Edit b.go", "Edit", 1))
		all := rec.permissionRequests(t, 2)
		if all[0].RequestID == all[1].RequestID || !l.DeliverVerdict(context.Background(), all[0], "deny") || !l.DeliverVerdict(context.Background(), all[1], "deny") {
			t.Errorf("asked %+v", all)
		}
	})
	t.Run("live", func(t *testing.T) {
		rec, a, _ := midTurn(t, agentOpts{})
		a.request(5, methodRequestPermission, edit("sess-1", "a.go"))
		one := rec.asked(t, 1, "Edit a.go")
		a.request(6, methodRequestPermission, edit("sess-1", "b.go"))
		shows(t, rec, map[string]int64{"a.go": one.ToolCallRowID, "b.go": rec.asked(t, 2, "Edit b.go").ToolCallRowID})
	})
	t.Run("taken over", func(t *testing.T) {
		rec := running()
		rec.openRequest = "acp1:gone:old-1:c1"
		a, _ := takenOver(t, rec)
		a.request(5, methodRequestPermission, edit("old-1", "a.go"))
		rec.wait(t, func() bool { return len(rec.takenAsks) == 1 })
		a.request(6, methodRequestPermission, edit("old-1", "b.go"))
		rec.wait(t, func() bool { return len(rec.takenAsks) == 2 })
		a.caughtUp()
		shows(t, rec, map[string]int64{"a.go": rec.takenAsks[0].ToolCallRowID, "b.go": rec.takenAsks[1].ToolCallRowID})
	})
}

// The call is that of the request allowed last, and of the one before once that
// is taken back; one whose row could not be stored takes nobody's place.
func TestWhichRequestACallIsOf(t *testing.T) {
	never := func(agentlink.TakenCall) bool { return false }
	p := newProjector(1, 1, 10)
	u := toolCallUpdate{ToolCallID: "c1"}
	for i, asks := range []string{"a", "b", "c"} {
		if _, beside := p.request(u, asks, never); beside != (i > 0) {
			t.Errorf("%s: beside another %v", asks, beside)
		}
		if asks != "c" {
			p.setRequestRow("c1", asks, int64(7+i))
		}
	}
	for _, step := range []struct {
		do      func(id, asks string)
		asks    string
		row     int64
		allowed bool
	}{
		{p.allow, "a", 7, true},
		{p.allow, "b", 8, true},
		{p.allow, "c", 8, true},
		{p.refuse, "b", 7, true},
		{p.refuse, "a", 7, false},
	} {
		if step.do("c1", step.asks); p.toolCall("c1").row != step.row || p.toolCall("c1").allowed != step.allowed {
			t.Errorf("after %s: %+v, want row %d, allowed %v", step.asks, p.toolCall("c1"), step.row, step.allowed)
		}
	}
	if r, _ := p.request(u, "d", never); p.streaming("c1", r.activity).activity != r.activity {
		t.Error("what a request beside the call shows is lost")
	}
	p.allow("gone", "a") // ended meanwhile
	p.refuse("gone", "a")
	p.setRequestRow("gone", "a", 1)
	if tc := p.streaming("gone", nil); tc.activity != nil {
		t.Errorf("streams %+v", tc)
	}
	if tc := p.streaming("c1", &activityStream{}); tc.activity != nil {
		t.Errorf("streams %+v", tc)
	}
}

// The end of the one call leaves the other, still asked, its row: what it
// reports once allowed is recorded there, and in no new one.
func TestOneCallEndsWhileTheOtherIsAsked(t *testing.T) {
	ctx := context.Background()
	for _, first := range []string{"deny", "allow"} {
		t.Run(first, func(t *testing.T) {
			rec, a, l := midTurn(t, agentOpts{})
			a.request(5, methodRequestPermission, asksToRun("sess-1", "cat a"))
			one := rec.asked(t, 1, "cat a")
			a.request(6, methodRequestPermission, asksToRun("sess-1", "cat b"))
			two := rec.asked(t, 2, "cat b")
			l.DeliverVerdict(ctx, one, first)
			a.answerTo(5)
			a.update("sess-1", `{"sessionUpdate":"tool_call_update","toolCallId":"c1","status":"failed"}`)
			a.sync(l)
			l.DeliverVerdict(ctx, two, "allow")
			a.answerTo(6)
			a.update("sess-1", `{"sessionUpdate":"tool_call_update","toolCallId":"c1","status":"failed"}`)
			want := fmt.Sprintf("%d|failed", two.ToolCallRowID)
			rec.wait(t, func() bool {
				return slices.ContainsFunc(rec.callStatus, func(s string) bool { return strings.HasPrefix(s, want) })
			})
			rec.read(func() {
				if len(rec.toolCalls) != 2 {
					t.Errorf("recorded %+v", rec.toolCalls)
				}
			})
		})
	}
}

// Only so many requests under one id are remembered, never forgetting one that
// still waits or the one the call is of.
func TestRequestsUnderOneIDAreCapped(t *testing.T) {
	p := newProjector(1, 1, 3)
	u := toolCallUpdate{ToolCallID: "c1"}
	ask := func(i int, waits bool) {
		asks := strconv.Itoa(i)
		p.request(u, asks, nil)
		p.setRequestRow("c1", asks, int64(i))
		if !waits {
			p.answered("c1", asks)
		}
	}
	ask(1, false) // the call's own
	ask(2, true)
	for i := 3; i < 10; i++ {
		ask(i, false)
	}
	asked := p.calls["c1"].Value.(*toolCall).asked
	if got := slices.Sorted(maps.Keys(asked)); !slices.Equal(got, []string{"1", "2", "9"}) {
		t.Errorf("remembers %q", got)
	}
	for i := 10; i < 13; i++ {
		ask(i, true)
	}
	if got := slices.Sorted(maps.Keys(asked)); !slices.Equal(got, []string{"1", "10", "11", "12", "2"}) {
		t.Errorf("with all of them waiting, remembers %q", got)
	}
}
