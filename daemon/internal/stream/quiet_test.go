// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: Apache-2.0

package stream

import (
	"io"
	"strings"
	"testing"
	"time"
)

// claude is a terminal showing body above Claude Code's input box.
func claude(body ...string) *Screen {
	s := NewScreen(100, 30)
	rule := strings.Repeat("─", 100)
	lines := append(body, rule, "❯ ", rule, "  ⏸ manual mode on · esc to interrupt · ← for agents")
	_, _ = io.WriteString(s, "\x1b[2J\x1b[H"+strings.Join(lines, "\r\n"))
	return s
}

// What was recorded of Claude Code: two screens a while apart, and whether
// anything happened between them.
func TestStillTurn(t *testing.T) {
	for name, tc := range map[string]struct {
		before, after []string
		quiet         bool
	}{
		"an answer that stops coming": {
			[]string{"❯ Do the long step", "✻ Herding… (14s · ↓ 4 tokens)"},
			[]string{"❯ Do the long step", "✢ Herding… (12m 9s · ↓ 4 tokens)"}, true},
		"a request never answered": {
			[]string{"❯ Do the long step", "✻ Frolicking…"},
			[]string{"❯ Do the long step", "✢ Frolicking… (3m 0s)"}, true},
		"the API is waited for": {
			[]string{"✻ Waiting for API response · will retry in 4m 11s · check your network"},
			[]string{"✻ Waiting for API response · will retry in 4m 6s · check your network"}, true},
		"the API is asked again": {
			[]string{"✻ API error · retrying in 1s · attempt 1/10"},
			[]string{"✻ API error · retrying… · attempt 2/10"}, true},
		"a tool's time passing": {
			[]string{"● A long step · 8s", "✽ Sketching… (8s · ↓ 20 tokens)"},
			[]string{"● A long step · 19s", "· Sketching… (19s · ↓ 20 tokens)"}, true},
		"tokens coming": {
			[]string{"✻ Whirring… (4s · ↓ 14 tokens)"},
			[]string{"✻ Whirring… (9s · ↓ 1.4k tokens)"}, false},
		"output coming": {
			[]string{"● step 1", "✻ Herding… (4s · ↓ 4 tokens)"},
			[]string{"● step 1", "● step 2", "✻ Herding… (9s · ↓ 4 tokens)"}, false},
		"a silent command": {
			[]string{"  ⎿  $ sleep 600 (4s)", "  (ctrl+b to run in background)", "✽ Sketching… (4s · ↓ 20 tokens)"},
			[]string{"  ⎿  $ sleep 600 (9s)", "  (ctrl+b to run in background)", "✽ Sketching… (9s · ↓ 20 tokens)"}, false},
		"a silent command under tmux": {
			[]string{"  ⎿  $ sleep 600 (59s)", "  (ctrl+b twice to run in background)", "✢ Ionizing… (59s · ↓ 20 tokens)"},
			[]string{"  ⎿  $ sleep 600 (1m 9s)", "  (ctrl+b twice to run in background)", "✢ Ionizing… (1m 9s · ↓ 20 tokens)"}, false},
		"a long MCP call": {
			[]string{"● Calling slow…", "· Sprouting… (59s · ↓ 40 tokens)"},
			[]string{"  Calling slow…", "✢ Sprouting… (1m 9s · ↓ 40 tokens)"}, false},
		"a tool still running": {
			[]string{"● Fetch(https://example.com)", "  ⎿  Running…", "· Sprouting… (59s · ↓ 40 tokens)"},
			[]string{"● Fetch(https://example.com)", "  ⎿  Running…", "✢ Sprouting… (1m 9s · ↓ 40 tokens)"}, false},
		"a thought that is not shown": {
			[]string{"* Razzle-dazzling… (9m 59s · thinking)"},
			[]string{"✶ Razzle-dazzling… (10m 14s · thinking)"}, false},
		"a long thought": {
			[]string{"· Whirring… (59s · ↓ 266 tokens · deep in thought)"},
			[]string{"· Whirring… (59s · ↓ 266 tokens · deep in thought)"}, false},
		"a tool still running, as it is drawn": {
			[]string{"● Fetch(https://example.com)", "  ⎿ \u00a0Running…", "· Sprouting… (59s · ↓ 40 tokens)"},
			[]string{"● Fetch(https://example.com)", "  ⎿ \u00a0Running…", "✢ Sprouting… (1m 9s · ↓ 40 tokens)"}, false},
		"a subagent in a command": {
			[]string{"● Explore(the code)", "  ⎿ \u00a0Bash(sleep 600)", "     Running…", "· Sprouting… (59s · ↓ 40 tokens)"},
			[]string{"● Explore(the code)", "  ⎿ \u00a0Bash(sleep 600)", "     Running…", "✢ Sprouting… (1m 9s · ↓ 40 tokens)"}, false},
		"a subagent thinking": {
			[]string{"● Explore(the code)", "  ⎿ \u00a0Initializing…", "· Sprouting… (59s · ↓ 40 tokens)"},
			[]string{"● Explore(the code)", "  ⎿ \u00a0Initializing…", "✢ Sprouting… (1m 9s · ↓ 40 tokens)"}, false},
		"two subagents": {
			[]string{"● Running 2 agents…", "· Sprouting… (59s · ↓ 40 tokens)"},
			[]string{"  Running 2 agents…", "✢ Sprouting… (1m 9s · ↓ 40 tokens)"}, false},
		"a slow hook": {
			[]string{"* Scurrying… (running Stop hook · 1m 40s · ↓ 2 tokens)"},
			[]string{"✶ Scurrying… (running Stop hook · 1m 55s · ↓ 2 tokens)"}, false},
		"a tool's bullet blinking": {
			[]string{"● A long step", "· Sketching… (8s · ↓ 20 tokens)"},
			[]string{"  A long step", "✢ Sketching… (19s · ↓ 20 tokens)"}, true},
		"no turn": {
			[]string{"● Done."}, []string{"● Done."}, false},
	} {
		t.Run(name, func(t *testing.T) {
			was, wasOK := claude(tc.before...).stillTurn()
			is, ok := claude(tc.after...).stillTurn()
			if got := wasOK && ok && was == is; got != tc.quiet {
				t.Errorf("quiet = %v: %q %v, then %q %v", got, was, wasOK, is, ok)
			}
		})
	}
}

