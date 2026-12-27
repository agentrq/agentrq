// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package acpv1

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/internal/controller/agentlink"
)

const deniedReply = "42|⚠️ The agent stopped because you denied a command. It waits for you: write what it should do instead."

// firstTurn is a turn on task 42, with the prompt that started it.
func firstTurn(t *testing.T, o agentOpts) (*recorder, *agent, agentlink.Link, rpcMessage) {
	t.Helper()
	rec := &recorder{}
	a := startAgentWith(t, rec, o)
	l := a.readyAsking(rec)
	l.DeliverTask(context.Background(), 42, "go")
	return rec, a, l, a.expect("session/prompt")
}

// ends waits for the n-th turn end of task 42 and reports what it posted.
func (r *recorder) posted(t *testing.T, n int) (replies []string, blocked []int64, noted string) {
	t.Helper()
	r.wait(t, func() bool { return r.ends(42) == n })
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.replies), slices.Clone(r.blocked), r.noted
}

func promptText(t *testing.T, m rpcMessage) string {
	t.Helper()
	var p promptRequest
	if err := json.Unmarshal(m.Params, &p); err != nil || len(p.Prompt) == 0 {
		t.Fatalf("the prompt %s: %v", m.Params, err)
	}
	return p.Prompt[0].Text
}

// An agent whose only no ends its turn leaves a task nobody works on: the
// person is told why, and the task waits for them. The agent is then told it
// was a no, before the person's next message.
func TestATurnTheAgentEndsOnADenialWaitsForThePerson(t *testing.T) {
	rec, a, l, p := firstTurn(t, agentOpts{})
	rec.mu.Lock()
	rec.denied = "rm -rf build"
	rec.mu.Unlock()
	before := time.Now()
	a.answer(p, `{"stopReason":"cancelled"}`)

	replies, blocked, noted := rec.posted(t, 1)
	if !slices.Contains(replies, deniedReply) || !slices.Equal(blocked, []int64{42}) || noted != "rm -rf build" {
		t.Fatalf("posted %q, blocked %v, noted %q", replies, blocked, noted)
	}
	rec.mu.Lock()
	since := rec.deniedSince
	rec.mu.Unlock()
	if since.IsZero() || since.After(before) {
		t.Errorf("asked for the turn since %v, which started before %v", since, before)
	}

	l.DeliverTask(context.Background(), 42, "[Reply to task x] try something else")
	want := "The person denied this command:\nrm -rf build\nDo not run it again unless they ask for it.\n\n[Reply to task x] try something else"
	if got := promptText(t, a.expect("session/prompt")); got != want {
		t.Errorf("prompted with %q, want %q", got, want)
	}
}

// The note is for a turn the agent ended itself over a person's no: not for
// the person's own Stop, an agent that went on, or a turn nobody denied in.
func TestNoDenialNoteForAnyOtherEnd(t *testing.T) {
	for name, c := range map[string]struct {
		denied string
		end    string
		stop   bool
	}{
		"the person pressed Stop":        {denied: "rm x", end: "cancelled", stop: true},
		"the agent went on and finished": {denied: "rm x", end: "end_turn"},
		"nothing was denied":             {end: "cancelled"},
	} {
		t.Run(name, func(t *testing.T) {
			rec, a, l, p := firstTurn(t, agentOpts{})
			rec.mu.Lock()
			rec.denied = c.denied
			rec.mu.Unlock()
			if c.stop {
				l.CancelTask(context.Background(), 42)
				a.expect("session/cancel")
			}
			a.answer(p, `{"stopReason":"`+c.end+`"}`)
			replies, blocked, noted := rec.posted(t, 1)
			if slices.ContainsFunc(replies, func(r string) bool { return strings.Contains(r, "denied") }) || len(blocked) != 0 || noted != "" {
				t.Fatalf("posted %q, blocked %v, noted %q", replies, blocked, noted)
			}
			// The next turn's Stop is its own: it starts again from nothing.
			l.DeliverTask(context.Background(), 42, "next")
			next := a.expect("session/prompt")
			if got := promptText(t, next); got != "next" {
				t.Errorf("prompted with %q", got)
			}
			rec.mu.Lock()
			rec.denied = "rm y"
			rec.mu.Unlock()
			a.answer(next, `{"stopReason":"cancelled"}`)
			if _, _, noted := rec.posted(t, 2); noted != "rm y" {
				t.Errorf("the next turn noted %q", noted)
			}
		})
	}
}

