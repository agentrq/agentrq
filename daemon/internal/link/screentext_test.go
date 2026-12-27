// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: Apache-2.0

package link

import (
	"encoding/json"
	"io"
	"strings"
	"testing"

	"github.com/agentrq/agentrq/daemon/wire"
)

// The question goes with "asking", and the last screen goes before the report
// of the session's end, while the backend still knows whose it is.
func TestTheQuestionAndTheLastScreenAreSent(t *testing.T) {
	quickQuestions(t)
	b := newBackend(t)
	h := start(t, b)
	restoreClaudeCode(t, h, "agentrq-workspace")
	if _, err := h.tty.outW.Write(permissionQuestion); err != nil {
		t.Fatal(err)
	}
	var question string
	waitFor(t, func() bool {
		for _, c := range b.controls(t, wire.OpSessionAsking) {
			var a wire.SessionAsking
			if json.Unmarshal(c.Body, &a) == nil && a.Asking {
				question = a.Question
				return true
			}
		}
		return false
	}, "the question was never told")
	for _, want := range []string{"rm -rf build/", "Do you want to proceed?", "❯ 1. Yes"} {
		if !strings.Contains(question, want) {
			t.Errorf("question = %q, want %q in it", question, want)
		}
	}

	body, _ := json.Marshal(wire.KillSession{SessionID: 9})
	f, err := wire.ControlFrame(wire.Control{Op: wire.OpKillSession, Body: body})
	if err != nil {
		t.Fatal(err)
	}
	b.send(t, f)

	// The order the backend heard them in.
	var screen, ended int
	waitFor(t, func() bool {
		screen, ended = 0, 0
		for i, f := range b.frames() {
			c, err := wire.ParseControl(f)
			if f.Type != wire.TypeControl || err != nil {
				continue
			}
			var st wire.SessionState
			var sc wire.SessionScreen
			switch {
			case c.Op == wire.OpSessionScreen && screen == 0 && json.Unmarshal(c.Body, &sc) == nil &&
				sc.SessionID == 9 && strings.Contains(sc.Text, "Do you want to proceed?"):
				screen = i + 1
			case c.Op == wire.OpSessionState && ended == 0 && json.Unmarshal(c.Body, &st) == nil && st.State == "killed":
				ended = i + 1
			}
		}
		return screen > 0 && ended > 0
	}, "the last screen or the end was never sent")
	if screen > ended {
		t.Errorf("the screen came after the end: %d, %d", screen, ended)
	}
}

func TestOnlyTheLastClosedScreensAreKept(t *testing.T) {
	s := newStreams()
	for id := uint64(1); id <= endedScreens+2; id++ {
		p := s.open(id, 40, 5, discard{})
		_, _ = io.WriteString(p.Screen, "bye")
		s.remove(id)
	}
	if got := s.lastScreen(1); got != "" {
		t.Errorf("the oldest is still kept: %q", got)
	}
	if got := s.lastScreen(endedScreens + 2); got != "bye" {
		t.Errorf("lastScreen = %q", got)
	}
	// Taken once, and nothing for a session never seen.
	if s.lastScreen(endedScreens+2) != "" || s.lastScreen(999) != "" {
		t.Error("a screen was handed out twice")
	}
}
