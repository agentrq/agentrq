// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package acpv1

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/internal/controller/agentlink"
)

func TestCarryOn(t *testing.T) {
	t.Run("a turn is marked started before its prompt and ended with it", func(t *testing.T) {
		rec := &recorder{}
		a := startAgent(t, rec)
		l := a.ready(rec, `{"sessionId":"idle-1"}`)
		a.turn(rec, l, 42, "idle-1", "end_turn", func() {
			rec.read(func() {
				if !slices.Equal(rec.turnMarks, []string{"42|true"}) {
					t.Errorf("marks during the turn were %q, want it started", rec.turnMarks)
				}
			})
		})
		rec.read(func() {
			if !slices.Equal(rec.turnMarks, []string{"42|true", "42|false"}) {
				t.Fatalf("marks were %q, want started, then ended", rec.turnMarks)
			}
		})
	})

	t.Run("a turn the agent's exit cuts off stays marked", func(t *testing.T) {
		rec := &recorder{}
		a := startAgent(t, rec)
		l := a.ready(rec, `{"sessionId":"idle-1"}`)
		l.DeliverTask(context.Background(), 42, "go")
		a.expect("session/prompt")
		a.control(`{"agentrqBridge":"exit","code":1}`)
		rec.wait(t, func() bool { return len(rec.detached) == 1 })
		rec.read(func() {
			if !slices.Equal(rec.turnMarks, []string{"42|true"}) {
				t.Fatalf("marks were %q, want it left started", rec.turnMarks)
			}
		})
	})

	t.Run("a new connection carries the cut turns on, in the restored session, with nothing in the chat", func(t *testing.T) {
		rec := &recorder{cut: cutOff(42), kept: keptFor(42, agentlink.Session{Agent: "example-agent", SessionID: "old-1"})}
		a := startAgent(t, rec)
		a.answer(a.expect("initialize"), string(fixture(t, "initialize.response.json")))
		a.answer(a.expect("session/new"), `{"sessionId":"idle-1"}`)
		a.answer(a.expectParams("session/resume", `{"sessionId":"old-1","mcpServers":`+workspaceServers+`}`), `{}`)
		p := a.expectPrompt("old-1", carryOnAlone)
		a.chunk("old-1", "agent_message_chunk", "Back on it.")
		a.answer(p, `{"stopReason":"end_turn"}`)
		rec.wait(t, func() bool { return rec.ends(42) == 1 })
		rec.read(func() {
			if rec.cutAsked != "example-agent" || !slices.Equal(rec.log, []string{"reply:Back on it.", "usage:"}) {
				t.Fatalf("asked about %q and the human read %q, want example-agent's cut turns and only the agent's answer", rec.cutAsked, rec.log)
			}
			// No message starts it, so the composer knows of it only by this.
			if len(rec.turnStarts) != 1 || rec.turnStarts[0].TaskID != b62(42) {
				t.Fatalf("turn starts were %+v, want the carrying on's", rec.turnStarts)
			}
		})
		// The mark stays until the carrying on ends, which clears it.
		rec.read(func() {
			if !slices.Equal(rec.turnMarks, []string{"42|false"}) || len(rec.cut) != 0 {
				t.Fatalf("marks were %q with %+v still cut, want it cleared by the turn's end alone", rec.turnMarks, rec.cut)
			}
		})
	})

	t.Run("an agent that cannot take a session up again marks no turns and carries nothing on", func(t *testing.T) {
		rec := &recorder{cut: cutOff(42)}
		a := startAgent(t, rec)
		l := a.readyWith(rec, `{"protocolVersion":1,"agentInfo":{"name":"example-agent"}}`, `{"sessionId":"idle-1"}`)
		a.turn(rec, l, 7, "idle-1", "end_turn")
		rec.read(func() {
			if rec.cutAsked != "" || len(rec.turnMarks) != 0 {
				t.Fatalf("asked about %q and marked %q, want neither", rec.cutAsked, rec.turnMarks)
			}
		})
	})
}

// cutOff is one cut turn per task, heard in and none carried on yet.
func cutOff(taskIDs ...int64) []agentlink.CutTurn {
	var cut []agentlink.CutTurn
	for _, id := range taskIDs {
		cut = append(cut, agentlink.CutTurn{TaskID: id, Heard: true})
	}
	return cut
}