// A request nobody answered in time is cancelled by AgentRQ, not ended by the
// agent over a no.
func TestNoDenialNoteForATimedOutRequest(t *testing.T) {
	shrink(t, &defaultPermissionWait, 20*time.Millisecond)
	rec, a, _, p := firstTurn(t, agentOpts{})
	rec.mu.Lock()
	rec.denied = "rm x"
	rec.mu.Unlock()
	a.request(5, methodRequestPermission, `{"sessionId":"sess-1","toolCall":{"toolCallId":"c1","title":"ls"},"options":[{"optionId":"yes","kind":"allow_once"},{"optionId":"cancel","kind":"reject_once"}]}`)
	a.expect("session/cancel")
	a.answer(p, `{"stopReason":"cancelled"}`)
	if _, _, noted := rec.posted(t, 1); noted != "" {
		t.Errorf("noted %q", noted)
	}
}

// The task waits for the person also when the note cannot be posted, and a task
// that cannot be marked still ends its turn.
func TestADenialNoteThatCannotBePosted(t *testing.T) {
	rec, a, _, p := firstTurn(t, agentOpts{})
	rec.mu.Lock()
	rec.denied, rec.failReply, rec.failBlock = "rm x", errors.New("no database"), errors.New("no database")
	rec.mu.Unlock()
	a.answer(p, `{"stopReason":"cancelled"}`)
	if _, blocked, _ := rec.posted(t, 1); !slices.Equal(blocked, []int64{42}) {
		t.Errorf("blocked %v: the task still waits for the person", blocked)
	}
}

// stopOnDeny ends the first turn over a no to command.
func stopOnDeny(t *testing.T, rec *recorder, a *agent, p rpcMessage, command string) {
	t.Helper()
	rec.mu.Lock()
	rec.denied = command
	rec.mu.Unlock()
	a.answer(p, `{"stopReason":"cancelled"}`)
	rec.posted(t, 1)
	rec.mu.Lock()
	rec.denied = ""
	rec.mu.Unlock()
}

func toldPrompt(command, message string) string {
	return "The person denied this command:\n" + command + "\nDo not run it again unless they ask for it.\n\n" + message
}

// The agent is told once: with the next prompt it answers. One that failed
// told it nothing.
func TestADenialIsToldUntilTheAgentHasIt(t *testing.T) {
	rec, a, l, p := firstTurn(t, agentOpts{})
	stopOnDeny(t, rec, a, p, "rm x")
	for i, c := range []struct {
		message, want string
		fails         bool
	}{
		{message: "one", want: toldPrompt("rm x", "one"), fails: true},
		{message: "two", want: toldPrompt("rm x", "two")},
		{message: "three", want: "three"},
	} {
		l.DeliverTask(context.Background(), 42, c.message)
		m := a.expect("session/prompt")
		if got := promptText(t, m); got != c.want {
			t.Errorf("prompted with %q, want %q", got, c.want)
		}
		if c.fails {
			a.fail(m, codeInternalError, "Authentication required")
		} else {
			a.answer(m, `{"stopReason":"end_turn"}`)
		}
		rec.posted(t, i+2)
	}
}

// A command of the agent's sent bare, as the page sends it, stays a command,
// and the next message still tells of the denial.
func TestACommandAfterADenialStaysACommand(t *testing.T) {
	rec, a, l, p := firstTurn(t, agentOpts{})
	a.update("sess-1", `{"sessionUpdate":"available_commands_update","availableCommands":[{"name":"compact","description":"x"}]}`)
	stopOnDeny(t, rec, a, p, "rm x")

	l.DeliverTask(context.Background(), 42, "/compact")
	m := a.expect("session/prompt")
	if got := promptText(t, m); got != "/compact" {
		t.Errorf("prompted with %q", got)
	}
	a.answer(m, `{"stopReason":"end_turn"}`)
	rec.posted(t, 2)
	l.DeliverTask(context.Background(), 42, "now")
	if got := promptText(t, a.expect("session/prompt")); got != toldPrompt("rm x", "now") {
		t.Errorf("prompted with %q", got)
	}
}

