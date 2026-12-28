// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: Apache-2.0

package link

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/agentrq/agentrq/daemon/internal/pty"
	"github.com/agentrq/agentrq/daemon/internal/stream"
	"github.com/agentrq/agentrq/daemon/internal/supervisor"
	"github.com/agentrq/agentrq/daemon/wire"
)

// switchQuestion is Claude Code's question after /model on a cached
// conversation, as a person saw it, its first choice selected or not.
func switchQuestion(yesSelected bool) []byte {
	yes, no := "  1. Yes, switch to Haiku 5.5", "❯ 2. No, go back"
	if yesSelected {
		yes, no = "❯ 1. Yes, switch to Haiku 5.5", "  2. No, go back"
	}
	return []byte(strings.Join([]string{
		"  Switch model?",
		"  Your next response will be slower and use more tokens",
		"",
		"  This conversation is cached for the current model. Switching to Haiku 5.5 means the full history gets re-read.",
		"",
		"  " + yes,
		"  " + no,
		"",
		"  Enter to confirm · Esc to cancel",
	}, "\r\n"))
}

func screenShowing(t *testing.T, out []byte) *stream.Screen {
	t.Helper()
	screen := stream.NewScreen(120, 30)
	if _, err := screen.Write(out); err != nil {
		t.Fatal(err)
	}
	return screen
}

// The issue: a /model AgentRQ typed is answered when Claude Code asks whether to
// switch a cached conversation, and once it is gone the daemon says so.
func TestATypedModelSwitchIsConfirmed(t *testing.T) {
	var logged syncBuffer
	h := start(t, newBackend(t), logTo(&logged))
	restoreClaudeCode(t, h, "agentrq-workspace")
	f, err := wire.SessionFrame(wire.TypeInput, 9, []byte("/model haiku\r"))
	if err != nil {
		t.Fatal(err)
	}
	h.backend.send(t, f)
	waitFor(t, func() bool { return string(h.tty.written()) == "/model haiku\r" }, "the command never reached the terminal")

	if _, err := h.tty.outW.Write(switchQuestion(true)); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { return string(h.tty.written()) == "/model haiku\r\r" }, "the question was never answered")
	if _, err := h.tty.outW.Write([]byte("\x1b[2J")); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { return strings.Contains(logged.String(), "confirmed Claude Code's model switch") }, "the confirmation was never logged")
}

// An Enter that lands before Claude Code reads it is lost, so it is pressed
// again while the question stays, and given up on after a few.
func TestAModelSwitchQuestionThatStaysIsPressedAgain(t *testing.T) {
	var logged syncBuffer
	h := start(t, newBackend(t), logTo(&logged))
	sess := restoreClaudeCode(t, h, "agentrq-workspace")
	h.link.confirmModelSwitch(sess, screenShowing(t, switchQuestion(true)), time.Minute)
	if got, want := string(h.tty.written()), strings.Repeat("\r", modelSwitchPresses); got != want {
		t.Errorf("typed %q, want %q", got, want)
	}
	if !strings.Contains(logged.String(), "it stayed") {
		t.Errorf("giving up was not logged: %s", logged.String())
	}
}

// With No selected, the question is not the one AgentRQ answers.
func TestAModelSwitchWithNoSelectedIsLeftAlone(t *testing.T) {
	h := start(t, newBackend(t))
	sess := restoreClaudeCode(t, h, "agentrq-workspace")
	h.link.confirmModelSwitch(sess, screenShowing(t, switchQuestion(false)), 50*time.Millisecond)
	if got := h.tty.written(); len(got) != 0 {
		t.Errorf("typed %q with No selected", got)
	}
}