// expectPrompt is the next prompt, checked to be text in sessionID.
func (a *agent) expectPrompt(sessionID, text string) rpcMessage {
	a.t.Helper()
	m := a.expect("session/prompt")
	var p promptRequest
	if err := json.Unmarshal(m.Params, &p); err != nil || p.SessionID != sessionID || len(p.Prompt) != 1 || p.Prompt[0].Text != text {
		a.t.Fatalf("prompted %s, want %q in %s", m.Params, text, sessionID)
	}
	return m
}

// back connects the agent again to the workspace rec keeps, as after a cut.
func back(t *testing.T, rec *recorder) *agent {
	t.Helper()
	a := startAgent(t, rec)
	a.answer(a.expect("initialize"), string(fixture(t, "initialize.response.json")))
	a.answer(a.expect("session/new"), `{"sessionId":"idle-1"}`)
	return a
}

// carryOnAlone is what carries task 42 on when nothing was written meanwhile.
var carryOnAlone = fmt.Sprintf(carryOnPrompt, b62(42)) + nothingMissed

// carriedOn is back with the cut turn of task 42 handed over in its session.
func carriedOn(t *testing.T, rec *recorder) (*agent, rpcMessage) {
	t.Helper()
	a := back(t, rec)
	a.answer(a.expectParams("session/resume", `{"sessionId":"old-1","mcpServers":`+workspaceServers+`}`), `{}`)
	return a, a.expectPrompt("old-1", carryOnAlone)
}

func keptOld() map[int64]agentlink.Session {
	return keptFor(42, agentlink.Session{Agent: "example-agent", SessionID: "old-1"})
}

