// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package acpv1

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/agentrq/agentrq/backend/internal/controller/agentlink"
)

// cursorSession is a session/new answer with Cursor's modes, in Agent.
func cursorSession(id string) string {
	return `{"sessionId":"` + id + `","modes":{"currentModeId":"agent","availableModes":[` +
		`{"id":"agent","name":"Agent","description":"Full agent capabilities with tool access"},` +
		`{"id":"plan","name":"Plan","description":"Read-only mode for planning"},` +
		`{"id":"ask","name":"Ask","description":"Q&A mode - no edits or command execution"},` +
		`{"id":"yolo","name":"YOLO"}]}}`
}

var cursorPickable = []agentlink.Mode{
	{ID: "agent", Name: "Agent", Description: "Full agent capabilities with tool access"},
	{ID: "plan", Name: "Plan", Description: "Read-only mode for planning"},
	{ID: "ask", Name: "Ask", Description: "Q&A mode - no edits or command execution"},
}

// lastMode is the last mode report the workspace was given.
func lastMode(rec *recorder) agentlink.ModeReport {
	var p agentlink.ModeReport
	rec.read(func() { p = rec.modes[len(rec.modes)-1] })
	return p
}

func TestModes(t *testing.T) {
	t.Run("a session's modes are reported, only those that ask, and /mode is listed", func(t *testing.T) {
		rec := &recorder{}
		a := startAgent(t, rec)
		a.ready(rec, cursorSession("idle-1"))
		if got := lastMode(rec); got.SessionID != "idle-1" || got.CurrentMode != "agent" || !slices.Equal(got.Modes, cursorPickable) {
			t.Fatalf("mode report was %+v, want Cursor's modes but YOLO", got)
		}
		rec.read(func() {
			want := []agentlink.Command{logoutCommand, {Name: "mode", Description: modeCommandDescription, Hint: "agent | plan | ask"}}
			if got := rec.commands[len(rec.commands)-1].Commands; !slices.Equal(got, want) {
				t.Fatalf("commands were %+v, want %+v", got, want)
			}
		})
	})

	t.Run("the agent's own /mode gives way to AgentRQ's", func(t *testing.T) {
		rec := &recorder{}
		a := startAgent(t, rec)
		l := a.ready(rec, cursorSession("idle-1"))
		a.update("idle-1", `{"sessionUpdate":"available_commands_update","availableCommands":[{"name":"mode","description":"the agent's own"},{"name":"web"}]}`)
		a.sync(l)
		rec.read(func() {
			got := rec.commands[len(rec.commands)-1].Commands
			if len(got) != 3 || got[0].Name != "web" || got[2].Name != "mode" || got[2].Description != modeCommandDescription {
				t.Fatalf("commands were %+v, want web, logout and AgentRQ's /mode", got)
			}
		})
	})

	t.Run("a session with one mode that asks lists no /mode, and passes it to the agent", func(t *testing.T) {
		rec := &recorder{}
		a := startAgent(t, rec)
		a.answer(a.expect("initialize"), `{"protocolVersion":1}`)
		a.answer(a.expect("session/new"), `{"sessionId":"s-1","modes":{"currentModeId":"default","availableModes":[{"id":"default","name":"Default"},{"id":"yolo","name":"YOLO"}]}}`)
		l := rec.link(t)
		rec.wait(t, func() bool { return rec.offers == 1 })
		rec.read(func() {
			if len(rec.commands) != 0 {
				t.Fatalf("commands reports were %+v, want none", rec.commands)
			}
		})
		l.DeliverTask(context.Background(), 42, "/mode yolo")
		a.answer(a.expectParams("session/prompt", `{"sessionId":"s-1","prompt":[{"type":"text","text":"/mode yolo"}]}`), `{"stopReason":"end_turn"}`)
		a.quiet()
	})

	t.Run("a pick switches the session, is reported, and new sessions open in it", func(t *testing.T) {
		rec := &recorder{}
		a := startAgent(t, rec)
		l := a.ready(rec, cursorSession("idle-1"))
		if l.SetMode(context.Background(), "idle-1", "yolo") || l.SetMode(context.Background(), "nope", "plan") {
			t.Fatal("a mode that does not ask, or an unknown session, was taken")
		}
		if !l.SetMode(context.Background(), "idle-1", "plan") {
			t.Fatal("the pick was refused")
		}
		a.answer(a.expectParams("session/set_mode", `{"sessionId":"idle-1","modeId":"plan"}`), `{}`)
		rec.wait(t, func() bool { return rec.modes[len(rec.modes)-1].CurrentMode == "plan" })

		a.turn(rec, l, 42, "idle-1", "end_turn") // the task adopts the idle session
		l.DeliverTask(context.Background(), 43, "go")
		a.answer(a.expect("session/new"), cursorSession("s-43"))
		a.answer(a.expectParams("session/set_mode", `{"sessionId":"s-43","modeId":"plan"}`), `{}`)
		a.answer(a.expect("session/prompt"), `{"stopReason":"end_turn"}`)
		rec.wait(t, func() bool { p := rec.modes[len(rec.modes)-1]; return p.SessionID == "s-43" && p.CurrentMode == "plan" })
	})

	t.Run("a task's chosen mode is its first session's, adopted or new, and moves nothing else", func(t *testing.T) {
		rec := &recorder{chosen: map[int64]chosenFor{
			42: {agent: "example-agent", choice: agentlink.Choice{Mode: "ask"}},
			43: {agent: "example-agent", choice: agentlink.Choice{Mode: "plan"}},
		}}
		a := startAgent(t, rec)
		l := a.ready(rec, cursorSession("idle-1"))
		l.DeliverTask(context.Background(), 42, "go")
		a.answer(a.expectParams("session/set_mode", `{"sessionId":"idle-1","modeId":"ask"}`), `{}`)
		a.answer(a.expect("session/prompt"), `{"stopReason":"end_turn"}`)
		rec.wait(t, func() bool { return rec.ends(42) == 1 })
		l.DeliverTask(context.Background(), 43, "go")
		a.answer(a.expect("session/new"), cursorSession("s-43"))
		a.answer(a.expectParams("session/set_mode", `{"sessionId":"s-43","modeId":"plan"}`), `{}`)
		a.answer(a.expect("session/prompt"), `{"stopReason":"end_turn"}`)
		rec.wait(t, func() bool { return rec.ends(43) == 1 })
		e := l.(*link).e
		e.mu.Lock()
		preferred := e.preferredMode
		e.mu.Unlock()
		if preferred != "" {
			t.Fatalf("the engine now prefers %q, want its default untouched", preferred)
		}
	})

	t.Run("the bridge's mode is every new session's, and one that does not ask is not taken", func(t *testing.T) {
		rec := &recorder{}
		a := startAgentWith(t, rec, agentOpts{header: map[string]string{"X-AgentRQ-Agent-Mode": "plan"}})
		a.answer(a.expect("initialize"), `{"protocolVersion":1}`)
		a.answer(a.expect("session/new"), cursorSession("idle-1"))
		a.answer(a.expectParams("session/set_mode", `{"sessionId":"idle-1","modeId":"plan"}`), `{}`)
		rec.link(t)
		rec.wait(t, func() bool { return len(rec.modes) > 0 && rec.modes[len(rec.modes)-1].CurrentMode == "plan" })

		rec = &recorder{}
		a = startAgentWith(t, rec, agentOpts{header: map[string]string{"X-AgentRQ-Agent-Mode": "yolo"}})
		a.answer(a.expect("initialize"), `{"protocolVersion":1}`)
		a.answer(a.expect("session/new"), cursorSession("idle-1"))
		l := rec.link(t)
		a.sync(l)
		a.quiet()
		if got := lastMode(rec); got.CurrentMode != "agent" {
			t.Fatalf("mode report was %+v, want the session left in agent", got)
		}
	})

	t.Run("a pick the agent refuses is reported unchanged, and a new session it fails in falls back to one that asks", func(t *testing.T) {
		rec := &recorder{}
		a := startAgent(t, rec)
		l := a.ready(rec, cursorSession("idle-1"))
		l.SetMode(context.Background(), "idle-1", "plan")
		a.fail(a.expect("session/set_mode"), codeInternalError, "no")
		rec.wait(t, func() bool { return len(rec.modes) == 2 })
		if got := lastMode(rec); got.CurrentMode != "agent" {
			t.Fatalf("mode report was %+v, want still agent", got)
		}

		a.turn(rec, l, 42, "idle-1", "end_turn")
		l.DeliverTask(context.Background(), 43, "go")
		a.answer(a.expect("session/new"), `{"sessionId":"s-43","modes":{"currentModeId":"yolo","availableModes":[{"id":"yolo","name":"YOLO"},{"id":"plan","name":"Plan"},{"id":"ask","name":"Ask"}]}}`)
		a.fail(a.expectParams("session/set_mode", `{"sessionId":"s-43","modeId":"plan"}`), codeInternalError, "no")
		a.answer(a.expectParams("session/set_mode", `{"sessionId":"s-43","modeId":"ask"}`), `{}`)
		a.answer(a.expect("session/prompt"), `{"stopReason":"end_turn"}`)
		rec.wait(t, func() bool { p := rec.modes[len(rec.modes)-1]; return p.SessionID == "s-43" && p.CurrentMode == "ask" })
	})

	t.Run("the agent moving its session is reported, and a move out of asking is undone", func(t *testing.T) {
		rec := &recorder{}
		a := startAgent(t, rec)
		a.ready(rec, cursorSession("idle-1"))
		a.update("idle-1", `{"sessionUpdate":"current_mode_update","currentModeId":"plan"}`)
		rec.wait(t, func() bool { return rec.modes[len(rec.modes)-1].CurrentMode == "plan" })
		a.update("idle-1", `{"sessionUpdate":"current_mode_update","currentModeId":"yolo"}`)
		a.answer(a.expectParams("session/set_mode", `{"sessionId":"idle-1","modeId":"ask"}`), `{}`)
		rec.wait(t, func() bool { return rec.modes[len(rec.modes)-1].CurrentMode == "ask" })
		var reports int
		rec.read(func() { reports = len(rec.modes) })
		for range maxModeReenforcements {
			a.update("idle-1", `{"sessionUpdate":"current_mode_update","currentModeId":"yolo"}`)
		}
		for range maxModeReenforcements - 1 {
			a.answer(a.expect("session/set_mode"), `{}`)
		}
		// Each answer lands in its own goroutine, which sync does not wait for: one
		// landing after the next update would overwrite it.
		rec.wait(t, func() bool { return len(rec.modes) == reports+maxModeReenforcements })
		a.update("idle-1", `{"sessionUpdate":"current_mode_update","currentModeId":"yolo"}`) // given up on: reported as it is
		rec.wait(t, func() bool { return rec.modes[len(rec.modes)-1].CurrentMode == "yolo" })
		a.quiet()
	})

	t.Run("/mode lists, switches, names a typo's choices and says when nothing changes", func(t *testing.T) {
		rec := &recorder{}
		var picked int
		a := startAgentWith(t, rec, agentOpts{deps: func(d *EngineDeps) {
			d.OnModeSelect = func(context.Context, int64, string) { rec.mu.Lock(); picked++; rec.mu.Unlock() }
		}})
		l := a.ready(rec, cursorSession("idle-1"))

		l.DeliverTask(context.Background(), 42, " /mode ")
		rec.wait(t, func() bool { return len(rec.replies) == 1 })
		list := "Mode: **Agent**. Switch with `/mode <id>`:\n\n" +
			"- `agent` Agent (current): Full agent capabilities with tool access\n" +
			"- `plan` Plan: Read-only mode for planning\n" +
			"- `ask` Ask: Q&A mode - no edits or command execution"
		if want := "42|" + list; rec.replies[0] != want {
			t.Fatalf("reply was %q, want %q", rec.replies[0], want)
		}

		l.DeliverTask(context.Background(), 42, "/mode PLAN")
		a.answer(a.expectParams("session/set_mode", `{"sessionId":"idle-1","modeId":"plan"}`), `{}`)
		rec.wait(t, func() bool { return len(rec.replies) == 2 })
		if want := "42|Switched to Plan mode."; rec.replies[1] != want || picked != 1 {
			t.Fatalf("reply was %q after %d picks, want %q after one", rec.replies[1], picked, want)
		}

		l.DeliverTask(context.Background(), 42, "/mode plan")
		rec.wait(t, func() bool { return len(rec.replies) == 3 })
		if want := "42|Already in Plan mode."; rec.replies[2] != want {
			t.Fatalf("reply was %q, want %q", rec.replies[2], want)
		}

		l.DeliverTask(context.Background(), 42, "/mode yolo")
		rec.wait(t, func() bool { return len(rec.replies) == 4 })
		if want := "42|No mode is named \"yolo\". Mode: **Plan**. Switch with `/mode <id>`:\n\n" +
			"- `agent` Agent: Full agent capabilities with tool access\n" +
			"- `plan` Plan (current): Read-only mode for planning\n" +
			"- `ask` Ask: Q&A mode - no edits or command execution"; rec.replies[3] != want {
			t.Fatalf("reply was %q, want %q", rec.replies[3], want)
		}

		l.DeliverTask(context.Background(), 42, "/mode ask")
		a.fail(a.expect("session/set_mode"), codeInternalError, "not now")
		rec.wait(t, func() bool { return len(rec.replies) == 5 })
		if want := "42|" + noteAnsweredWithError("not now"); rec.replies[4] != want || picked != 1 {
			t.Fatalf("reply was %q after %d picks, want %q", rec.replies[4], picked, want)
		}
		waitFor(t, func() bool { return rec.turnEnds(42) == 5 })

		a.turn(rec, l, 42, "idle-1", "end_turn") // anything else is a prompt again
	})
}