// Only the whole /model or /effort line the server types into a streamed
// Claude Code is held: a person's own keys, or another agent's terminal, are
// not.
func TestOnlyASwitchTheServerTypedIsHeld(t *testing.T) {
	h := start(t, newBackend(t))
	restoreClaudeCode(t, h, "agentrq-workspace")
	if _, err := h.tty.outW.Write(switchQuestion(true)); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { p, ok := h.link.streams.get(9); return ok && p.Screen.ModelSwitchPrompt() }, "the question never reached the screen")

	gateway, err := h.sup.Start(context.Background(), "work", supervisor.Request{
		ID: 11, Kind: supervisor.KindACPGateway, Params: supervisor.Params{Agent: "a", ServerName: "agentrq-workspace"}, Dir: t.TempDir(), MCPURL: "https://agentrq.example/mcp/ws?token=test",
	})
	if err != nil {
		t.Fatal(err)
	}
	// A Claude Code the link never streamed has no screen to read.
	unstreamed, err := h.sup.Start(context.Background(), "work", supervisor.Request{
		ID: 12, Kind: supervisor.KindClaudeCode, Params: supervisor.Params{Workspace: "demo", ServerName: "agentrq-workspace"}, Dir: t.TempDir(), MCPURL: "https://agentrq.example/mcp/ws?token=test",
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range []wire.Frame{
		{Type: wire.TypeInput, SessionID: 9, Payload: []byte("/")},
		{Type: wire.TypeInput, SessionID: 9, Payload: []byte("/model haiku")},
		{Type: wire.TypeInput, SessionID: 9, Payload: []byte("/clear\r")},
		{Type: wire.TypeResize, SessionID: 9, Payload: []byte(`{"cols":100,"rows":30}`)},
		{Type: wire.TypeInput, SessionID: 99, Payload: []byte("/model haiku\r")},
		{Type: wire.TypeInput, SessionID: gateway.ID, Payload: []byte("/model haiku\r")},
		{Type: wire.TypeInput, SessionID: unstreamed.ID, Payload: []byte("/model haiku\r")},
	} {
		if h.link.holdSwitch(f) {
			t.Errorf("held %q for session %d", f.Payload, f.SessionID)
		}
	}
	time.Sleep(2 * modelSwitchPoll)
	if got := h.tty.written(); len(got) != 0 {
		t.Errorf("typed %q for a question nobody asked AgentRQ to answer", got)
	}
}

// quickSwitches shortens the holds for one test, set before the link runs.
func quickSwitches(t *testing.T, hold, settle time.Duration) {
	t.Helper()
	h, s := switchHold, switchSettle
	switchHold, switchSettle = hold, settle
	t.Cleanup(func() { switchHold, switchSettle = h, s })
}

// permissionQuestion is Claude Code asking whether a tool may run, Yes
// selected: an Enter typed now would approve it.
var permissionQuestion = []byte(strings.Join([]string{
	"  Bash command",
	"    rm -rf build/",
	"  Do you want to proceed?",
	"  ❯ 1. Yes",
	"    2. No, and tell Claude what to do differently",
}, "\r\n"))

func typeSwitch(t *testing.T, h *harness, line string) {
	t.Helper()
	f, err := wire.SessionFrame(wire.TypeInput, 9, []byte(line))
	if err != nil {
		t.Fatal(err)
	}
	h.backend.send(t, f)
}

// The issue: a switch typed while a question is open would answer it. It waits
// for the person to answer, then goes in.
func TestATypedSwitchWaitsForAnOpenQuestion(t *testing.T) {
	quickSwitches(t, time.Minute, time.Minute)
	h := start(t, newBackend(t))
	restoreClaudeCode(t, h, "agentrq-workspace")
	if _, err := h.tty.outW.Write(permissionQuestion); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { p, ok := h.link.streams.get(9); return ok && p.Screen.Asking() }, "the question never reached the screen")
	typeSwitch(t, h, "/effort max\r")
	time.Sleep(3 * modelSwitchPoll)
	if got := h.tty.written(); len(got) != 0 {
		t.Fatalf("typed %q over an open question", got)
	}
	if _, err := h.tty.outW.Write([]byte("\x1b[2J")); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { return string(h.tty.written()) == "/effort max\r" }, "the switch never went in once the question was answered")
}

// A question nobody answers keeps the switch out, for good.
func TestASwitchAQuestionOutlastsIsDropped(t *testing.T) {
	quickSwitches(t, 3*modelSwitchPoll, time.Minute)
	var logged syncBuffer
	h := start(t, newBackend(t), logTo(&logged))
	restoreClaudeCode(t, h, "agentrq-workspace")
	if _, err := h.tty.outW.Write(permissionQuestion); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { p, ok := h.link.streams.get(9); return ok && p.Screen.Asking() }, "the question never reached the screen")
	typeSwitch(t, h, "/model haiku\r")
	waitFor(t, func() bool { return strings.Contains(logged.String(), "did not type a switch") }, "the dropped switch was never logged")
	if got := h.tty.written(); len(got) != 0 {
		t.Errorf("typed %q over an open question", got)
	}
}

