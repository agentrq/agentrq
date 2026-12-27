// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package acpv1

import (
	"context"
	"slices"
	"testing"
)

// restartCounts counts the engine's restart and restore telemetry.
type restartCounts struct{ restarted, failed int }

func withRestartCounts(rec *recorder, n *restartCounts) agentOpts {
	return agentOpts{deps: func(d *EngineDeps) {
		d.OnRestart = func(context.Context, int64, string) { rec.mu.Lock(); n.restarted++; rec.mu.Unlock() }
		d.OnRestoreFail = func(context.Context, int64, string) { rec.mu.Lock(); n.failed++; rec.mu.Unlock() }
	}}
}

// unswitched is a set_config_option answer saying the session is still on
// model-large.
func unswitched(t *testing.T) string {
	return `{"configOptions":` + configOptionsOf(t) + `}`
}

// restarted answers a restart of sess-1 onto model-small: closed, resumed on
// model-large, switched, put back in the mode that asks.
func (a *agent) restarted(t *testing.T) {
	a.t.Helper()
	a.answer(a.expectParams("session/close", `{"sessionId":"sess-1"}`), `{}`)
	a.answer(a.expectParams("session/resume", `{"sessionId":"sess-1","mcpServers":`+workspaceServers+`}`), string(fixture(t, "session_new.response.json")))
	a.answer(a.expectParams("session/set_config_option", `{"sessionId":"sess-1","configId":"model","value":"model-small"}`), `{}`)
	a.answer(a.expectParams("session/set_mode", `{"sessionId":"sess-1","modeId":"read-only"}`), `{}`)
}