// With a message already waiting behind the turn, the task does not wait for
// the person, and that message tells of the denial.
func TestADenialWithAMessageWaitingDoesNotBlock(t *testing.T) {
	rec, a, l, p := firstTurn(t, agentOpts{})
	l.DeliverTask(context.Background(), 42, "also this")
	rec.mu.Lock()
	rec.denied = "rm x"
	rec.mu.Unlock()
	a.answer(p, `{"stopReason":"cancelled"}`)
	if got := promptText(t, a.expect("session/prompt")); got != toldPrompt("rm x", "also this") {
		t.Errorf("prompted with %q", got)
	}
	replies, blocked, _ := rec.posted(t, 1)
	want := "42|⚠️ The agent stopped because you denied a command. It goes on with what you wrote since."
	if !slices.Contains(replies, want) || len(blocked) != 0 {
		t.Errorf("posted %q, blocked %v", replies, blocked)
	}
}

// A queued message's turn asks only for denials from its own start, not from
// when the message was written.
func TestADenialIsAskedForFromTheTurnsOwnStart(t *testing.T) {
	rec, a, l, p := firstTurn(t, agentOpts{})
	l.DeliverTask(context.Background(), 42, "queued")
	time.Sleep(5 * time.Millisecond)
	between := time.Now()
	a.answer(p, `{"stopReason":"end_turn"}`)
	a.answer(a.expect("session/prompt"), `{"stopReason":"cancelled"}`)
	rec.posted(t, 2)
	rec.read(func() {
		if rec.deniedSince.Before(between.Truncate(time.Microsecond)) {
			t.Errorf("asked since %v, before the turn before ended at %v", rec.deniedSince, between)
		}
	})
}

// A Stop that came while no prompt ran is no part of the next turn.
func TestAStopWithNoPromptIsNotTheNextTurns(t *testing.T) {
	e := &engineV1{}
	s := &session{busy: true, stopSent: true}
	e.setIdle(s)
	if s.stopSent {
		t.Error("still marked stopped")
	}
}

// A carried on turn tells of a denial the agent has not had, in its own
// session or a fresh one, which has no other way to hear of it.
func TestACarryOnTellsOfAPendingDenial(t *testing.T) {
	for name, fresh := range map[string]bool{"in its session": false, "in a fresh one": true} {
		t.Run(name, func(t *testing.T) {
			rec := &recorder{cut: cutOff(42), kept: keptOld(), noted: "rm x"}
			a := back(t, rec)
			resume := a.expect("session/resume")
			session, carries := "old-1", carriesOn
			if fresh {
				session, carries = "idle-1", carriesOnAfresh
				a.fail(resume, codeNotFound, "session not found")
			} else {
				a.answer(resume, `{}`)
			}
			a.answer(a.expectPrompt(session, toldPrompt("rm x", carries)), `{"stopReason":"end_turn"}`)
			rec.wait(t, func() bool { return rec.noted == "" })
		})
	}
}

// A turn taken over counts denials from its prompt, not from when its message
// was written, and cannot tell what that prompt said, so ticks nothing off.
func TestATakenOverTurnAndADenial(t *testing.T) {
	prompted := turnStart.Add(time.Minute)
	for name, end := range map[string]string{"ends cancelled": "cancelled", "finishes": "end_turn"} {
		t.Run(name, func(t *testing.T) {
			rec := running()
			rec.cut[0].PromptedAt = prompted
			if end == "cancelled" {
				rec.denied = "rm y"
			} else {
				rec.noted = "rm x"
			}
			a, _ := takenOver(t, rec)
			a.caughtUp()
			a.ends(`{"stopReason":"` + end + `"}`)
			rec.wait(t, func() bool { return rec.ends(42) == 1 })
			rec.read(func() {
				if end == "cancelled" && (!rec.deniedSince.Equal(prompted) || !rec.blockSince.Equal(prompted)) {
					t.Errorf("asked since %v, blocked since %v, want the prompt's %v", rec.deniedSince, rec.blockSince, prompted)
				}
				if end == "end_turn" && rec.noted != "rm x" {
					t.Error("ticked off a denial it may never have told")
				}
			})
		})
	}
}

