// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: Apache-2.0

package stream

import (
	"regexp"
	"strings"
	"time"
)

// Claude Code says on screen that it is at work. A turn that shows no sign of
// life is told apart from a long command and a long thought by that line, and
// a screen not recognised says nothing: silence is better than a false alarm.

var (
	// workingLine is the line above the input box while a turn runs, its
	// spinner and verb with what it counts in brackets:
	// "✻ Herding… (14s · ↓ 4 tokens)".
	workingLine = regexp.MustCompile(`^[·✢✳✶✻✽*] [^…]+…(?: \(([^()]*)\))?(?: · attempt \d+/\d+)?$`)
	// apiLine is what takes its place while the API gives no answer.
	apiLine = regexp.MustCompile(`^[·✢✳✶✻✽*] (?:Waiting for API response|API error) ·`)
	// elapsed is a running time, as beside a tool's name: "· 1m 5s".
	elapsed = regexp.MustCompile(`[·(] ?(?:\d+[hm] )*\d+s\b`)
	// toolRuns is a tool call or a subagent that has not answered, which may
	// take long: an MCP call ("Calling github…"), "Running 2 agents…", or the
	// line under a tool's name. Claude Code draws a no-break space after ⎿,
	// which \s does not match.
	toolRuns = regexp.MustCompile(`^\s*(?:[●⏺] )?(?:Calling .+|Running \d+ agents)…|^[\s\x{00a0}│]*(?:⎿[\s\x{00a0}]+)?(?:Running|Initializing)…`)
	// blinks is the bullet of a tool still to answer, there at one look and
	// not at the next.
	blinks = regexp.MustCompile(`(?m)^[●⏺][ \x{00a0}]*`)
)

const (
	// turnFooter is under the input box while a turn can be interrupted.
	turnFooter = "esc to interrupt"
	// commandRuns ends the hint shown while a command Claude Code started has
	// not ended, though it may print nothing. Its key differs, as under tmux.
	commandRuns = "to run in background)"
)

// quietGap is how old a look may be for the next to be compared with it: after
// a sleep, or a while with no server to tell, nobody saw what happened between.
const quietGap = 2 * time.Minute

// quietLocked reports whether the screen shows the same turn with no sign of
// life as at the last heartbeat. p.mu is held.
func (p *Pump) quietLocked(sign string, still bool, now time.Time) bool {
	// The wall clock: the monotonic one stands still while a machine sleeps.
	now = now.Round(0)
	quiet := still && p.stillSeen && sign == p.stillSign && now.Sub(p.stillAt) < quietGap
	p.stillSign, p.stillSeen, p.stillAt = sign, still, now
	return quiet
}

// stillTurn is what the screen shows of a turn with no sign of life in it: the
// same text again means nothing has happened since. ok is false for a screen
// that shows no turn, one not recognised, a command or tool still running or a
// thought under way.
func (s *Screen) stillTurn() (sign string, ok bool) {
	s.mu.Lock()
	lines := s.linesLocked()
	s.mu.Unlock()

	working, footer := -1, false
	for i, line := range lines {
		switch {
		case apiLine.MatchString(line) || workingLine.MatchString(line):
			working, footer = i, false
		case strings.Contains(line, commandRuns) || toolRuns.MatchString(line):
			return "", false
		case strings.Contains(line, turnFooter):
			footer = true
		}
	}
	if working < 0 || !footer {
		return "", false
	}

	counted := ""
	if !apiLine.MatchString(lines[working]) {
		for part := range strings.SplitSeq(workingLine.FindStringSubmatch(lines[working])[1], " · ") {
			switch {
			// A thought the API does not show counts no tokens: its label
			// is the sign of it.
			// A hook at work is named: "running Stop hook".
			case strings.Contains(part, "thinking"), strings.Contains(part, "thought"), strings.HasPrefix(part, "running "):
				return "", false
			case strings.HasSuffix(part, "tokens"):
				counted = part
			}
		}
	}
	above := blinks.ReplaceAllString(elapsed.ReplaceAllString(strings.Join(lines[:working], "\n"), ""), "")
	return above + "\n" + counted, true
}