func TestRestart(t *testing.T) {
	t.Run("a switch the agent takes live is kept, with no restart", func(t *testing.T) {
		var n restartCounts
		rec := &recorder{}
		a := startAgentWith(t, rec, withRestartCounts(rec, &n))
		l := a.readyAsking(rec)
		a.turn(rec, l, 42, "sess-1", "end_turn")
		l.SetModel(context.Background(), "sess-1", "model", "model-small")
		a.answer(a.expect("session/set_config_option"), `{"configOptions":`+configOptionsOf(t, `"currentValue":"model-large"`, `"currentValue":"model-small"`)+`}`)
		rec.wait(t, func() bool { return rec.kept[42].Model == "model-small" })
		a.sync(l)
		if len(a.backlog) != 0 || n.restarted != 0 {
			t.Fatalf("frames %+v and %d restarts, want neither", a.backlog, n.restarted)
		}
	})

	t.Run("a switch the agent does not take restarts the task's session onto it", func(t *testing.T) {
		var n restartCounts
		rec := &recorder{}
		a := startAgentWith(t, rec, withRestartCounts(rec, &n))
		l := a.readyAsking(rec)
		a.turn(rec, l, 42, "sess-1", "end_turn")
		l.SetModel(context.Background(), "sess-1", "model", "model-small")
		a.answer(a.expect("session/set_config_option"), unswitched(t))
		a.restarted(t)
		rec.wait(t, func() bool { return n.restarted == 1 && len(rec.states) == 2 })
		rec.read(func() {
			if !slices.Equal(rec.states, []string{"42|resuming", "42|ready"}) {
				t.Fatalf("states were %q, want resuming, then ready", rec.states)
			}
			if rec.kept[42].Model != "model-small" || rec.ends(42) != 1 {
				t.Fatalf("kept %+v with %d footers, want model-small and only the turn's footer", rec.kept[42], rec.ends(42))
			}
		})
		a.turn(rec, l, 42, "sess-1", "end_turn") // the task goes on in it
	})

	t.Run("a switch the agent refuses restarts the session too", func(t *testing.T) {
		rec := &recorder{}
		a := startAgent(t, rec)
		l := a.readyAsking(rec)
		a.turn(rec, l, 42, "sess-1", "end_turn")
		l.SetModel(context.Background(), "sess-1", "model", "model-small")
		a.fail(a.expect("session/set_config_option"), codeInvalidParams, "only for a new session")
		a.fail(a.expect("session/close"), codeInternalError, "closed already") // and it is taken up all the same
		a.answer(a.expect("session/resume"), string(fixture(t, "session_new.response.json")))
		a.answer(a.expect("session/set_config_option"), `{}`)
		a.answer(a.expect("session/set_mode"), `{}`)
		rec.wait(t, func() bool { return rec.kept[42].Model == "model-small" })
	})

	t.Run("a level the agent does not take restarts the session onto it", func(t *testing.T) {
		rec := &recorder{}
		a := startAgent(t, rec)
		l := a.readyAsking(rec)
		a.turn(rec, l, 42, "sess-1", "end_turn")
		l.SetEffort(context.Background(), "sess-1", "effort", "low")
		a.answer(a.expect("session/set_config_option"), unswitched(t))
		a.answer(a.expect("session/close"), `{}`)
		a.answer(a.expect("session/resume"), string(fixture(t, "session_new.response.json")))
		a.answer(a.expectParams("session/set_config_option", `{"sessionId":"sess-1","configId":"effort","value":"low"}`), `{}`)
		a.answer(a.expect("session/set_mode"), `{}`)
		rec.wait(t, func() bool { return rec.kept[42].Effort == "low" })
	})

	t.Run("a restart waits for the running turn", func(t *testing.T) {
		var n restartCounts
		rec := &recorder{}
		a := startAgentWith(t, rec, withRestartCounts(rec, &n))
		l := a.readyAsking(rec)
		l.DeliverTask(context.Background(), 42, "go")
		p := a.expect("session/prompt")
		l.SetModel(context.Background(), "sess-1", "model", "model-small")
		a.answer(a.expect("session/set_config_option"), unswitched(t))
		e := l.(*link).e
		waitFor(t, func() bool {
			e.q.mu.Lock()
			defer e.q.mu.Unlock()
			return e.q.chains[42].restarting
		})
		a.sync(l)
		if slices.ContainsFunc(a.backlog, func(m rpcMessage) bool { return m.Method == "session/close" }) {
			t.Fatal("the session was closed during its turn")
		}
		a.answer(p, `{"stopReason":"end_turn"}`)
		a.restarted(t)
		rec.wait(t, func() bool { return n.restarted == 1 })
		a.sync(l)
		if len(a.backlog) != 0 {
			t.Fatalf("frames %+v after the restart, want no second one", a.backlog)
		}
	})

	t.Run("a Stop does not skip a restart queued behind the turn", func(t *testing.T) {
		var n restartCounts
		rec := &recorder{}
		a := startAgentWith(t, rec, withRestartCounts(rec, &n))
		l := a.readyAsking(rec)
		l.DeliverTask(context.Background(), 42, "go")
		p := a.expect("session/prompt")
		l.SetModel(context.Background(), "sess-1", "model", "model-small")
		a.answer(a.expect("session/set_config_option"), unswitched(t))
		a.sync(l)
		l.CancelTask(context.Background(), 42)
		a.expect("session/cancel")
		a.answer(p, `{"stopReason":"cancelled"}`)
		a.restarted(t)
		rec.wait(t, func() bool { return n.restarted == 1 })
	})

	t.Run("a session that cannot be restarted gives way to a new one, and the task is told", func(t *testing.T) {
		var n restartCounts
		rec := &recorder{}
		a := startAgentWith(t, rec, withRestartCounts(rec, &n))
		l := a.readyAsking(rec)
		a.turn(rec, l, 42, "sess-1", "end_turn")
		l.SetModel(context.Background(), "sess-1", "model", "model-small")
		a.answer(a.expect("session/set_config_option"), unswitched(t))
		a.answer(a.expect("session/close"), `{}`)
		a.fail(a.expect("session/resume"), codeNotFound, "session not found")
		a.answer(a.expect("session/new"), `{"sessionId":"sess-2"}`)
		rec.wait(t, func() bool { return n.failed == 1 && len(rec.states) == 2 })
		rec.read(func() {
			if rec.kept[42].SessionID != "sess-2" || !slices.Contains(rec.log, "notice:"+noticeContextLost+"\n\nsession not found") {
				t.Fatalf("kept %+v and the human read %q, want sess-2 and the notice", rec.kept[42], rec.log)
			}
		})
		a.turn(rec, l, 42, "sess-2", "end_turn")
	})

	t.Run("a restart cut off by the agent exiting posts nothing", func(t *testing.T) {
		rec := &recorder{}
		a := startAgent(t, rec)
		l := a.readyAsking(rec)
		a.turn(rec, l, 42, "sess-1", "end_turn")
		l.SetModel(context.Background(), "sess-1", "model", "model-small")
		a.answer(a.expect("session/set_config_option"), unswitched(t))
		a.answer(a.expect("session/close"), `{}`)
		a.expect("session/resume")
		a.control(`{"agentrqBridge":"exit","code":1}`)
		rec.wait(t, func() bool { return len(rec.detached) == 1 && len(rec.states) == 2 })
		rec.read(func() {
			if slices.ContainsFunc(rec.log, func(s string) bool { return s != "usage:" }) {
				t.Fatalf("the human read %q, want only the turn's footer", rec.log)
			}
		})
	})

	// The engine's preferred model is the last pick on any session: a
	// restart puts a task back on its own picks, never another task's.
	t.Run("a restart keeps the task's own model when another task's was picked last", func(t *testing.T) {
		rec := &recorder{}
		a := startAgent(t, rec)
		l := a.readyAsking(rec)
		a.turn(rec, l, 42, "sess-1", "end_turn")
		l.DeliverTask(context.Background(), 43, "go")
		a.answer(a.expect("session/new"), `{"sessionId":"sess-2","configOptions":`+configOptionsOf(t)+`}`)
		a.answer(a.expect("session/prompt"), `{"stopReason":"end_turn"}`)
		rec.wait(t, func() bool { return rec.ends(43) == 1 })
		l.SetModel(context.Background(), "sess-2", "model", "model-small") // task 43's pick, taken live
		a.answer(a.expectParams("session/set_config_option", `{"sessionId":"sess-2","configId":"model","value":"model-small"}`), `{}`)
		rec.wait(t, func() bool { return rec.kept[43].Model == "model-small" })
		l.SetEffort(context.Background(), "sess-1", "effort", "low") // task 42's, not taken live
		a.answer(a.expect("session/set_config_option"), unswitched(t))
		a.answer(a.expect("session/close"), `{}`)
		a.answer(a.expect("session/resume"), string(fixture(t, "session_new.response.json")))
		a.answer(a.expectParams("session/set_config_option", `{"sessionId":"sess-1","configId":"effort","value":"low"}`), `{}`)
		a.answer(a.expect("session/set_mode"), `{}`)
		rec.wait(t, func() bool { return rec.kept[42].Effort == "low" })
		rec.read(func() {
			if rec.kept[42].Model != "model-large" {
				t.Fatalf("task 42 was kept on %q, want its own model-large", rec.kept[42].Model)
			}
		})
	})

	t.Run("a session with no task is never restarted, nor one an agent cannot restore", func(t *testing.T) {
		rec := &recorder{}
		a := startAgent(t, rec)
		l := a.readyAsking(rec)
		l.SetModel(context.Background(), "sess-1", "model", "model-small") // the idle session
		a.answer(a.expect("session/set_config_option"), unswitched(t))
		a.sync(l)
		if len(a.backlog) != 0 {
			t.Fatalf("frames %+v, want no restart of the idle session", a.backlog)
		}

		rec = &recorder{}
		a = startAgent(t, rec)
		a.answer(a.expect("initialize"), `{"protocolVersion":1,"agentInfo":{"name":"example-agent"}}`)
		a.answer(a.expect("session/new"), string(fixture(t, "session_new.response.json")))
		a.answer(a.expect("session/set_mode"), `{}`)
		l = rec.link(t)
		rec.wait(t, func() bool { return rec.offers >= 1 })
		a.turn(rec, l, 42, "sess-1", "end_turn")
		l.SetModel(context.Background(), "sess-1", "model", "model-small")
		a.answer(a.expect("session/set_config_option"), unswitched(t))
		a.sync(l)
		if len(a.backlog) != 0 {
			t.Fatalf("frames %+v, want no restart by an agent that cannot restore", a.backlog)
		}
	})

	t.Run("a restart for a task whose session has gone does nothing", func(t *testing.T) {
		rec := &recorder{}
		a := startAgent(t, rec)
		l := a.ready(rec, `{"sessionId":"idle-1"}`)
		l.(*link).e.restartSession(99)
		rec.read(func() {
			if len(rec.states) != 0 {
				t.Fatalf("states %q, want none", rec.states)
			}
		})
	})
}