func TestCarryOnAfterEveryCut(t *testing.T) {
	// The account moves to one server, then to another seconds later.
	t.Run("a carrying on that a server cuts off too is carried on by the next", func(t *testing.T) {
		for name, cutOffBy := range map[string]func(a *agent){
			"account moved":   func(a *agent) { a.hub.CloseAccount("user-1", "the account moved to another instance") },
			"server shutdown": func(a *agent) { a.hub.CloseAll("the server is shutting down") },
		} {
			t.Run(name, func(t *testing.T) {
				rec := &recorder{cut: cutOff(42), kept: keptOld()}
				for i := range 3 {
					a, _ := carriedOn(t, rec)
					cutOffBy(a)
					rec.wait(t, func() bool { return len(rec.detached) == i+1 })
				}
				a, p := carriedOn(t, rec)
				a.chunk("old-1", "agent_message_chunk", "Finished.")
				a.answer(p, `{"stopReason":"end_turn"}`)
				rec.wait(t, func() bool { return len(rec.cut) == 0 })
				rec.read(func() {
					if !slices.Contains(rec.log, "reply:Finished.") || len(rec.ended) != 0 {
						t.Fatalf("the human read %q and %v ended, want the task finished and never blocked", rec.log, rec.ended)
					}
				})
			})
		}
	})

	t.Run("tasks still waiting their turn are kept for the next connection", func(t *testing.T) {
		rec := &recorder{cut: cutOff(42, 43), kept: keptOld()}
		a, _ := carriedOn(t, rec)
		a.hub.CloseAccount("user-1", "the account moved to another instance")
		rec.read(func() {
			want := []agentlink.CutTurn{{TaskID: 42, Heard: true, CarryOns: 1, CarriedOnAt: rec.cut[0].CarriedOnAt}, {TaskID: 43, Heard: true}}
			if !slices.Equal(rec.cut, want) {
				t.Fatalf("still cut %+v, want %+v", rec.cut, want)
			}
			// Its new owner may be running 43 already: a footer would end that.
			if rec.ends(42) != 1 || rec.ends(43) != 0 {
				t.Fatalf("%d footers on the running turn's task and %d on the one not started, want 1 and 0", rec.ends(42), rec.ends(43))
			}
		})
	})

	t.Run("an agent that exits while carrying on waits, and the note says so", func(t *testing.T) {
		shrink(t, &carryOnWaits, []time.Duration{400 * time.Millisecond})
		rec := &recorder{cut: cutOff(42), kept: keptOld()}
		a, _ := carriedOn(t, rec)
		a.control(`{"agentrqBridge":"exit","code":1}`)
		rec.wait(t, func() bool { return len(rec.detached) == 1 })
		rec.read(func() {
			if want := []string{"42|" + noteProcessExited + " It carries on by itself in about a minute."}; !slices.Equal(rec.replies, want) {
				t.Fatalf("the human read %q, want %q", rec.replies, want)
			}
			if len(rec.cut) != 1 || rec.cut[0].CarryOns != quickCarryOns {
				t.Fatalf("kept %+v, want the quick carry-ons used up", rec.cut)
			}
		})
		a = back(t, rec)
		a.quiet()
		a.answer(a.expect("session/resume"), `{}`)
		a.expectPrompt("old-1", carryOnAlone)
	})

	t.Run("one cut off by a move too often waits as well, and says why", func(t *testing.T) {
		rec := &recorder{cut: []agentlink.CutTurn{{TaskID: 42, Heard: true, CarryOns: quickCarryOns, CarriedOnAt: time.Now().Add(-2 * time.Hour)}}, kept: keptOld()}
		a, _ := carriedOn(t, rec) // the last one was long ago
		a.hub.CloseAccount("user-1", "the account moved to another instance")
		rec.read(func() {
			if want := []string{"42|" + noteMoved + " It carries on by itself in about 5 minutes."}; !slices.Equal(rec.replies, want) {
				t.Fatalf("the human read %q, want %q", rec.replies, want)
			}
		})
	})

	t.Run("a message meanwhile goes on with the task, and nothing is carried on after it", func(t *testing.T) {
		shrink(t, &carryOnWaits, []time.Duration{200 * time.Millisecond})
		rec := &recorder{cut: []agentlink.CutTurn{{TaskID: 42, Heard: true, CarryOns: quickCarryOns, CarriedOnAt: time.Now()}}, kept: keptOld()}
		a := back(t, rec)
		l := rec.link(t)
		l.DeliverTask(context.Background(), 42, "go on")
		a.answer(a.expect("session/resume"), `{}`)
		p := a.expectPrompt("old-1", "go on")
		time.Sleep(300 * time.Millisecond) // the wait is over during its turn
		a.answer(p, `{"stopReason":"end_turn"}`)
		rec.wait(t, func() bool { return len(rec.cut) == 0 })
		a.quiet()
	})

	t.Run("one that could not be read or counted is looked at again", func(t *testing.T) {
		for name, c := range map[string]struct{ fail, mend func(r *recorder) }{
			"not read":    {func(r *recorder) { r.cutErr = errors.New("database unavailable") }, func(r *recorder) { r.cutErr = nil }},
			"not counted": {func(r *recorder) { r.taken = true }, func(r *recorder) { r.taken = false }},
		} {
			t.Run(name, func(t *testing.T) {
				shrink(t, &carryOnLook, 50*time.Millisecond)
				rec := &recorder{cut: cutOff(42), kept: keptOld()}
				c.fail(rec)
				a := back(t, rec)
				rec.wait(t, func() bool { return rec.cutAsked != "" })
				a.quiet()
				rec.read(func() { c.mend(rec) })
				a.answer(a.expect("session/resume"), `{}`)
				a.expectPrompt("old-1", carryOnAlone)
			})
		}
	})

	t.Run("a message that ends with no turn does not replace the carrying on", func(t *testing.T) {
		shrink(t, &carryOnWaits, []time.Duration{100 * time.Millisecond})
		shrink(t, &carryOnLook, 50*time.Millisecond)
		rec := &recorder{cut: []agentlink.CutTurn{{TaskID: 42, Heard: true, CarryOns: quickCarryOns, CarriedOnAt: time.Now()}}, kept: keptOld()}
		a := startAgent(t, rec)
		a.answer(a.expect("initialize"), string(fixture(t, "initialize.response.json")))
		a.fail(a.expect("session/new"), codeInternalError, "no disk")
		rec.link(t).DeliverTask(context.Background(), 42, "go on")
		resume := a.expect("session/resume")
		time.Sleep(200 * time.Millisecond) // the wait is over while the message holds the task
		a.fail(resume, codeNotFound, "session not found")
		a.fail(a.expect("session/new"), codeInternalError, "no disk")
		a.answer(a.expect("session/resume"), `{}`)
		a.expectPrompt("old-1", carryOnAlone)
	})

	t.Run("one that another server took is left to it, footer and all", func(t *testing.T) {
		rec := &recorder{cut: cutOff(42), kept: keptOld(), taken: true}
		a := back(t, rec)
		rec.wait(t, func() bool { return rec.offers > 0 }) // the queue came free again
		a.quiet()
		rec.read(func() {
			if len(rec.log) != 0 {
				t.Fatalf("the human read %q, want nothing", rec.log)
			}
		})
	})
}