// A Stop the agent never answered told it nothing.
func TestAStoppedPromptWithNoAnswerTellsNothing(t *testing.T) {
	for name, answer := range map[string]func(a *agent, p rpcMessage){
		"an error":  func(a *agent, p rpcMessage) { a.fail(p, codeInternalError, "stopped") },
		"no answer": func(*agent, rpcMessage) {},
	} {
		t.Run(name, func(t *testing.T) {
			shrink(t, &cancelSettleWait, 50*time.Millisecond)
			rec, a, l, p := firstTurn(t, agentOpts{})
			stopOnDeny(t, rec, a, p, "rm x")
			l.DeliverTask(context.Background(), 42, "next")
			next := a.expect("session/prompt")
			l.CancelTask(context.Background(), 42)
			a.expect("session/cancel")
			answer(a, next)
			rec.posted(t, 2)
			l.DeliverTask(context.Background(), 42, "after")
			if got := promptText(t, a.expect("session/prompt")); got != toldPrompt("rm x", "after") {
				t.Errorf("prompted with %q", got)
			}
		})
	}
}

// What the engine answers itself is no work waiting: the task still waits for
// the person.
func TestADenialWithOnlyALocalCommandWaiting(t *testing.T) {
	for name, command := range map[string]string{"mode": "/mode", "logout": "/logout", "typed": "/logout"} {
		t.Run(name, func(t *testing.T) {
			var rec *recorder
			var a *agent
			var l agentlink.Link
			var p rpcMessage
			if name == "mode" { // needs two modes to pick from, or the agent gets it
				rec = &recorder{}
				a = startAgent(t, rec)
				l = a.ready(rec, `{"sessionId":"sess-1","modes":{"currentModeId":"ask","availableModes":[{"id":"ask","name":"Ask"},{"id":"plan","name":"Plan"}]}}`)
				l.DeliverTask(context.Background(), 42, "go")
				p = a.expect("session/prompt")
			} else {
				rec, a, l, p = firstTurn(t, agentOpts{})
			}
			ctx, content := agentlink.WithMessages(context.Background(), 55), command
			if name == "typed" { // as Slack sends one: named for the task, with what was typed
				ctx, content = agentlink.WithTyped(ctx, command), "[Reply to task x] "+command
			}
			l.DeliverTask(ctx, 42, content)
			rec.mu.Lock()
			rec.denied = "rm x"
			rec.mu.Unlock()
			a.answer(p, `{"stopReason":"cancelled"}`)
			rec.wait(t, func() bool { return len(rec.blocked) == 1 })
			rec.read(func() {
				if !slices.Contains(rec.replies, deniedReply) || !slices.Equal(rec.blockExcept, []int64{55}) {
					t.Errorf("posted %q, except %v", rec.replies, rec.blockExcept)
				}
			})
		})
	}
}

// What the person wrote while the turn ended, not queued yet, leaves the task
// as it is.
func TestADenialAfterThePersonWrote(t *testing.T) {
	rec, a, _, p := firstTurn(t, agentOpts{})
	rec.mu.Lock()
	rec.wroteSince = true
	rec.mu.Unlock()
	stopOnDeny(t, rec, a, p, "rm x")
	rec.read(func() {
		if !slices.Contains(rec.replies, deniedReply) || len(rec.blocked) != 0 {
			t.Errorf("posted %q, blocked %v", rec.replies, rec.blocked)
		}
	})
}