func TestRestartQueue(t *testing.T) {
	t.Run("switches during a turn make one restart, after it", func(t *testing.T) {
		started := make(chan delivery, 4)
		q := newTurnQueue(func(d delivery) { started <- d }, func() {})
		q.deliver(1, "go", "", nil)
		<-started
		q.restartAfter(1)
		q.restartAfter(1)
		q.finish(1)
		if d := <-started; !d.restart {
			t.Fatalf("started %+v, want the restart", d)
		}
		q.finish(1)
		select {
		case d := <-started:
			t.Fatalf("started %+v, want one restart only", d)
		default:
		}
	})

	t.Run("a restart starts at once when the slot is free, and a switch after it starts queues another", func(t *testing.T) {
		started := make(chan delivery, 4)
		q := newTurnQueue(func(d delivery) { started <- d }, func() {})
		q.restartAfter(1)
		if d := <-started; !d.restart || d.taskID != 1 {
			t.Fatalf("started %+v, want task 1's restart", d)
		}
		q.restartAfter(1) // the first has started: this one waits behind it
		q.restartAfter(1) // and this is the same one
		q.finish(1)
		if d := <-started; !d.restart {
			t.Fatalf("started %+v, want the second restart", d)
		}
		q.finish(1)
		select {
		case d := <-started:
			t.Fatalf("started %+v, want nothing more", d)
		default:
		}
	})
}

