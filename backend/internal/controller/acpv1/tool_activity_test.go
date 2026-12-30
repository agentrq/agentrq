// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package acpv1

import (
	"context"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/internal/controller/agentlink"
)

// streamed is what the engine streamed of each call's activity, in order.
func (r *recorder) streamed() []streamedActivity {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]streamedActivity(nil), r.activity...)
}

func line(n int) *int { return &n }

func TestToolActivity(t *testing.T) {
	ctx := context.Background()

	t.Run("a recorded call streams its kind, files and output, and its end with the diff at once", func(t *testing.T) {
		shrink(t, &toolActivityEvery, time.Hour)
		rec, a, l := midTurn(t, agentOpts{})
		a.update("sess-1", `{"sessionUpdate":"tool_call","toolCallId":"c1","title":"Edit a.go","kind":"edit","status":"pending","locations":[{"path":"a.go","line":3},{"path":""}]}`)
		a.sync(l)
		if got := rec.streamed(); len(got) != 0 {
			t.Fatalf("a pending call streamed %+v, want nothing before it has a row", got)
		}
		a.update("sess-1", `{"sessionUpdate":"tool_call_update","toolCallId":"c1","status":"in_progress"}`)
		a.update("sess-1", `{"sessionUpdate":"tool_call_update","toolCallId":"c1","content":[{"type":"content","content":{"type":"text","text":"editing"}}]}`)
		a.update("sess-1", `{"sessionUpdate":"tool_call_update","toolCallId":"c1","status":"completed","content":[{"type":"diff","path":"a.go","oldText":"a\nb\n","newText":"a\nc\n"}]}`)
		a.sync(l)
		locations := []agentlink.Location{{Path: "a.go", Line: line(3)}}
		want := []streamedActivity{
			{42, 100, agentlink.ToolActivity{Kind: "edit", Status: "running", Locations: locations}},
			{42, 100, agentlink.ToolActivity{Kind: "edit", Status: "completed", Locations: locations,
				Diff: "--- a.go\n+++ a.go\n@@ -1,2 +1,2 @@\n a\n-b\n+c\n", Added: 1, Removed: 1}},
		}
		if got := rec.streamed(); !reflect.DeepEqual(got, want) {
			t.Fatalf("streamed %+v, want %+v: the first at once, the middle one held, the end at once", got, want)
		}
	})

	t.Run("updates in the window wait, unless ten came or the output grew", func(t *testing.T) {
		shrink(t, &toolActivityEvery, time.Hour)
		rec, a, l := midTurn(t, agentOpts{})
		a.update("sess-1", `{"sessionUpdate":"tool_call","toolCallId":"c1","title":"npm test","kind":"execute","status":"in_progress"}`)
		for range toolActivityUpdates - 1 {
			a.update("sess-1", `{"sessionUpdate":"tool_call_update","toolCallId":"c1","rawOutput":"ok"}`)
		}
		a.sync(l)
		if got := rec.streamed(); len(got) != 1 {
			t.Fatalf("streamed %d, want only the first while nine updates wait", len(got))
		}
		a.update("sess-1", `{"sessionUpdate":"tool_call_update","toolCallId":"c1","rawOutput":"ok!"}`)
		a.sync(l)
		if got := rec.streamed(); len(got) != 2 || got[1].a.Output != "ok!" {
			t.Fatalf("streamed %+v, want the tenth update to go", got)
		}
		long := strings.Repeat("x", toolActivityGrowth+len("ok!")) // grown by toolActivityGrowth
		a.update("sess-1", `{"sessionUpdate":"tool_call_update","toolCallId":"c1","rawOutput":"`+long+`"}`)
		a.sync(l)
		if got := rec.streamed(); len(got) != 3 || got[2].a.Output != long {
			t.Fatalf("streamed %d, want the grown output to go at once", len(got))
		}
	})

	t.Run("what waits is streamed when its window ends", func(t *testing.T) {
		shrink(t, &toolActivityEvery, 20*time.Millisecond)
		rec, a, l := midTurn(t, agentOpts{})
		a.update("sess-1", `{"sessionUpdate":"tool_call","toolCallId":"c1","title":"ls","kind":"execute","status":"in_progress"}`)
		a.update("sess-1", `{"sessionUpdate":"tool_call_update","toolCallId":"c1","content":[{"type":"terminal","terminalId":"t1"}]}`)
		a.sync(l)
		rec.wait(t, func() bool { return len(rec.activity) == 2 })
		if got := rec.streamed()[1].a.Output; got != terminalOutput {
			t.Fatalf("streamed output %q, want %q", got, terminalOutput)
		}
	})

	t.Run("a call that ended streams nothing more when its window ends", func(t *testing.T) {
		shrink(t, &toolActivityEvery, 20*time.Millisecond)
		rec, a, l := midTurn(t, agentOpts{})
		a.update("sess-1", `{"sessionUpdate":"tool_call","toolCallId":"c1","title":"ls","kind":"execute","status":"in_progress"}`)
		a.update("sess-1", `{"sessionUpdate":"tool_call_update","toolCallId":"c1","rawOutput":"a"}`)
		a.update("sess-1", `{"sessionUpdate":"tool_call_update","toolCallId":"c1","status":"completed","rawOutput":"a b"}`)
		a.sync(l)
		time.Sleep(60 * time.Millisecond)
		if got := rec.streamed(); len(got) != 2 || got[1].a.Output != "a b" {
			t.Fatalf("streamed %+v, want the start and the end only", got)
		}
	})

	t.Run("a call asked about streams what the request shows, and keeps its verdict", func(t *testing.T) {
		shrink(t, &toolActivityEvery, time.Hour)
		rec, a, l := midTurn(t, agentOpts{})
		a.request(5, methodRequestPermission, `{"sessionId":"sess-1","toolCall":{"toolCallId":"call-2","title":"Edit b.go","kind":"edit","status":"completed",`+
			`"content":[{"type":"diff","path":"b.go","oldText":null,"newText":"package b\n"}]},"options":[{"optionId":"approved","name":"Yes","kind":"allow_once"}]}`)
		p := rec.permissionRequests(t, 1)[0]
		// It runs until it says otherwise: the card's own status is not its.
		want := streamedActivity{42, 100, agentlink.ToolActivity{Kind: "edit", Status: "running",
			Diff: "--- /dev/null\n+++ b.go\n@@ -0,0 +1 @@\n+package b\n", Added: 1}}
		if got := rec.streamed(); len(got) != 1 || !reflect.DeepEqual(got[0], want) {
			t.Fatalf("streamed %+v, want %+v with the card", got, want)
		}
		l.DeliverVerdict(ctx, p, "allow")
		a.answerTo(5)
		a.update("sess-1", `{"sessionUpdate":"tool_call_update","toolCallId":"call-2","status":"completed","rawOutput":"written"}`)
		a.sync(l)
		if got := rec.streamed(); len(got) != 2 || got[1].a.Output != "written" || got[1].a.Diff == "" {
			t.Fatalf("streamed %+v, want the end too, the diff kept", got)
		}
		if _, statuses := rec.rows(); len(statuses) != 0 {
			t.Fatalf("the row's statuses were %q, want its verdict kept", statuses)
		}
	})

	t.Run("a call with nothing to show streams that it runs; the workspace's own tools and an idle session stream nothing", func(t *testing.T) {
		rec, a, l := midTurn(t, agentOpts{})
		a.update("sess-1", `{"sessionUpdate":"tool_call","toolCallId":"c1","title":"Think","status":"in_progress"}`)
		a.update("sess-1", `{"sessionUpdate":"tool_call","toolCallId":"c2","title":"mcp__agentrq-workspace__task","kind":"other","status":"in_progress","rawInput":{"action":"get"}}`)
		a.sync(l)
		if got := rec.streamed(); len(got) != 1 || !reflect.DeepEqual(got[0].a, agentlink.ToolActivity{Status: "running"}) {
			t.Fatalf("streamed %+v, want only that the first call runs", got)
		}
		rec = &recorder{}
		idle := &recorder{}
		b := startAgent(t, idle)
		il := b.ready(idle, `{"sessionId":"idle-1"}`)
		b.update("idle-1", `{"sessionUpdate":"tool_call","toolCallId":"c1","title":"Read","kind":"read","status":"in_progress"}`)
		b.sync(il)
		for _, r := range []*recorder{rec, idle} {
			if got := r.streamed(); len(got) != 0 {
				t.Fatalf("streamed %+v, want nothing", got)
			}
		}
	})
}