func TestModeCommandOf(t *testing.T) {
	for content, want := range map[string]struct {
		named string
		ok    bool
	}{
		"/mode":                {"", true},
		"  /mode plan \nwhy":   {"plan", true},
		"/mode plan now":       {"", false},
		"/modes":               {"", false},
		"switch /mode plan":    {"", false},
		"":                     {"", false},
		"/mode\tAccept\n edit": {"Accept", true},
	} {
		named, ok := modeCommandOf(content)
		if named != want.named || ok != want.ok {
			t.Errorf("modeCommandOf(%q) = %q, %v; want %q, %v", content, named, ok, want.named, want.ok)
		}
	}
}

func TestFindMode(t *testing.T) {
	claude := []agentlink.Mode{{ID: "default", Name: "Manual"}, {ID: "acceptEdits", Name: "Accept edits"}, {ID: "plan"}}
	for named, want := range map[string]string{"manual": "default", "DEFAULT": "default", "acceptedits": "acceptEdits", "Plan": "plan"} {
		if m, ok := findMode(claude, named); !ok || m.ID != want {
			t.Errorf("findMode(%q) = %+v, %v; want %s", named, m, ok, want)
		}
	}
	if _, ok := findMode(claude, "bypass"); ok {
		t.Error("a mode not offered was found")
	}
	if modeName(claude[2]) != "plan" || modeName(claude[0]) != "Manual" {
		t.Error("a mode without a name is not named by its id")
	}
	if got, want := modeList(claude, ""), "Switch with `/mode <id>`:\n\n- `default` Manual\n- `acceptEdits` Accept edits\n- `plan` plan"; got != want {
		t.Errorf("with no current mode, modeList = %q, want %q", got, want)
	}
	if got := modeList(claude, "bypassPermissions"); !strings.HasPrefix(got, "Mode: **bypassPermissions**.") {
		t.Errorf("a current mode not on offer is not named by its id: %q", got)
	}
}

// A mode listed before any session, by id and name, is held to the rule a
// session's own modes are.
func TestModeAsks(t *testing.T) {
	for _, tc := range []struct {
		id, name string
		want     bool
	}{{"agent", "Agent", true}, {"ask", "Ask", true}, {"bypassPermissions", "Bypass Permissions", false}, {"x", "YOLO", false}} {
		if got := ModeAsks(tc.id, tc.name); got != tc.want {
			t.Errorf("ModeAsks(%q, %q) = %v, want %v", tc.id, tc.name, got, tc.want)
		}
	}
}