func TestCarryOnWait(t *testing.T) {
	e := &engineV1{lim: currentLimits()}
	for _, c := range []struct {
		carryOns int
		ago      time.Duration
		want     time.Duration
	}{
		{0, 0, 0}, {quickCarryOns - 1, 0, 0},
		{quickCarryOns, 0, time.Minute}, {quickCarryOns + 1, 0, 5 * time.Minute},
		{quickCarryOns + 2, 0, 15 * time.Minute}, {quickCarryOns + 3, 0, time.Hour}, {quickCarryOns + 50, 0, time.Hour},
		{quickCarryOns + 1, 4 * time.Minute, time.Minute}, {quickCarryOns, 2 * time.Minute, -time.Minute},
	} {
		got := e.carryOnWait(agentlink.CutTurn{CarryOns: c.carryOns, CarriedOnAt: time.Now().Add(-c.ago)})
		if d := got - c.want; d > 0 || d < -time.Second {
			t.Errorf("after %d carry-ons, the last %v ago: waits %v, want %v", c.carryOns, c.ago, got, c.want)
		}
	}
}

func TestCarryOnWithoutItsSession(t *testing.T) {
	t.Run("a cut turn whose session cannot be taken up again goes on in a new one, told to read the task", func(t *testing.T) {
		var n restoreCounts
		rec := &recorder{cut: cutOff(42), kept: keptOld()}
		a := startAgentWith(t, rec, withRestoreCounts(rec, &n))
		a.answer(a.expect("initialize"), string(fixture(t, "initialize.response.json")))
		a.answer(a.expect("session/new"), `{"sessionId":"idle-1"}`)
		a.fail(a.expect("session/resume"), codeNotFound, "session not found")
		p := a.expectPrompt("idle-1", fmt.Sprintf(carryOnAfreshPrompt, b62(42)))
		a.answer(p, `{"stopReason":"end_turn"}`)
		rec.wait(t, func() bool { return len(rec.cut) == 0 })
		rec.read(func() {
			if n.failed != 1 || rec.kept[42].SessionID != "idle-1" {
				t.Fatalf("failed %d, kept %+v; want the failure counted and the new session kept", n.failed, rec.kept[42])
			}
		})
	})

	t.Run("one with no session kept goes on in a new one too", func(t *testing.T) {
		rec := &recorder{cut: cutOff(42)}
		a := back(t, rec)
		a.expectPrompt("idle-1", fmt.Sprintf(carryOnAfreshPrompt, b62(42)))
	})

	t.Run("one that gets no session at all is told, and kept for the next connection", func(t *testing.T) {
		rec := &recorder{cut: cutOff(42), kept: keptOld()}
		a := startAgent(t, rec)
		a.answer(a.expect("initialize"), string(fixture(t, "initialize.response.json")))
		a.fail(a.expect("session/new"), codeInternalError, "no disk")
		a.fail(a.expect("session/resume"), codeNotFound, "session not found")
		a.fail(a.expect("session/new"), codeInternalError, "no disk")
		rec.wait(t, func() bool { return rec.ends(42) == 1 })
		rec.read(func() {
			if len(rec.replies) != 1 || len(rec.cut) != 1 || rec.cut[0].CarryOns != 1 {
				t.Fatalf("the human read %q and %+v is cut, want one note and the turn still cut", rec.replies, rec.cut)
			}
		})
	})
}

