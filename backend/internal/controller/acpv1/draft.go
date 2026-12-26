// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package acpv1

import (
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/agentrq/agentrq/backend/internal/controller/agentlink"
	"github.com/agentrq/agentrq/backend/internal/service/recovery"
)

// The draft: the answer of a turn still running, shown as the agent writes it.
// It is the reply buffer itself, so the final message is unchanged; the draft
// only remembers how much of it the pages were sent.
const (
	draftFullEvery      = 20  // every this many frames is the whole draft, so a dropped one heals
	maxThoughtLineBytes = 200 // the reasoning line, cut at its first sentence's end or here
)

// draft is what of a session's turn the pages have been sent. Its lock is held
// while a frame goes out, so the turn's end never crosses a late frame.
type draft struct {
	mu      sync.Mutex
	open    bool        // a turn's prompt is running: only then do chunks make frames
	gen     uint64      // the turn's end moves it on, so a frame due before is dropped
	timer   *time.Timer // the next frame, when one is due
	last    time.Time   // when the last frame went
	turn    int64       // 0 until the turn's first frame
	sent    int         // bytes of the reply sent
	frames  int
	thought string
}

// draftThought shows the start of the reasoning the agent is writing.
func (e *engineV1) draftThought(s *session) {
	line := thoughtLine(s.proj.thoughtSoFar(2 * maxThoughtLineBytes))
	s.draft.mu.Lock()
	changed := s.draft.open && line != "" && line != s.draft.thought
	if changed {
		s.draft.thought = line
	}
	s.draft.mu.Unlock()
	if changed {
		e.scheduleDraft(s)
	}
}

// scheduleDraft sends the draft as soon as the session's last frame is
// draftEvery old (a turn of thousands of tiny chunks still makes a handful of
// frames a second), once however many chunks arrive meanwhile.
func (e *engineV1) scheduleDraft(s *session) {
	d := &s.draft
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.open || d.timer != nil {
		return
	}
	gen := d.gen
	d.timer = time.AfterFunc(max(0, e.lim.draft-time.Since(d.last)), func() {
		defer recovery.Log("acp: sending a draft", e.c.fail)
		e.sendDraft(s, gen)
	})
}

// sendDraft sends one frame: the whole draft on the turn's first frame and
// every draftFullEvery after it, else what was added since the last.
func (e *engineV1) sendDraft(s *session, gen uint64) {
	d := &s.draft
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.gen != gen {
		return // the turn ended while this frame waited
	}
	d.timer = nil
	taskID := e.taskOf(s)
	if taskID == 0 || e.isEnding() {
		return
	}
	text := s.proj.replySoFar()
	if d.turn == 0 {
		d.turn = time.Now().UnixMilli()
	}
	frame := agentlink.Draft{Turn: d.turn, Thought: d.thought, Offset: 0, Text: text, Full: true}
	// A shorter text than was sent is a reply taken meanwhile: whole again.
	if d.frames%draftFullEvery != 0 && d.sent <= len(text) {
		frame.Offset, frame.Text, frame.Full = d.sent, text[d.sent:], false
	}
	d.sent, d.last = len(text), time.Now()
	d.frames++
	e.ws.StreamAgentDraft(e.ctx, e.linkID, taskID, frame)
}

// openDraft starts a turn's draft, as its prompt goes to the agent: what it
// writes before (a load's replay) or after (past its turn's end) is no draft.
func (e *engineV1) openDraft(s *session) {
	s.draft.mu.Lock()
	s.draft.open = true
	s.draft.mu.Unlock()
}

// endDraft ends the turn's draft before its reply is posted: no frame goes
// after it, until the next turn opens one. It reports whether any went at all.
func (e *engineV1) endDraft(s *session) bool {
	d := &s.draft
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.timer != nil {
		d.timer.Stop()
	}
	streamed := d.frames > 0
	d.gen++
	d.open, d.timer, d.last, d.turn, d.sent, d.frames, d.thought = false, nil, time.Time{}, 0, 0, 0, ""
	return streamed
}

// thoughtLine is the first sentence of some reasoning, on one line and at
// most maxThoughtLineBytes long. A sentence ends at a stop before a space, so
// a file name or a version does not end it.
func thoughtLine(thought string) string {
	line := strings.Join(strings.Fields(thought), " ")
	for i := 0; i+1 < len(line); i++ {
		if strings.IndexByte(".!?", line[i]) >= 0 && line[i+1] == ' ' {
			line = line[:i+1]
			break
		}
	}
	if len(line) > maxThoughtLineBytes {
		cut := maxThoughtLineBytes
		for !utf8.RuneStart(line[cut]) {
			cut--
		}
		line = strings.TrimSpace(line[:cut]) + "…"
	}
	return line
}
