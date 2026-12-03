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

// Only the whole /model line the server types into Claude Code is watched: a
// person's own keys, another command, or another agent's terminal are not.
func TestOnlyAModelSwitchTheServerTypedIsWatched(t *testing.T) {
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
		{Type: wire.TypeInput, SessionID: 9, Payload: []byte("/effort high\r")},
		{Type: wire.TypeResize, SessionID: 9, Payload: []byte(`{"cols":100,"rows":30}`)},
		{Type: wire.TypeInput, SessionID: 99, Payload: []byte("/model haiku\r")},
		{Type: wire.TypeInput, SessionID: gateway.ID, Payload: []byte("/model haiku\r")},
		{Type: wire.TypeInput, SessionID: unstreamed.ID, Payload: []byte("/model haiku\r")},
	} {
		h.link.watchModelSwitch(f)
	}
	time.Sleep(2 * modelSwitchPoll)
	if got := h.tty.written(); len(got) != 0 {
		t.Errorf("typed %q for a question nobody asked AgentRQ to answer", got)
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