// Task 42's agent is told what was written while it was away, and only that.
func TestCarryOnWithWhatWasMissed(t *testing.T) {
	started := time.Now().Add(-time.Hour)
	resumed := func(t *testing.T, rec *recorder) promptRequest {
		t.Helper()
		rec.cut, rec.kept = []agentlink.CutTurn{{TaskID: 42, StartedAt: started, Heard: true}}, keptOld()
		a := back(t, rec)
		a.answer(a.expect("session/resume"), `{}`)
		var p promptRequest
		if err := json.Unmarshal(a.expect("session/prompt").Params, &p); err != nil {
			t.Fatal(err)
		}
		return p
	}

	t.Run("every message written since the turn's own was handed over, with its files", func(t *testing.T) {
		before := time.Now()
		rec := &recorder{missed: []agentlink.Message{{Text: "use the new API"}, {Text: "like this", Attachments: []agentlink.Attachment{{Name: "a.png", MimeType: "image/png", URL: "https://files/a.png"}}}}}
		p := resumed(t, rec)
		want := fmt.Sprintf(carryOnPrompt, b62(42)) + missedMessages + "\n\n[Message 1 of 2]\nuse the new API\n\n[Message 2 of 2]\nlike this"
		if len(p.Prompt) != 2 || p.Prompt[0].Text != want || p.Prompt[1].URI != "https://files/a.png" {
			t.Fatalf("prompted %+v, want %q and its file", p.Prompt, want)
		}
		rec.read(func() {
			if !rec.missedAfter.Equal(started) || rec.missedUntil.Before(before) || rec.missedUntil.After(time.Now()) {
				t.Fatalf("asked for %v to %v, want from the turn's start until the carry-on was queued", rec.missedAfter, rec.missedUntil)
			}
		})
	})

	t.Run("told to read the task when they cannot be read", func(t *testing.T) {
		p := resumed(t, &recorder{missedErr: errors.New("database unavailable")})
		if want := fmt.Sprintf(carryOnUnreadPrompt, b62(42)); p.Prompt[0].Text != want {
			t.Fatalf("prompted %q, want %q", p.Prompt[0].Text, want)
		}
	})
}

// A message queued behind another task's turn is marked with when it was
// handed over: one written while it waited is not taken for one it had.
func TestTurnIsMarkedFromItsHandOver(t *testing.T) {
	rec := &recorder{}
	a := startAgent(t, rec)
	l := a.ready(rec, `{"sessionId":"idle-1"}`)
	l.DeliverTask(context.Background(), 42, "go")
	p := a.expect("session/prompt")
	l.DeliverTask(context.Background(), 43, "go")
	handed := time.Now()
	time.Sleep(20 * time.Millisecond)
	a.answer(p, `{"stopReason":"end_turn"}`)
	a.answer(a.expect("session/new"), `{"sessionId":"s-43"}`)
	a.expect("session/prompt")
	rec.read(func() {
		if len(rec.cut) != 1 || rec.cut[0].TaskID != 43 || rec.cut[0].StartedAt.After(handed) {
			t.Fatalf("marked %+v, want 43 from before %v", rec.cut, handed)
		}
	})
}

// An agent that answered nothing may not have what the turn was started with,
// so it reads the task; one that did is heard once a turn.
func TestCarryOnUntilTheAgentIsHeard(t *testing.T) {
	unread := fmt.Sprintf(carryOnUnreadPrompt, b62(42))

	t.Run("a prompt cut off before any answer", func(t *testing.T) {
		rec := &recorder{}
		a := startAgent(t, rec)
		l := a.ready(rec, `{"sessionId":"old-1"}`)
		l.DeliverTask(context.Background(), 42, "now do Y")
		a.expect("session/prompt")
		a.hub.CloseAccount("user-1", "the account moved to another instance")
		rec.wait(t, func() bool { return len(rec.detached) == 1 })

		a = back(t, rec)
		a.answer(a.expect("session/resume"), `{}`)
		a.expectPrompt("old-1", unread)
		a.chunk("old-1", "agent_thought_chunk", "Reading the task.")
		a.chunk("old-1", "agent_message_chunk", "On it.")
		rec.wait(t, func() bool { return len(rec.heard) == 1 })
		a.hub.CloseAccount("user-1", "the account moved to another instance")
		rec.wait(t, func() bool { return len(rec.detached) == 2 })

		a = back(t, rec)
		a.answer(a.expect("session/resume"), `{}`)
		a.expectPrompt("old-1", carryOnAlone)
		rec.read(func() {
			if !slices.Equal(rec.heard, []int64{42}) {
				t.Fatalf("heard %v, want task 42 once", rec.heard)
			}
		})
	})

	t.Run("a new session cut off before it answered", func(t *testing.T) {
		rec := &recorder{cut: cutOff(42), kept: keptOld()}
		a := back(t, rec)
		a.fail(a.expect("session/resume"), codeNotFound, "session not found")
		a.expectPrompt("idle-1", fmt.Sprintf(carryOnAfreshPrompt, b62(42)))
		a.hub.CloseAccount("user-1", "the account moved to another instance")
		rec.wait(t, func() bool { return len(rec.detached) == 1 })

		a = startAgent(t, rec)
		a.answer(a.expect("initialize"), string(fixture(t, "initialize.response.json")))
		a.answer(a.expect("session/new"), `{"sessionId":"idle-2"}`)
		a.answer(a.expect("session/resume"), `{}`)
		a.expectPrompt("idle-1", unread)
	})
}
