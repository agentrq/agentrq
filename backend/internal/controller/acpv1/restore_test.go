// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package acpv1

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/internal/controller/agentlink"
)

const (
	// workspaceServers is the mcpServers every session request carries;
	// expectParams takes the session's own name out of it.
	workspaceServers = `[{"type":"http","name":"agentrq-workspace","url":"https://agentrq.test/mcp/ws1","headers":[{"name":"Authorization","value":"Bearer t"},{"name":"X-AgentRQ-Session","value":"<session>"}]}]`
	// loadOnlyInit is an agent that can load a session but not resume one.
	loadOnlyInit = `{"protocolVersion":1,"agentCapabilities":{"loadSession":true,"mcpCapabilities":{"http":true}},"agentInfo":{"name":"example-agent"}}`
)

// restoreCounts counts the engine's restore telemetry.
type restoreCounts struct{ restored, failed int }

func withRestoreCounts(rec *recorder, n *restoreCounts) agentOpts {
	return agentOpts{deps: func(d *EngineDeps) {
		d.OnRestore = func(context.Context, int64, string) { rec.mu.Lock(); n.restored++; rec.mu.Unlock() }
		d.OnRestoreFail = func(context.Context, int64, string) { rec.mu.Lock(); n.failed++; rec.mu.Unlock() }
	}}
}

// readyWith is ready with the agent's own initialize answer.
func (a *agent) readyWith(rec *recorder, initialize, sessionNew string) agentlink.Link {
	a.t.Helper()
	a.answer(a.expect("initialize"), initialize)
	a.answer(a.expect("session/new"), sessionNew)
	l := rec.link(a.t)
	rec.wait(a.t, func() bool { return rec.offers >= 1 })
	return l
}

func keptFor(taskID int64, k agentlink.Session) map[int64]agentlink.Session {
	return map[int64]agentlink.Session{taskID: k}
}

