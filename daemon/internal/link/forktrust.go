// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: Apache-2.0

package link

import (
	"time"

	"github.com/agentrq/agentrq/daemon/internal/stream"
	"github.com/agentrq/agentrq/daemon/internal/supervisor"
)

// keyDown moves a menu's marker to the next choice.
const keyDown = "\x1b[B"

// trustForkFolder answers Claude Code's "Trust this folder?" with yes in a
// fork's folder, which agentrqd made from the parent's for the agent it starts
// there. Any other folder, or a question that names another, is the person's.
//
// "No, exit" is the choice selected first, so Enter is pressed only once the
// screen shows the marker on yes. The question comes before the
// development-channels warning: with that one shown, there is none to answer.
func (l *Link) trustForkFolder(sess *supervisor.Session, screen *stream.Screen, wait time.Duration) {
	dir, ok := l.Supervisor.InFork(sess.Dir) // its real path, as Claude Code names it
	if sess.Kind != supervisor.KindClaudeCode || !ok {
		return
	}
	deadline := time.NewTimer(wait)
	defer deadline.Stop()
	tick := time.NewTicker(devChannelPoll)
	defer tick.Stop()
	presses, last := 0, ""
	var pressed time.Time
	for {
		select {
		case <-sess.Ended():
			return
		case <-deadline.C:
			return
		case <-tick.C:
		}
		prompt, ok := screen.TrustPrompt()
		if !ok {
			if last == "\r" {
				l.Log.Info("trusted a fork's folder in Claude Code", "session", sess.ID, "dir", dir)
				return
			}
			if _, warned := screen.DevChannelPrompt(); warned {
				return
			}
			continue
		}
		if !prompt.Names(dir) {
			l.Log.Warn("left Claude Code's folder trust question for a person: it names another folder",
				"session", sess.ID, "folder", prompt.Folder, "want", dir)
			return
		}
		key := keyDown
		if prompt.Yes {
			key = "\r"
		}
		if key == last && time.Since(pressed) < devChannelRetry {
			continue
		}
		if presses == 2*devChannelPresses { // a move and an Enter each
			l.Log.Warn("left Claude Code's folder trust question for a person: it stayed after it was answered",
				"session", sess.ID, "presses", presses)
			return
		}
		if _, err := sess.PTY().Write([]byte(key)); err != nil {
			l.Log.Warn("could not answer Claude Code's folder trust question", "session", sess.ID, "error", err)
			return
		}
		presses++
		last, pressed = key, time.Now()
	}
}