func TestActivityOf_CapsWhatItStreams(t *testing.T) {
	var locations []toolLocation
	for range maxToolLocations + 1 {
		locations = append(locations, toolLocation{Path: "a.go"})
	}
	big := strings.Repeat("line\n", maxToolDiffBytes/5+1)
	got := activityOf(toolCall{locations: locations, content: []toolContent{{Type: "diff", Path: "a.go", NewText: big}, {Type: "diff"}}})
	if len(got.Locations) != maxToolLocations {
		t.Errorf("kept %d locations, want %d", len(got.Locations), maxToolLocations)
	}
	if len(got.Diff) > maxToolDiffBytes+len(truncatedMarker) || !strings.HasSuffix(got.Diff, "+line\n\n[truncated]") {
		t.Errorf("the diff was %d bytes ending %q, want it cut at a line under %d", len(got.Diff), got.Diff[len(got.Diff)-20:], maxToolDiffBytes)
	}
	if got.Added != maxToolDiffBytes/5+1 {
		t.Errorf("counted %d added lines, want all %d, past the cut", got.Added, maxToolDiffBytes/5+1)
	}
}

func TestFlushActivity_AfterTheEngineEnded(t *testing.T) {
	rec := &recorder{}
	ctx, stop := context.WithCancel(context.Background())
	stop()
	e := &engineV1{ws: rec, ctx: ctx, lim: currentLimits()}
	s := &session{taskID: 42, proj: newProjector(1, 1, 4)}
	kind := "read"
	tc := s.proj.rememberCall(toolCallUpdate{ToolCallID: "c1", Kind: &kind})
	s.proj.setRow("c1", 100)
	tc.activity.timer = time.NewTimer(time.Hour)
	e.flushActivity(s, "c1", tc.activity)
	if got := rec.streamed(); len(got) != 0 {
		t.Fatalf("streamed %+v after the engine ended, want nothing", got)
	}
}

// A window that ends after the session's turn did streams to no task.
func TestFlushActivity_AfterTheTurnEnded(t *testing.T) {
	rec := &recorder{}
	e := &engineV1{ws: rec, ctx: context.Background(), lim: currentLimits()}
	s := &session{proj: newProjector(1, 1, 4)}
	kind := "read"
	tc := s.proj.rememberCall(toolCallUpdate{ToolCallID: "c1", Kind: &kind})
	s.proj.setRow("c1", 100)
	tc.activity.timer = time.NewTimer(time.Hour)
	e.flushActivity(s, "c1", tc.activity)
	if got := rec.streamed(); len(got) != 0 {
		t.Fatalf("streamed %+v with no task, want nothing", got)
	}
	if tc.activity.timer != nil {
		t.Fatal("the window's timer was kept, want it stopped")
	}
}