// A desktop extension's no is not the person's: both are told who it was.
func TestADenialByAnExtension(t *testing.T) {
	rec, a, l, p := firstTurn(t, agentOpts{})
	rec.mu.Lock()
	rec.deniedBy = "guard"
	rec.mu.Unlock()
	stopOnDeny(t, rec, a, p, "rm x")
	want := `42|⚠️ The agent stopped because the extension "guard" denied a command. It waits for you: write what it should do instead.`
	rec.read(func() {
		if !slices.Contains(rec.replies, want) {
			t.Errorf("posted %q", rec.replies)
		}
	})
	l.DeliverTask(context.Background(), 42, "go on")
	want = "The extension \"guard\" denied this command:\nrm x\nDo not run it again unless the person asks for it.\n\ngo on"
	if got := promptText(t, a.expect("session/prompt")); got != want {
		t.Errorf("prompted with %q", got)
	}
}

func TestNothingIsBehindATaskWithNoTurn(t *testing.T) {
	if got := newTurnQueue(nil, nil).behind(1); got != nil {
		t.Errorf("behind %v", got)
	}
}

// A turn another link carried on since is not this one's to end, so its prompt
// ticks nothing off.
func TestATurnLostToAnotherLinkTellsNothing(t *testing.T) {
	rec := &recorder{noted: "rm x"}
	a := startAgent(t, rec)
	l := a.ready(rec, `{"sessionId":"idle-1"}`)
	l.DeliverTask(context.Background(), 42, "one")
	first := a.expect("session/prompt")
	rec.mu.Lock()
	rec.cut[0].CarryOns++ // carried on elsewhere
	rec.mu.Unlock()
	a.answer(first, `{"stopReason":"end_turn"}`)
	l.DeliverTask(context.Background(), 42, "two")
	if got := promptText(t, a.expect("session/prompt")); got != toldPrompt("rm x", "two") {
		t.Errorf("prompted with %q", got)
	}
}

// A Stop that reaches a session after its turn ended is no part of the next
// one, whose own Deny is still told of.
func TestALateStopIsNotTheNextTurns(t *testing.T) {
	rec, a, l, p := firstTurn(t, agentOpts{})
	a.answer(p, `{"stopReason":"end_turn"}`)
	rec.posted(t, 1)
	e := l.(*link).e
	e.mu.Lock()
	s := e.sessions.byTask[42]
	e.mu.Unlock()
	e.sendCancel(s) // held up since the turn that was running
	a.expect("session/cancel")
	l.DeliverTask(context.Background(), 42, "next")
	next := a.expect("session/prompt")
	rec.mu.Lock()
	rec.denied = "rm x"
	rec.mu.Unlock()
	a.answer(next, `{"stopReason":"cancelled"}`)
	rec.wait(t, func() bool { return slices.Contains(rec.replies, deniedReply) })
}

// The block comes last: a task that reads blocked with its footer still to come
// lets a composer send a message, and then a second one into its turn.
func TestADenialBlocksAfterTheFooter(t *testing.T) {
	rec, a, _, p := firstTurn(t, agentOpts{})
	rec.mu.Lock()
	rec.denied = "rm x"
	rec.mu.Unlock()
	a.answer(p, `{"stopReason":"cancelled"}`)
	rec.wait(t, func() bool { return len(rec.blocked) == 1 })
	rec.read(func() {
		if rec.endsAtBlock != 1 {
			t.Errorf("blocked with %d turn ends posted, want after the footer", rec.endsAtBlock)
		}
	})
}

// A status check waiting behind the turn is no work: the task is blocked, and
// the check is not put to an agent that waits for the person.
func TestADenialWithAStatusCheckWaiting(t *testing.T) {
	rec, a, l, p := firstTurn(t, agentOpts{})
	l.DeliverTask(agentlink.WithStatusCheck(context.Background()), 42, "Status Check: how is it going?")
	stopOnDeny(t, rec, a, p, "rm x")
	rec.wait(t, func() bool { return len(rec.blocked) == 1 })
	rec.read(func() {
		if !slices.Contains(rec.replies, deniedReply) {
			t.Errorf("posted %q", rec.replies)
		}
	})
	l.DeliverTask(context.Background(), 42, "go on")
	if got := promptText(t, a.expect("session/prompt")); got != toldPrompt("rm x", "go on") {
		t.Errorf("prompted with %q", got)
	}
}