func TestSwitchWithoutRestart(t *testing.T) {
	t.Run("a model the session does not offer restarts nothing", func(t *testing.T) {
		var n restartCounts
		rec := &recorder{}
		a := startAgentWith(t, rec, withRestartCounts(rec, &n))
		l := a.readyAsking(rec)
		a.turn(rec, l, 42, "sess-1", "end_turn")
		var reports int
		rec.read(func() { reports = len(rec.models) })
		l.SetModel(context.Background(), "sess-1", "model", "model-unknown")
		rec.wait(t, func() bool { return len(rec.models) > reports })
		a.quiet()
		rec.read(func() {
			if n.restarted != 0 || len(rec.states) != 0 {
				t.Fatalf("%d restarts and states %q, want neither", n.restarted, rec.states)
			}
		})
	})

	t.Run("a level the session does not offer restarts nothing", func(t *testing.T) {
		var n restartCounts
		rec := &recorder{}
		a := startAgentWith(t, rec, withRestartCounts(rec, &n))
		l := a.readyAsking(rec)
		a.turn(rec, l, 42, "sess-1", "end_turn")
		var reports int
		rec.read(func() { reports = len(rec.effort) })
		l.SetEffort(context.Background(), "sess-1", "effort", "unknown")
		rec.wait(t, func() bool { return len(rec.effort) > reports })
		a.quiet()
		rec.read(func() {
			if n.restarted != 0 || len(rec.states) != 0 {
				t.Fatalf("%d restarts and states %q, want neither", n.restarted, rec.states)
			}
		})
	})

	t.Run("a level the agent refuses restarts the session onto it", func(t *testing.T) {
		rec := &recorder{}
		a := startAgent(t, rec)
		l := a.readyAsking(rec)
		a.turn(rec, l, 42, "sess-1", "end_turn")
		l.SetEffort(context.Background(), "sess-1", "effort", "low")
		a.fail(a.expect("session/set_config_option"), codeInvalidParams, "only for a new session")
		a.answer(a.expect("session/close"), `{}`)
		a.answer(a.expect("session/resume"), string(fixture(t, "session_new.response.json")))
		a.answer(a.expectParams("session/set_config_option", `{"sessionId":"sess-1","configId":"effort","value":"low"}`), `{}`)
		a.answer(a.expect("session/set_mode"), `{}`)
		rec.wait(t, func() bool { return rec.kept[42].Effort == "low" })
	})

	t.Run("only an answer from the agent can call for a restart", func(t *testing.T) {
		if got := switchAnswered(&rpcError{Code: codeInvalidParams, Message: "only for a new session"}); got != switchRefused {
			t.Fatalf("an error answer gave %v, want switchRefused", got)
		}
		if got := switchAnswered(context.DeadlineExceeded); got != switchFailed {
			t.Fatalf("no answer gave %v, want switchFailed", got)
		}
	})

	t.Run("a second restart keeps the model the first one was for", func(t *testing.T) {
		var n restartCounts
		rec := &recorder{}
		a := startAgentWith(t, rec, withRestartCounts(rec, &n))
		l := a.readyAsking(rec)
		a.turn(rec, l, 42, "sess-1", "end_turn")
		l.SetModel(context.Background(), "sess-1", "model", "model-small")
		a.answer(a.expect("session/set_config_option"), unswitched(t))
		// Restarted, and the agent still reports model-large.
		a.answer(a.expect("session/close"), `{}`)
		a.answer(a.expect("session/resume"), string(fixture(t, "session_new.response.json")))
		a.answer(a.expectParams("session/set_config_option", `{"sessionId":"sess-1","configId":"model","value":"model-small"}`), unswitched(t))
		a.answer(a.expect("session/set_mode"), `{}`)
		rec.wait(t, func() bool { return n.restarted == 1 })
		l.SetEffort(context.Background(), "sess-1", "effort", "low")
		a.answer(a.expect("session/set_config_option"), unswitched(t))
		a.answer(a.expect("session/close"), `{}`)
		a.answer(a.expect("session/resume"), string(fixture(t, "session_new.response.json")))
		a.answer(a.expectParams("session/set_config_option", `{"sessionId":"sess-1","configId":"model","value":"model-small"}`), `{}`)
		a.answer(a.expectParams("session/set_config_option", `{"sessionId":"sess-1","configId":"effort","value":"low"}`), `{}`)
		a.answer(a.expect("session/set_mode"), `{}`)
		rec.wait(t, func() bool {
			return n.restarted == 2 && rec.kept[42].Model == "model-small" && rec.kept[42].Effort == "low"
		})
	})
}
