// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: Apache-2.0

package link

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/agentrq/agentrq/daemon/internal/restore"
	"github.com/agentrq/agentrq/daemon/internal/stream"
	"github.com/agentrq/agentrq/daemon/internal/supervisor"
	"github.com/agentrq/agentrq/daemon/wire"
)

const trustForkID = "0jUM5wEc1Hl"

// trustQuestion is Claude Code's question about dir, on a screen it clears
// first, with yes or no selected.
func trustQuestion(dir string, yes bool) []byte {
	no, sure := "❯ No, exit", "  Yes, I trust this folder"
	if yes {
		no, sure = "  No, exit", "❯ Yes, I trust this folder"
	}
	return []byte("\x1b[2J\x1b[HTrust this folder?\r\n\r\n" + dir +
		"\r\n\r\nFiles here can run code without asking.\r\n\r\n" + no + "\r\n" + sure +
		"\r\n\r\nenter to confirm · esc to cancel")
}

// inForks keeps a link's forks in a folder of the test's.
func inForks(t *testing.T) (forks string, option func(*Link)) {
	t.Helper()
	forks, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return forks, func(l *Link) { l.Supervisor.ForksDir = forks }
}

// restoreIn brings back a Claude Code session in dir. Nothing but dir says
// whether it is a fork's, as after a restart.
func restoreIn(t *testing.T, h *harness, dir string) *supervisor.Session {
	t.Helper()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, _, err := supervisor.WriteMCPConfig(dir, supervisor.MCPEntry{Name: "agentrq-workspace", URL: "https://agentrq.example/mcp/ws?token=test"}); err != nil {
		t.Fatal(err)
	}
	h.link.Restore(t.Context(), &Conn{out: make(chan []byte, 8), done: make(chan struct{})}, restore.Session{
		ID: 9, Profile: "work", Kind: string(supervisor.KindClaudeCode),
		Dir: dir, Workspace: "demo", ServerName: "agentrq-workspace", Cols: 200, Rows: 30,
	})
	sess, err := h.sup.Get(9)
	if err != nil {
		t.Fatalf("the session did not come back: %v", err)
	}
	return sess
}

// trusts plays Claude Code's part: the question, the marker moving, then the
// development-channels warning, and checks what was typed at each.
func trusts(t *testing.T, h *harness, dir string, logged *syncBuffer) {
	t.Helper()
	show := func(out []byte) {
		t.Helper()
		if _, err := h.tty.outW.Write(out); err != nil {
			t.Fatal(err)
		}
	}
	typed := func(want string) {
		t.Helper()
		waitFor(t, func() bool { return len(h.tty.written()) >= len(want) }, "the question was never answered")
		if got := string(h.tty.written()); got != want {
			t.Fatalf("typed %q, want %q", got, want)
		}
	}
	show(trustQuestion(dir, false))
	typed(keyDown)
	show(trustQuestion(dir, true))
	typed(keyDown + "\r")
	show(append([]byte("\x1b[2J\x1b[H"), devChannelPrompt(t)...))
	typed(keyDown + "\r\r")
	show([]byte("\x1b[2J"))
	waitFor(t, func() bool {
		return strings.Contains(logged.String(), "trusted a fork's folder") && strings.Contains(logged.String(), "confirmed")
	}, "the answers were never logged")
}

// A fork's agent reaches its first task with nobody at its terminal.
func TestALaunchedForkIsTrustedInClaudeCode(t *testing.T) {
	b := newBackend(t)
	var logged syncBuffer
	forks, option := inForks(t)
	h := start(t, b, logTo(&logged), option)
	b.send(t, controlFrame(t, wire.OpStartSession, wire.StartSession{
		SessionID: 7, Kind: string(supervisor.KindClaudeCode), Workspace: "demo",
		MCPURL: "https://agentrq.example/mcp/ws?token=test", ServerName: "agentrq-workspace", Cols: 200, Rows: 30,
		Fork: &wire.ForkSpec{ID: trustForkID, From: t.TempDir()},
	}))
	waitFor(t, func() bool { sess, err := h.sup.Get(7); return err == nil && sess.PTY() != nil }, "the fork never started")
	trusts(t, h, filepath.Join(forks, trustForkID), &logged)
}