func TestRestore(t *testing.T) {
	t.Run("a task's session is kept with the agent's name, model and level", func(t *testing.T) {
		rec := &recorder{}
		a := startAgent(t, rec)
		l := a.readyAsking(rec)
		a.turn(rec, l, 42, "sess-1", "end_turn")
		rec.read(func() {
			want := agentlink.Session{Agent: "example-agent", SessionID: "sess-1", Model: "model-large", Effort: "high"}
			if rec.kept[42] != want {
				t.Fatalf("kept %+v, want %+v", rec.kept[42], want)
			}
		})
	})

	t.Run("a task's kept session is resumed, and the idle session stays for the next task", func(t *testing.T) {
		var n restoreCounts
		rec := &recorder{kept: keptFor(42, agentlink.Session{Agent: "example-agent", SessionID: "old-1"})}
		a := startAgentWith(t, rec, withRestoreCounts(rec, &n))
		l := a.ready(rec, `{"sessionId":"idle-1"}`)
		l.DeliverTask(context.Background(), 42, "go")
		a.answer(a.expectParams("session/resume", `{"sessionId":"old-1","mcpServers":`+workspaceServers+`}`), `{}`)
		a.answer(a.expectParams("session/prompt", `{"sessionId":"old-1","prompt":[{"type":"text","text":"go"}]}`), `{"stopReason":"end_turn"}`)
		rec.wait(t, func() bool { return rec.ends(42) == 1 && n.restored == 1 })
		e := l.(*link).e
		e.mu.Lock()
		idle := e.idle
		e.mu.Unlock()
		if idle == nil || idle.id != "idle-1" {
			t.Fatalf("the idle session was %+v, want idle-1 still waiting", idle)
		}
		rec.read(func() {
			if n.failed != 0 || rec.kept[42].SessionID != "old-1" {
				t.Fatalf("failed %d, kept %+v; want none failed and old-1 kept", n.failed, rec.kept[42])
			}
		})
	})

	t.Run("a load's replay is dropped, and what the session is now still applies", func(t *testing.T) {
		rec := &recorder{kept: keptFor(42, agentlink.Session{Agent: "example-agent", SessionID: "old-1"})}
		a := startAgent(t, rec)
		l := a.readyWith(rec, loadOnlyInit, `{"sessionId":"idle-1"}`)
		l.DeliverTask(context.Background(), 42, "go")
		load := a.expectParams("session/load", `{"sessionId":"old-1","mcpServers":`+workspaceServers+`}`)
		a.chunk("old-1", "agent_thought_chunk", "Old thought")
		a.chunk("old-1", "agent_message_chunk", "Old answer")
		a.update("old-1", `{"sessionUpdate":"tool_call","toolCallId":"c1","title":"Read file","status":"completed"}`)
		a.update("old-1", `{"sessionUpdate":"tool_call_update","toolCallId":"c1","status":"completed"}`)
		a.update("old-1", `{"sessionUpdate":"plan","entries":[{"content":"Old step","priority":"high","status":"completed"}]}`)
		a.update("old-1", `{"sessionUpdate":"available_commands_update","availableCommands":[{"name":"review","description":"Review the change"}]}`)
		a.answer(load, `{}`)
		p := a.expect("session/prompt")
		a.chunk("old-1", "agent_message_chunk", "New answer")
		a.answer(p, `{"stopReason":"end_turn"}`)
		rec.wait(t, func() bool { return rec.ends(42) == 1 })
		rec.read(func() {
			if !slices.Equal(rec.log, []string{"reply:New answer", "usage:"}) {
				t.Fatalf("the human read %q, want only this turn's answer and footer", rec.log)
			}
			if len(rec.toolCalls) != 0 {
				t.Fatalf("recorded calls %+v from the replay, want none", rec.toolCalls)
			}
			last := rec.commands[len(rec.commands)-1]
			if last.SessionID != "old-1" || len(last.Commands) == 0 || last.Commands[0].Name != "review" {
				t.Fatalf("last commands were %+v, want the restored session's review", last)
			}
		})
	})

	t.Run("a task whose session cannot be taken up again goes on in a new one, and is told", func(t *testing.T) {
		var n restoreCounts
		rec := &recorder{kept: keptFor(42, agentlink.Session{Agent: "example-agent", SessionID: "old-1"})}
		a := startAgentWith(t, rec, withRestoreCounts(rec, &n))
		l := a.ready(rec, `{"sessionId":"idle-1"}`)
		l.DeliverTask(context.Background(), 42, "go")
		a.fail(a.expect("session/resume"), codeNotFound, "session not found")
		a.answer(a.expectParams("session/prompt", `{"sessionId":"idle-1","prompt":[{"type":"text","text":"go"}]}`), `{"stopReason":"end_turn"}`)
		rec.wait(t, func() bool { return rec.ends(42) == 1 })
		rec.read(func() {
			if !slices.Equal(rec.log, []string{"notice:" + noticeContextLost + "\n\nsession not found", "usage:"}) {
				t.Fatalf("the human read %q, want the notice, then the footer", rec.log)
			}
			if n.failed != 1 || n.restored != 0 || rec.kept[42].SessionID != "idle-1" {
				t.Fatalf("failed %d restored %d kept %+v; want one failure and idle-1 kept", n.failed, n.restored, rec.kept[42])
			}
		})
		if e := l.(*link).e; e.sessionByID("old-1") != nil {
			t.Fatal("the session that could not be taken up is still registered")
		}
	})

	t.Run("another agent's session is not taken up", func(t *testing.T) {
		rec := &recorder{kept: keptFor(42, agentlink.Session{Agent: "other-agent", SessionID: "old-1"})}
		a := startAgent(t, rec)
		l := a.ready(rec, `{"sessionId":"idle-1"}`)
		a.turn(rec, l, 42, "idle-1", "end_turn")
		rec.read(func() {
			if slices.ContainsFunc(rec.log, func(s string) bool { return s != "usage:" }) {
				t.Fatalf("the human read %q, want no notice", rec.log)
			}
		})
	})

	t.Run("an agent that can neither resume nor load is never looked up, nor kept", func(t *testing.T) {
		old := agentlink.Session{Agent: "example-agent", SessionID: "old-1"}
		rec := &recorder{kept: keptFor(42, old)}
		a := startAgent(t, rec)
		l := a.readyWith(rec, `{"protocolVersion":1,"agentInfo":{"name":"example-agent"}}`, `{"sessionId":"idle-1"}`)
		a.turn(rec, l, 42, "idle-1", "end_turn")
		rec.read(func() {
			if rec.keptReads != 0 || rec.kept[42] != old {
				t.Fatalf("read %d kept sessions and kept %+v, want none read and %+v untouched", rec.keptReads, rec.kept[42], old)
			}
		})
	})

	t.Run("a session taken up again goes back onto the task's model and level", func(t *testing.T) {
		rec := &recorder{kept: keptFor(42, agentlink.Session{Agent: "example-agent", SessionID: "old-1", Model: "model-small", Effort: "low"})}
		a := startAgent(t, rec)
		l := a.ready(rec, `{"sessionId":"idle-1"}`)
		l.DeliverTask(context.Background(), 42, "go")
		a.answer(a.expect("session/resume"), string(fixture(t, "session_new.response.json")))
		a.answer(a.expectParams("session/set_config_option", `{"sessionId":"old-1","configId":"model","value":"model-small"}`), `{}`)
		a.answer(a.expectParams("session/set_config_option", `{"sessionId":"old-1","configId":"effort","value":"low"}`), `{}`)
		a.answer(a.expectParams("session/set_mode", `{"sessionId":"old-1","modeId":"read-only"}`), `{}`)
		a.answer(a.expect("session/prompt"), `{"stopReason":"end_turn"}`)
		rec.wait(t, func() bool { return rec.ends(42) == 1 })
		rec.read(func() {
			want := agentlink.Session{Agent: "example-agent", SessionID: "old-1", Model: "model-small", Effort: "low"}
			if rec.kept[42] != want {
				t.Fatalf("kept %+v, want %+v", rec.kept[42], want)
			}
		})
	})

	t.Run("an evicted session the agent can restore is closed, and its task takes it up again", func(t *testing.T) {
		shrink(t, &maxSessions, 2)
		rec := &recorder{}
		a := startAgent(t, rec)
		l := a.ready(rec, `{"sessionId":"s-1"}`)
		a.turn(rec, l, 1, "s-1", "end_turn")
		l.DeliverTask(context.Background(), 2, "go")
		a.answer(a.expect("session/new"), `{"sessionId":"s-2"}`)
		a.answer(a.expect("session/prompt"), `{"stopReason":"end_turn"}`)
		rec.wait(t, func() bool { return rec.ends(2) == 1 })
		l.DeliverTask(context.Background(), 3, "go")
		a.answer(a.expect("session/new"), `{"sessionId":"s-3"}`) // evicts s-1
		a.answer(a.expectParams("session/close", `{"sessionId":"s-1"}`), `{}`)
		a.answer(a.expectParams("session/prompt", `{"sessionId":"s-3","prompt":[{"type":"text","text":"go"}]}`), `{"stopReason":"end_turn"}`)
		rec.wait(t, func() bool { return rec.ends(3) == 1 })
		rec.read(func() {
			if rec.kept[1].SessionID != "s-1" {
				t.Fatalf("kept %+v for the evicted task, want s-1 still kept", rec.kept[1])
			}
		})
		l.DeliverTask(context.Background(), 1, "again")
		a.answer(a.expectParams("session/resume", `{"sessionId":"s-1","mcpServers":`+workspaceServers+`}`), `{}`)
		a.expectParams("session/prompt", `{"sessionId":"s-1","prompt":[{"type":"text","text":"again"}]}`)
	})

	t.Run("a model or level the human picks is kept for the task", func(t *testing.T) {
		rec := &recorder{}
		a := startAgent(t, rec)
		l := a.readyAsking(rec)
		a.turn(rec, l, 42, "sess-1", "end_turn")
		l.SetModel(context.Background(), "sess-1", "model", "model-small")
		a.answer(a.expect("session/set_config_option"), `{}`)
		rec.wait(t, func() bool { return rec.kept[42].Model == "model-small" })
		l.SetEffort(context.Background(), "sess-1", "effort", "low")
		a.answer(a.expect("session/set_config_option"), `{}`)
		rec.wait(t, func() bool { return rec.kept[42].Effort == "low" })
	})

	t.Run("a session that cannot be read is no reason for a new one", func(t *testing.T) {
		shrink(t, &readWait, time.Millisecond)
		rec := &recorder{kept: keptOld(), failures: map[string]int{"AgentSession": 3}}
		a := startAgent(t, rec)
		l := a.readyAsking(rec)
		l.DeliverTask(context.Background(), 42, "go")
		a.answer(a.expectParams("session/resume", `{"sessionId":"old-1","mcpServers":`+workspaceServers+`}`), `{}`)
		a.expectPrompt("old-1", "go")
	})

	t.Run("nor one that is not read for long", func(t *testing.T) {
		shrink(t, &readWait, time.Millisecond)
		shrink(t, &readMost, 10*time.Millisecond)
		rec := &recorder{kept: keptOld(), failures: map[string]int{"AgentSession": 1 << 30}}
		l := startAgent(t, rec).readyAsking(rec)
		l.DeliverTask(context.Background(), 42, "go")
		// Not the database's own error, which may name its host and user.
		rec.wait(t, func() bool {
			return slices.Equal(rec.replies, []string{"42|" + noteAnsweredWithError(string(errSessionUnread))})
		})
	})

	t.Run("a restore cut off by the connection ending gives up without a notice", func(t *testing.T) {
		ctx, stop := context.WithCancel(context.Background())
		stop()
		rec := &recorder{kept: keptFor(42, agentlink.Session{Agent: "agent-a", SessionID: "old-1"})}
		e := &engineV1{c: newConnection("A", 100, "user-1", bridgeMeta{}), ctx: ctx, stop: stop, lim: currentLimits(),
			updates: make(chan update), sessions: newSessionSet(), ws: rec, cause: errPeerClosed,
			caps: agentCapabilities{LoadSession: true}, agent: agentlink.IdentityReport{Name: "agent-a"}}
		e.peer = newPeer(e.c.Send, e)
		if _, _, err := e.sessionFor(context.Background(), 42); !errors.Is(err, errPeerClosed) {
			t.Fatalf("sessionFor returned %v, want %v", err, errPeerClosed)
		}
		rec.read(func() {
			if len(rec.telemetry) != 0 {
				t.Fatalf("posted %+v, want nothing", rec.telemetry)
			}
		})
	})

	t.Run("a restore request lists no MCP servers as an empty list", func(t *testing.T) {
		b, _ := restoreSessionRequest{SessionID: "s"}.MarshalJSON()
		if string(b) != `{"sessionId":"s","mcpServers":[]}` {
			t.Fatalf("marshalled %s", b)
		}
	})
}