// A line like the working one in a screen without Claude Code's footer is
// somebody's output.
func TestStillTurnNeedsTheFooter(t *testing.T) {
	s := NewScreen(100, 30)
	_, _ = io.WriteString(s, "  esc to interrupt\r\n✻ Herding… (14s)\r\n$ ")
	if sign, ok := s.stillTurn(); ok {
		t.Errorf("recognised %q", sign)
	}
}

// looking is a pump whose heartbeats are 15 seconds apart, and each look's
// answer after the time given.
func looking(screen *Screen) (look func(after time.Duration) bool, p *Pump) {
	p = NewPump(1, screen, nil)
	at := time.Now()
	p.Now = func() time.Time { return at }
	return func(after time.Duration) bool {
		for ; after > 15*time.Second; after -= 15 * time.Second {
			at = at.Add(15 * time.Second)
			p.Activity()
		}
		at = at.Add(after)
		return p.Activity().Quiet
	}, p
}

// The heartbeat says so only of a screen that has stood for quietGap, so that a
// change told in a lost heartbeat is followed by enough that say not quiet for
// the server to count anew.
func TestActivitySaysAQuietTurn(t *testing.T) {
	look, p := looking(claude("✻ Herding… (14s · ↓ 4 tokens)"))
	for _, step := range []struct {
		after time.Duration
		quiet bool
	}{{0, false}, {quietGap - 15*time.Second, false}, {15 * time.Second, true}, {time.Hour, true}} {
		if got := look(step.after); got != step.quiet {
			t.Errorf("after %v: quiet = %v", step.after, got)
		}
	}

	_, _ = io.WriteString(p.Screen, "\x1b[H● step 1\r\n✻ Herding… (19s · ↓ 4 tokens)\x1b[K")
	for _, after := range []time.Duration{15 * time.Second, 15 * time.Second, quietGap - 30*time.Second} {
		if look(after) {
			t.Errorf("quiet %v after something was printed", after)
		}
	}
	if !look(15 * time.Second) {
		t.Error("not quiet although the screen has stood again")
	}
}

// After a sleep the same screen says nothing: nobody saw what happened between.
func TestActivityForgetsAnOldLook(t *testing.T) {
	look, p := looking(claude("✻ Herding… (14s · ↓ 4 tokens)"))
	look(0)
	if !look(quietGap) {
		t.Fatal("not quiet after standing")
	}
	at := p.Now().Add(8 * time.Hour)
	p.Now = func() time.Time { return at }
	if p.Activity().Quiet {
		t.Error("quiet at the first look after a sleep")
	}
}