func TestARestoredForkIsTrustedInClaudeCode(t *testing.T) {
	var logged syncBuffer
	forks, option := inForks(t)
	h := start(t, newBackend(t), logTo(&logged), option)
	dir := filepath.Join(forks, trustForkID, "sub")
	restoreIn(t, h, dir)
	trusts(t, h, dir, &logged)
}

// A folder a person chose is theirs to trust, and so is one the question names
// that is not the session's.
func TestAnotherFoldersTrustIsLeftForAPerson(t *testing.T) {
	forks, option := inForks(t)
	for name, c := range map[string]struct{ dir, asked, logged string }{
		"no fork":        {t.TempDir(), "", ""},
		"another folder": {filepath.Join(forks, trustForkID), "/somewhere/else", "for a person"},
	} {
		t.Run(name, func(t *testing.T) {
			var logged syncBuffer
			h := start(t, newBackend(t), logTo(&logged), option)
			sess := restoreIn(t, h, c.dir)
			asked := c.asked
			if asked == "" {
				asked = c.dir
			}
			h.link.trustForkFolder(sess, showing(t, trustQuestion(asked, false)), time.Minute)
			if got := h.tty.written(); len(got) != 0 {
				t.Errorf("typed %q", got)
			}
			if !strings.Contains(logged.String(), c.logged) {
				t.Errorf("the log does not say why: %s", logged.String())
			}
		})
	}
}

// Enter is never pressed while "No, exit" is selected, and a question that
// stays is given up on.
func TestATrustQuestionThatStaysIsGivenUpOn(t *testing.T) {
	var logged syncBuffer
	forks, option := inForks(t)
	h := start(t, newBackend(t), logTo(&logged), option)
	dir := filepath.Join(forks, trustForkID)
	sess := restoreIn(t, h, dir)
	h.link.trustForkFolder(sess, showing(t, trustQuestion(dir, false)), time.Minute)
	if got, want := string(h.tty.written()), strings.Repeat(keyDown, 2*devChannelPresses); got != want {
		t.Errorf("typed %q, want %q", got, want)
	}
	if !strings.Contains(logged.String(), "it stayed") {
		t.Errorf("giving up was not logged: %s", logged.String())
	}
}

func TestWatchingForTheTrustQuestionStops(t *testing.T) {
	var logged syncBuffer
	forks, option := inForks(t)
	h := start(t, newBackend(t), logTo(&logged), option)
	dir := filepath.Join(forks, trustForkID)
	sess := restoreIn(t, h, dir)

	h.link.trustForkFolder(sess, showing(t, nil), 5*time.Millisecond)          // no question in time
	h.link.trustForkFolder(sess, showing(t, devChannelPrompt(t)), time.Minute) // trusted already

	h.tty.breakWrites(errors.New("closed"))
	h.link.trustForkFolder(sess, showing(t, trustQuestion(dir, false)), time.Minute)
	if !strings.Contains(logged.String(), "could not answer") {
		t.Errorf("the failure was not logged: %s", logged.String())
	}

	_ = h.tty.Close()
	<-sess.Ended()
	h.link.trustForkFolder(sess, showing(t, nil), time.Minute) // the agent ended
	if got := h.tty.written(); len(got) != 0 {
		t.Errorf("typed %q with no question on screen", got)
	}
}

func showing(t *testing.T, out []byte) *stream.Screen {
	t.Helper()
	screen := stream.NewScreen(200, 30)
	if _, err := screen.Write(out); err != nil {
		t.Fatal(err)
	}
	return screen
}