// A model and a level picked together: the level waits for the model's own
// question to be answered, rather than answering it.
func TestSwitchesAreTypedInTurn(t *testing.T) {
	quickSwitches(t, time.Minute, time.Minute)
	h := start(t, newBackend(t))
	restoreClaudeCode(t, h, "agentrq-workspace")
	typeSwitch(t, h, "/model haiku\r")
	typeSwitch(t, h, "/effort max\r")
	waitFor(t, func() bool { return string(h.tty.written()) == "/model haiku\r" }, "the model never went in")
	if _, err := h.tty.outW.Write(switchQuestion(true)); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { return string(h.tty.written()) == "/model haiku\r\r" }, "the model's question was never answered")
	// The Enter and the next switch watch for the question apart: cleared
	// before the second has seen it, it waits out switchSettle.
	time.Sleep(3 * modelSwitchPoll)
	if _, err := h.tty.outW.Write([]byte("\x1b[2J")); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { return string(h.tty.written()) == "/model haiku\r\r/effort max\r" }, "the level never went in after the model")
}

// Held switches are not typed into a session that has ended, and one the
// terminal refuses is logged.
func TestHeldSwitchesStopWithTheirSession(t *testing.T) {
	quickSwitches(t, time.Minute, time.Minute)
	var logged syncBuffer
	h := start(t, newBackend(t), logTo(&logged))
	sess := restoreClaudeCode(t, h, "agentrq-workspace")
	if _, err := h.tty.outW.Write(permissionQuestion); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { p, ok := h.link.streams.get(9); return ok && p.Screen.Asking() }, "the question never reached the screen")
	typeSwitch(t, h, "/model haiku\r")
	typeSwitch(t, h, "/effort max\r")
	waitFor(t, func() bool {
		h.link.switches.mu.Lock()
		defer h.link.switches.mu.Unlock()
		return len(h.link.switches.queues[9]) == 1
	}, "the switches were never held")
	_ = h.tty.Close()
	<-sess.Ended()
	waitFor(t, func() bool {
		h.link.switches.mu.Lock()
		defer h.link.switches.mu.Unlock()
		return h.link.switches.queues[9] == nil
	}, "the typist never stopped")
	if got := h.tty.written(); len(got) != 0 {
		t.Errorf("typed %q into an ended session", got)
	}
}

// Watching stops when the question never comes, and when the agent ends.
func TestWatchingForTheModelSwitchStops(t *testing.T) {
	h := start(t, newBackend(t))
	sess := restoreClaudeCode(t, h, "agentrq-workspace")
	blank := stream.NewScreen(100, 30)

	h.link.confirmModelSwitch(sess, blank, 3*modelSwitchPoll) // looks a few times, then returns: no question in time

	_ = h.tty.Close()
	<-sess.Ended()
	h.link.confirmModelSwitch(sess, blank, time.Minute) // returns: the agent ended
	if got := h.tty.written(); len(got) != 0 {
		t.Errorf("typed %q with no question on screen", got)
	}
}

// A terminal that cannot be typed into is said so, and not retried.
func TestAFailedModelSwitchConfirmationIsLogged(t *testing.T) {
	tty := &unwritableTTY{newTTY()}
	var logged syncBuffer
	h := start(t, newBackend(t), logTo(&logged), func(l *Link) {
		l.Supervisor = supervisor.New(func(context.Context, pty.Spec) (pty.Session, error) { return tty, nil }, 0, 0)
	})
	h.sup = h.link.Supervisor
	sess := restoreClaudeCode(t, h, "agentrq-workspace")
	h.link.confirmModelSwitch(sess, screenShowing(t, switchQuestion(true)), time.Minute)
	if !strings.Contains(logged.String(), "could not confirm Claude Code's model switch") {
		t.Errorf("the failure was not logged: %s", logged.String())
	}
}

// A switch the terminal will not take is logged.
func TestASwitchTheTerminalRefusesIsLogged(t *testing.T) {
	tty := &unwritableTTY{newTTY()}
	var logged syncBuffer
	h := start(t, newBackend(t), logTo(&logged), func(l *Link) {
		l.Supervisor = supervisor.New(func(context.Context, pty.Spec) (pty.Session, error) { return tty, nil }, 0, 0)
	})
	h.sup = h.link.Supervisor
	restoreClaudeCode(t, h, "agentrq-workspace")
	typeSwitch(t, h, "/effort max\r")
	waitFor(t, func() bool { return strings.Contains(logged.String(), "could not type a switch") }, "the refused switch was never logged")
}

// Waiting for a /model's question stops when none comes, and when the agent
// ends.
func TestWaitingForAQuestionStops(t *testing.T) {
	h := start(t, newBackend(t))
	sess := restoreClaudeCode(t, h, "agentrq-workspace")
	blank := stream.NewScreen(100, 30)
	h.link.awaitQuestion(sess, blank, 2*modelSwitchPoll) // returns: no question in time
	_ = h.tty.Close()
	<-sess.Ended()
	h.link.awaitQuestion(sess, blank, time.Minute) // returns: the agent ended
}
