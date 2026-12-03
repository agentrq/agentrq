// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: Apache-2.0

package link

import (
	"regexp"
	"time"

	"github.com/agentrq/agentrq/daemon/internal/stream"
	"github.com/agentrq/agentrq/daemon/internal/supervisor"
	"github.com/agentrq/agentrq/daemon/wire"
)

const (
	// modelSwitchWait bounds the watch: the question comes at once or not at
	// all, when the conversation is not cached for another model.
	modelSwitchWait    = 15 * time.Second
	modelSwitchPoll    = 200 * time.Millisecond
	modelSwitchRetry   = time.Second
	modelSwitchPresses = 3
)

// modelCommand is /model as the server types it into Claude Code: the whole
// line in one frame. A person typing in the terminal sends it key by key, so a
// question they summoned is theirs to answer.
var modelCommand = regexp.MustCompile(`^/model [^\r\n]+\r$`)

// watchModelSwitch answers the question a /model the server typed brings up.
func (l *Link) watchModelSwitch(f wire.Frame) {
	if f.Type != wire.TypeInput || !modelCommand.Match(f.Payload) {
		return
	}
	sess, err := l.Supervisor.Get(f.SessionID)
	if err != nil || sess.Kind != supervisor.KindClaudeCode {
		return
	}
	if pump, ok := l.streams.get(f.SessionID); ok {
		go l.confirmModelSwitch(sess, pump.Screen, modelSwitchWait)
	}
}

// confirmModelSwitch presses Enter on Claude Code's "Switch model?" while its
// first choice, "Yes, switch to …", is selected: the switch the person picked in
// AgentRQ, asked again because the conversation is cached for another model.
// Bounded like the development-channels warning: a question that never comes,
// or stays, is left for a person.
func (l *Link) confirmModelSwitch(sess *supervisor.Session, screen *stream.Screen, wait time.Duration) {
	deadline := time.NewTimer(wait)
	defer deadline.Stop()
	tick := time.NewTicker(modelSwitchPoll)
	defer tick.Stop()
	presses := 0
	var pressed time.Time
	for {
		select {
		case <-sess.Ended():
			return
		case <-deadline.C:
			return
		case <-tick.C:
		}
		asked := screen.ModelSwitchPrompt()
		switch {
		case !asked && presses > 0:
			l.Log.Info("confirmed Claude Code's model switch that AgentRQ asked for", "session", sess.ID)
			return
		case !asked:
			continue
		case presses > 0 && time.Since(pressed) < modelSwitchRetry:
			continue
		case presses == modelSwitchPresses:
			l.Log.Warn("left Claude Code's model switch question for a person: it stayed after Enter was pressed",
				"session", sess.ID, "presses", presses)
			return
		}
		if _, err := sess.PTY().Write([]byte("\r")); err != nil {
			l.Log.Warn("could not confirm Claude Code's model switch", "session", sess.ID, "error", err)
			return
		}
		presses++
		pressed = time.Now()
	}
}
