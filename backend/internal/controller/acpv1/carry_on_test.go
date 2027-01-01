// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package acpv1

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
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
		p := a.expectPrompt("old-1", carriesOn)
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

// cutOff is one cut turn per task, none carried on yet.
func cutOff(taskIDs ...int64) []agentlink.CutTurn {
	var cut []agentlink.CutTurn
	for _, id := range taskIDs {
		cut = append(cut, agentlink.CutTurn{TaskID: id})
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

// The prompts that carry task 42 on, in its session and in a new one.
var (
	carriesOn       = fmt.Sprintf(carryOnPrompt, b62(42), fmt.Sprintf(taskBelow, b62(42))) + "\n\ntask 42 as it is now"
	carriesOnAfresh = fmt.Sprintf(carryOnAfreshPrompt, b62(42), fmt.Sprintf(taskBelow, b62(42))) + "\n\ntask 42 as it is now"
)

// back connects the agent again to the workspace rec keeps, as after a cut.
func back(t *testing.T, rec *recorder) *agent {
	t.Helper()
	a := startAgent(t, rec)
	a.answer(a.expect("initialize"), string(fixture(t, "initialize.response.json")))
	a.answer(a.expect("session/new"), `{"sessionId":"idle-1"}`)
	return a
}

// carriedOn is back with the cut turn of task 42 handed over in its session.
func carriedOn(t *testing.T, rec *recorder) (*agent, rpcMessage) {
	t.Helper()
	a := back(t, rec)
	a.answer(a.expectParams("session/resume", `{"sessionId":"old-1","mcpServers":`+workspaceServers+`}`), `{}`)
	return a, a.expectPrompt("old-1", carriesOn)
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
			want := []agentlink.CutTurn{{TaskID: 42, CarryOns: 1, CarriedOnAt: rec.cut[0].CarriedOnAt}, {TaskID: 43}}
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
		a.expectPrompt("old-1", carriesOn)
	})

	t.Run("one cut off by a move too often waits as well, and says why", func(t *testing.T) {
		rec := &recorder{cut: []agentlink.CutTurn{{TaskID: 42, CarryOns: quickCarryOns, CarriedOnAt: time.Now().Add(-2 * time.Hour)}}, kept: keptOld()}
		a, _ := carriedOn(t, rec) // the last one was long ago
		a.hub.CloseAccount("user-1", "the account moved to another instance")
		rec.read(func() {
			if want := []string{"42|" + noteMoved + " It carries on by itself in about 5 minutes."}; !slices.Equal(rec.replies, want) {
				t.Fatalf("the human read %q, want %q", rec.replies, want)
			}
		})
	})

	t.Run("one whose task the agent closed is promised nothing", func(t *testing.T) {
		for name, c := range map[string]struct {
			cut     func(*agent)
			replies []string
			moved   []int64
		}{
			"its agent exits":   {cut: func(a *agent) { a.control(`{"agentrqBridge":"exit","code":1}`) }, replies: []string{"42|" + noteProcessExited}},
			"its account moves": {cut: func(a *agent) { a.hub.CloseAccount("user-1", "moved") }, moved: []int64{42}},
		} {
			t.Run(name, func(t *testing.T) {
				rec := &recorder{cut: []agentlink.CutTurn{{TaskID: 42, CarryOns: quickCarryOns, CarriedOnAt: time.Now().Add(-2 * time.Hour)}}, kept: keptOld()}
				a, _ := carriedOn(t, rec)
				rec.read(func() { rec.movedOn = true })
				c.cut(a)
				rec.wait(t, func() bool { return len(rec.detached) == 1 })
				rec.read(func() {
					if !slices.Equal(rec.replies, c.replies) || !slices.Equal(rec.moved, c.moved) {
						t.Fatalf("the human read %q, and %v moved; want %q and %v", rec.replies, rec.moved, c.replies, c.moved)
					}
				})
			})
		}
	})

	t.Run("a message meanwhile goes on with the task, and nothing is carried on after it", func(t *testing.T) {
		shrink(t, &carryOnWaits, []time.Duration{200 * time.Millisecond})
		rec := &recorder{cut: []agentlink.CutTurn{{TaskID: 42, CarryOns: quickCarryOns, CarriedOnAt: time.Now()}}, kept: keptOld()}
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
				if name == "not read" {
					shrink(t, &carryOnUnread, 50*time.Millisecond) // sooner than the next look
				} else {
					shrink(t, &carryOnLook, 50*time.Millisecond)
				}
				rec := &recorder{cut: cutOff(42), kept: keptOld()}
				c.fail(rec)
				a := back(t, rec)
				rec.wait(t, func() bool { return rec.cutAsked != "" })
				a.quiet()
				rec.read(func() { c.mend(rec) })
				a.answer(a.expect("session/resume"), `{}`)
				a.expectPrompt("old-1", carriesOn)
			})
		}
	})

	t.Run("a message that ends with no turn does not replace the carrying on", func(t *testing.T) {
		shrink(t, &carryOnWaits, []time.Duration{100 * time.Millisecond})
		shrink(t, &carryOnLook, 50*time.Millisecond)
		rec := &recorder{cut: []agentlink.CutTurn{{TaskID: 42, CarryOns: quickCarryOns, CarriedOnAt: time.Now()}}, kept: keptOld()}
		a := startAgent(t, rec)
		a.answer(a.expect("initialize"), string(fixture(t, "initialize.response.json")))
		a.fail(a.expect("session/new"), codeInternalError, "no disk")
		rec.link(t).DeliverTask(context.Background(), 42, "go on")
		resume := a.expect("session/resume")
		time.Sleep(200 * time.Millisecond) // the wait is over while the message holds the task
		a.fail(resume, codeNotFound, "session not found")
		a.fail(a.expect("session/new"), codeInternalError, "no disk")
		a.answer(a.expect("session/resume"), `{}`)
		a.expectPrompt("old-1", carriesOn)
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
		p := a.expectPrompt("idle-1", carriesOnAfresh)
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
		a.expectPrompt("idle-1", carriesOnAfresh)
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

func TestCarryOnWhenTheTaskCannotBeRead(t *testing.T) {
	first := fmt.Sprintf(readTaskFirst, b62(42))
	t.Run("in its session", func(t *testing.T) {
		a := back(t, &recorder{cut: cutOff(42), kept: keptOld(), taskErr: errors.New("database unavailable")})
		a.answer(a.expect("session/resume"), `{}`)
		a.expectPrompt("old-1", fmt.Sprintf(carryOnPrompt, b62(42), first))
	})
	t.Run("in a new one", func(t *testing.T) {
		a := back(t, &recorder{cut: cutOff(42), taskErr: errors.New("database unavailable")})
		a.expectPrompt("idle-1", fmt.Sprintf(carryOnAfreshPrompt, b62(42), first))
	})
}

// The workspace leaves notes out of what an agent carrying on is given, and
// knows them by their first words.
func TestNotesStartTheSame(t *testing.T) {
	for _, n := range []string{noteRefusal, noteMaxTokens, noteMaxTurnRequests, noteUnknownPrefix, noteProcessExited, noteConnectionLost, noteRestarted,
		noteGatewayShutDown, noteErrorPrefix, noteLoggedOut, noteSessionEnded, noteMoved} {
		if !strings.HasPrefix(n, agentlink.NotePrefix) {
			t.Errorf("%q does not start with %q", n, agentlink.NotePrefix)
		}
	}
}

// A killed gateway started again finds its dead connection still holding the
// cut turn. The turn is carried on once that connection's grace window is over,
// and only it, as that connection had it: one that ended any other way leaves
// the turn to its own gateway, and other marked turns may run on another server.
func TestCarryOnAfterAnotherLinkIsLost(t *testing.T) {
	// lost is a gateway carrying task 42 on, and a second one that found it so.
	lost := func(t *testing.T, before ...int) (rec *recorder, old, a *agent, gone func()) {
		shrink(t, &carryOnLook, 50*time.Millisecond)
		shrink(t, &graceWindow, 100*time.Millisecond)
		rec = &recorder{cut: cutOff(42), kept: keptOld()}
		for _, n := range before {
			rec.cut[0].CarryOns = n
		}
		old, _ = carriedOn(t, rec)
		held := rec.link(t).ID()
		shrink(t, &graceWindow, time.Minute)
		rec.read(func() { rec.cutHeldBy = held })
		return rec, old, old.again(), func() {
			t.Helper()
			rec.wait(t, func() bool { return slices.Contains(rec.detached, held) })
		}
	}
	ready := func(t *testing.T, a *agent) {
		t.Helper()
		a.answer(a.expect("initialize"), string(fixture(t, "initialize.response.json")))
		a.answer(a.expect("session/new"), `{"sessionId":"idle-2"}`)
	}
	carried := func(t *testing.T, a *agent) {
		t.Helper()
		a.answer(a.expect("session/resume"), `{}`)
		a.expectPrompt("old-1", carriesOn)
		a.quiet()
	}

	t.Run("killed", func(t *testing.T) {
		_, old, a, _ := lost(t)
		ready(t, a)
		a.quiet()
		old.drop()
		carried(t, a)
	})

	for name, end := range map[string]func(rec *recorder, old *agent){
		"started over": func(_ *recorder, old *agent) { old.conn().End(errReplaced) },
		"said goodbye": func(_ *recorder, old *agent) { old.conn().End(errBridgeBye) },
		"killed, its turn taken over on another server": func(rec *recorder, old *agent) {
			rec.read(func() { rec.cut[0].CarryOns++ })
			old.drop()
		},
		"killed, with only another server's turn marked": func(rec *recorder, old *agent) {
			rec.read(func() { rec.cut[0].TaskID = 43 }) // marked at the same moment, as often carried on
			old.drop()
		},
	} {
		t.Run(name, func(t *testing.T) {
			rec, old, a, gone := lost(t)
			ready(t, a)
			a.quiet()
			end(rec, old)
			gone()
			a.quiet()
		})
	}

	// Killed, it said no goodbye: its machine does, before or after the socket
	// is lost, and the grace window (a minute here) is not waited for.
	for name, says := range map[string]func(old *agent, ended func()){
		"killed, as its machine says":            func(old *agent, ended func()) { old.drop(); old.awaitLoss(); ended() },
		"killed, as its machine says beforehand": func(old *agent, ended func()) { ended(); old.drop() },
	} {
		t.Run(name, func(t *testing.T) {
			rec, old, a, gone := lost(t)
			ready(t, a)
			a.quiet()
			c := old.conn()
			old.hub.read(func() { c.meta.session = 1 })
			// Another agent's end, or another account's, is not its own.
			old.hub.SessionEnded(c.userID, 2)
			old.hub.SessionEnded("user-9", 1)
			says(old, func() { old.hub.SessionEnded(c.userID, 1) })
			gone()
			carried(t, a)
			rec.read(func() {
				if !slices.ContainsFunc(rec.replies, func(r string) bool { return r == "42|"+noteGatewayShutDown }) {
					t.Errorf("replies %q do not say the gateway is gone", rec.replies)
				}
			})
		})
	}

	t.Run("while the other is starting, its own first look finds the turn", func(t *testing.T) {
		_, old, a, gone := lost(t)
		init := a.expect("initialize")
		old.drop()
		gone()
		a.answer(init, string(fixture(t, "initialize.response.json")))
		a.answer(a.expect("session/new"), `{"sessionId":"idle-2"}`)
		carried(t, a)
	})

	t.Run("its socket gone while the turn waits, it is carried on once it has one", func(t *testing.T) {
		shrink(t, &carryOnWaits, []time.Duration{time.Second})
		rec, old, a, gone := lost(t, quickCarryOns-1)
		ready(t, a)
		a.quiet()
		old.drop()
		gone()
		a.quiet()
		a.drop()
		time.Sleep(1200 * time.Millisecond) // the wait is over
		rec.read(func() {
			if rec.cut[0].CarryOns != quickCarryOns {
				t.Fatalf("carried on %d times with nobody to hear it, want %d", rec.cut[0].CarryOns, quickCarryOns)
			}
		})
		a.resume()
		carried(t, a)
	})

	t.Run("while the other has no socket, it is carried on once it has one", func(t *testing.T) {
		rec, old, a, gone := lost(t)
		ready(t, a)
		a.quiet()
		a.drop()
		rec.wait(t, func() bool { c := a.conn(); return c != nil && !c.reaches() })
		old.drop()
		gone()
		time.Sleep(150 * time.Millisecond) // three looks
		rec.read(func() {
			if rec.cut[0].CarryOns != 1 {
				t.Fatalf("carried on %d times with nobody to hear it, want only the lost one", rec.cut[0].CarryOns)
			}
		})
		a.resume()
		carried(t, a)
	})
}

// awaitLoss waits until the server has seen the agent's socket go.
func (a *agent) awaitLoss() {
	a.t.Helper()
	c := a.conn()
	waitFor(a.t, func() bool {
		c.mu.Lock()
		defer c.mu.Unlock()
		return c.grace != nil
	})
}

// conn is the server's side of the agent's connection.
func (a *agent) conn() *connection {
	a.hub.mu.Lock()
	defer a.hub.mu.Unlock()
	return a.hub.byID[a.connID]
}
