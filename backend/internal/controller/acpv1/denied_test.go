// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package acpv1

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/internal/controller/agentlink"
)

const deniedReply = "42|⚠️ The agent stopped because you denied a command. It waits for you: write what it should do instead."

// firstTurn is a turn on task 42, with the prompt that started it.
func firstTurn(t *testing.T, o agentOpts) (*recorder, *agent, agentlink.Link, rpcMessage) {
	t.Helper()
	rec := &recorder{}
	a := startAgentWith(t, rec, o)
	l := a.readyAsking(rec)
	l.DeliverTask(context.Background(), 42, "go")
	return rec, a, l, a.expect("session/prompt")
}

// ends waits for the n-th turn end of task 42 and reports what it posted.
func (r *recorder) posted(t *testing.T, n int) (replies []string, blocked []int64, noted string) {
	t.Helper()
	r.wait(t, func() bool { return r.ends(42) == n })
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.replies), slices.Clone(r.blocked), r.noted
}

func promptText(t *testing.T, m rpcMessage) string {
	t.Helper()
	var p promptRequest
	if err := json.Unmarshal(m.Params, &p); err != nil || len(p.Prompt) == 0 {
		t.Fatalf("the prompt %s: %v", m.Params, err)
	}
	return p.Prompt[0].Text
}

// An agent whose only no ends its turn leaves a task nobody works on: the
// person is told why, and the task waits for them. The agent is then told it
// was a no, before the person's next message.
func TestATurnTheAgentEndsOnADenialWaitsForThePerson(t *testing.T) {
	rec, a, l, p := firstTurn(t, agentOpts{})
	rec.mu.Lock()
	rec.denied = "rm -rf build"
	rec.mu.Unlock()
	before := time.Now()
	a.answer(p, `{"stopReason":"cancelled"}`)

	replies, blocked, noted := rec.posted(t, 1)
	if !slices.Contains(replies, deniedReply) || !slices.Equal(blocked, []int64{42}) || noted != "rm -rf build" {
		t.Fatalf("posted %q, blocked %v, noted %q", replies, blocked, noted)
	}
	rec.mu.Lock()
	since := rec.deniedSince
	rec.mu.Unlock()
	if since.IsZero() || since.After(before) {
		t.Errorf("asked for the turn since %v, which started before %v", since, before)
	}

	l.DeliverTask(context.Background(), 42, "[Reply to task x] try something else")
	want := "The person denied this command:\nrm -rf build\nDo not run it again unless they ask for it.\n\n[Reply to task x] try something else"
	if got := promptText(t, a.expect("session/prompt")); got != want {
		t.Errorf("prompted with %q, want %q", got, want)
	}
}

// The note is for a turn the agent ended itself over a person's no: not for
// the person's own Stop, an agent that went on, or a turn nobody denied in.
func TestNoDenialNoteForAnyOtherEnd(t *testing.T) {
	for name, c := range map[string]struct {
		denied string
		end    string
		stop   bool
	}{
		"the person pressed Stop":        {denied: "rm x", end: "cancelled", stop: true},
		"the agent went on and finished": {denied: "rm x", end: "end_turn"},
		"nothing was denied":             {end: "cancelled"},
	} {
		t.Run(name, func(t *testing.T) {
			rec, a, l, p := firstTurn(t, agentOpts{})
			rec.mu.Lock()
			rec.denied = c.denied
			rec.mu.Unlock()
			if c.stop {
				l.CancelTask(context.Background(), 42)
				a.expect("session/cancel")
			}
			a.answer(p, `{"stopReason":"`+c.end+`"}`)
			replies, blocked, noted := rec.posted(t, 1)
			if slices.ContainsFunc(replies, func(r string) bool { return strings.Contains(r, "denied") }) || len(blocked) != 0 || noted != "" {
				t.Fatalf("posted %q, blocked %v, noted %q", replies, blocked, noted)
			}
			// The next turn's Stop is its own: it starts again from nothing.
			l.DeliverTask(context.Background(), 42, "next")
			next := a.expect("session/prompt")
			if got := promptText(t, next); got != "next" {
				t.Errorf("prompted with %q", got)
			}
			rec.mu.Lock()
			rec.denied = "rm y"
			rec.mu.Unlock()
			a.answer(next, `{"stopReason":"cancelled"}`)
			if _, _, noted := rec.posted(t, 2); noted != "rm y" {
				t.Errorf("the next turn noted %q", noted)
			}
		})
	}
}

// A request nobody answered in time is cancelled by AgentRQ, not ended by the
// agent over a no.
func TestNoDenialNoteForATimedOutRequest(t *testing.T) {
	shrink(t, &defaultPermissionWait, 20*time.Millisecond)
	rec, a, _, p := firstTurn(t, agentOpts{})
	rec.mu.Lock()
	rec.denied = "rm x"
	rec.mu.Unlock()
	a.request(5, methodRequestPermission, `{"sessionId":"sess-1","toolCall":{"toolCallId":"c1","title":"ls"},"options":[{"optionId":"yes","kind":"allow_once"},{"optionId":"cancel","kind":"reject_once"}]}`)
	a.expect("session/cancel")
	a.answer(p, `{"stopReason":"cancelled"}`)
	if _, _, noted := rec.posted(t, 1); noted != "" {
		t.Errorf("noted %q", noted)
	}
}

// The task waits for the person also when the note cannot be posted.
func TestADenialNoteThatCannotBePosted(t *testing.T) {
	rec, a, _, p := firstTurn(t, agentOpts{})
	rec.mu.Lock()
	rec.denied, rec.failReply = "rm x", errors.New("no database")
	rec.mu.Unlock()
	a.answer(p, `{"stopReason":"cancelled"}`)
	if _, blocked, _ := rec.posted(t, 1); !slices.Equal(blocked, []int64{42}) {
		t.Errorf("blocked %v: the task still waits for the person", blocked)
	}
}