func TestSessionSetKeepsIdle(t *testing.T) {
	ss := newSessionSet()
	idle := &session{id: "idle"}
	ss.add(idle)
	ss.add(&session{id: "a", taskID: 1})
	ss.add(&session{id: "b", taskID: 2})
	out := ss.evict(1)
	if len(out) != 2 || ss.byID["idle"] != idle {
		t.Fatalf("evicted %d and kept %v, want both task sessions gone and the idle one kept", len(out), ss.byID)
	}
}

func TestUnnamedAgentKeepsNoSessions(t *testing.T) {
	rec := &recorder{cut: cutOff(42), kept: keptFor(42, agentlink.Session{SessionID: "old-1"})}
	a := startAgent(t, rec)
	l := a.readyWith(rec, `{"protocolVersion":1,"agentCapabilities":{"loadSession":true,"sessionCapabilities":{"close":{},"resume":{}}}}`, `{"sessionId":"idle-1"}`)
	a.turn(rec, l, 42, "idle-1", "end_turn") // in the idle session: another unnamed agent's is not taken up
	rec.read(func() {
		if rec.keptReads != 0 || rec.kept[42].SessionID != "old-1" || len(rec.turnMarks) != 0 || rec.cutAsked != "" {
			t.Fatalf("read %d, kept %+v, marked %q, asked about %q; want nothing kept, marked or carried on",
				rec.keptReads, rec.kept[42], rec.turnMarks, rec.cutAsked)
		}
	})
}
