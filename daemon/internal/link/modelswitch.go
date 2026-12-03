// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: Apache-2.0

package link

import (
	"regexp"
	"strings"
	"sync"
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

// Variables only so a test need not wait them out.
var (
	// switchHold bounds how long a switch the server typed waits for a
	// question open in the terminal to be answered before it is dropped.
	switchHold = 30 * time.Second
	// switchSettle is how long the next switch waits after a /model for the
	// question it may bring up to show, at most: it comes at once or not at
	// all.
	switchSettle = time.Second
)

// modelCommand is /model as the server types it into Claude Code: the whole
// line in one frame. A person typing in the terminal sends it key by key, so a
// question they summoned is theirs to answer.
var modelCommand = regexp.MustCompile(`^/model [^\r\n]+\r$`)

// switchCommand is any switch the server types into Claude Code, /model or
// /effort, as one frame.
var switchCommand = regexp.MustCompile(`^/(model|effort) [^\r\n]+\r$`)

// typedSwitches holds the switches the server typed into each Claude Code,
// in order, while that session's typist runs.
type typedSwitches struct {
	mu     sync.Mutex
	queues map[uint64][]wire.Frame
}

// holdSwitch takes a switch the server typed into a streamed Claude Code, to
// be typed by the session's typist, and reports whether it did. Its Enter
// would answer a question open in the terminal with the choice highlighted,
// approving what nobody approved, and the server cannot see one just shown.
func (l *Link) holdSwitch(f wire.Frame) bool {
	if f.Type != wire.TypeInput || !switchCommand.Match(f.Payload) {
		return false
	}
	sess, err := l.Supervisor.Get(f.SessionID)
	if err != nil || sess.Kind != supervisor.KindClaudeCode {
		return false
	}
	pump, ok := l.streams.get(f.SessionID)
	if !ok {
		return false
	}
	l.switches.mu.Lock()
	if l.switches.queues == nil {
		l.switches.queues = map[uint64][]wire.Frame{}
	}
	q, running := l.switches.queues[f.SessionID]
	l.switches.queues[f.SessionID] = append(q, f)
	l.switches.mu.Unlock()
	if !running {
		go l.typeSwitches(sess, pump.Screen)
	}
	return true
}

// typeSwitches types a session's held switches one at a time, each once no
// question is open; a /model's own "Switch model?" is answered first. One a
// question outlasts switchHold for is dropped, and left for the person.
func (l *Link) typeSwitches(sess *supervisor.Session, screen *stream.Screen) {
	for {
		l.switches.mu.Lock()
		q := l.switches.queues[sess.ID]
		if len(q) == 0 {
			delete(l.switches.queues, sess.ID)
			l.switches.mu.Unlock()
			return
		}
		f := q[0]
		l.switches.queues[sess.ID] = q[1:]
		l.switches.mu.Unlock()
		if !l.awaitNoQuestion(sess, screen, switchHold) {
			l.Log.Warn("did not type a switch AgentRQ asked for: a question stayed open in the terminal",
				"session", sess.ID, "command", strings.TrimSpace(string(f.Payload)))
			continue
		}
		if err := l.Supervisor.HandleFrame(l.Profile, f); err != nil {
			l.Log.Warn("could not type a switch AgentRQ asked for", "session", sess.ID, "error", err)
			continue
		}
		if modelCommand.Match(f.Payload) {
			go l.confirmModelSwitch(sess, screen, modelSwitchWait)
			l.awaitQuestion(sess, screen, switchSettle)
		}
	}
}

// awaitNoQuestion waits up to wait for the screen to show no question, and
// reports whether it does; false once the session ends.
func (l *Link) awaitNoQuestion(sess *supervisor.Session, screen *stream.Screen, wait time.Duration) bool {
	if !screen.Asking() {
		return true
	}
	deadline := time.NewTimer(wait)
	defer deadline.Stop()
	tick := time.NewTicker(modelSwitchPoll)
	defer tick.Stop()
	for {
		select {
		case <-sess.Ended():
			return false
		case <-deadline.C:
			return false
		case <-tick.C:
			if !screen.Asking() {
				return true
			}
		}
	}
}

// awaitQuestion waits up to wait for the screen to show a question, or for
// the session to end.
func (l *Link) awaitQuestion(sess *supervisor.Session, screen *stream.Screen, wait time.Duration) {
	deadline := time.NewTimer(wait)
	defer deadline.Stop()
	tick := time.NewTicker(modelSwitchPoll)
	defer tick.Stop()
	for !screen.Asking() {
		select {
		case <-sess.Ended():
			return
		case <-deadline.C:
			return
		case <-tick.C:
		}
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
