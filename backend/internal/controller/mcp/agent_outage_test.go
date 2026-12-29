// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"context"
	"strings"
	"testing"
	"time"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
)

// leftOngoing is a workspace server whose task 42 is the agent's and ongoing,
// its turn over.
func leftOngoing(t *testing.T) (*moving, *entity.Task) {
	t.Helper()
	m := newMoving(t)
	m.store.running = nil
	task := &entity.Task{Status: "ongoing", Assignee: "agent"}
	read := m.ps.getTask
	m.ps.getTask = func(ctx context.Context, id int64) (entity.Task, error) {
		got, err := read(ctx, id)
		got.Status, got.Assignee = task.Status, task.Assignee
		return got, err
	}
	m.says(1, 1, "human", `{}`)
	m.says(2, 2, "agent", `{}`)
	m.says(3, 3, "agent", `{"type":"agent_usage"}`)
	return m, task
}

func TestAskAfterOutage(t *testing.T) {
	ctx := context.Background()

	t.Run("asks once, marked as the running turn, and puts the hourly check off", func(t *testing.T) {
		m, _ := leftOngoing(t)
		m.ps.lastUpdateCheckAt = time.Now().Add(-2 * time.Hour)
		turn, question, ok := m.ps.AskAfterOutage(ctx, 42)
		if !ok || !turn.Asked || turn.TaskID != 42 || !strings.Contains(question, task42ID) {
			t.Fatalf("AskAfterOutage = %+v, %q, %v", turn, question, ok)
		}
		if m.store.running == nil || !turn.Held(*m.store.running) {
			t.Fatalf("marked %+v, want %+v", m.store.running, turn)
		}
		if time.Since(m.ps.lastUpdateCheckAt) > time.Minute {
			t.Error("the hourly check is due right behind it")
		}
		if _, _, ok := m.ps.AskAfterOutage(ctx, 42); ok {
			t.Error("asked a second time, or into a running turn")
		}
	})

	for name, spoil := range map[string]func(*moving, *entity.Task){
		"with no store":                    func(m *moving, _ *entity.Task) { m.ps.SetAgentSessions(nil) },
		"when it cannot be marked":         func(m *moving, _ *entity.Task) { m.store.claimErr = errNoDatabase },
		"when the task cannot be read":     func(m *moving, _ *entity.Task) { m.readErr = errNoDatabase },
		"about a completed task":           func(_ *moving, task *entity.Task) { task.Status = "completed" },
		"about a blocked task":             func(_ *moving, task *entity.Task) { task.Status = "blocked" },
		"about a person's own task":        func(_ *moving, task *entity.Task) { task.Assignee = "human" },
		"in an archived workspace":         func(m *moving, _ *entity.Task) { at := time.Now(); m.ps.archivedAt = &at },
		"while an approval waits":          func(m *moving, _ *entity.Task) { m.says(4, 4, "agent", lsCard) },
		"while a question waits":           func(m *moving, _ *entity.Task) { m.says(4, 4, "agent", whichOne) },
		"while a message waits for it":     func(m *moving, _ *entity.Task) { m.says(4, 4, "human", `{}`); m.msgs[3].WaitsForAgent = true },
		"after the agent asked the person": func(m *moving, _ *entity.Task) { m.msgs[1].Text = "Shall I push it? \n" },
		"after a question, then a closing line": func(m *moving, _ *entity.Task) {
			m.msgs[1].Text = "Shall I push it?"
			m.says(4, 4, "agent", `{}`)
		},
		"while a card's button waits": func(m *moving, _ *entity.Task) {
			m.says(4, 4, "agent", `{"type":"a2ui","messages":[{"updateComponents":{"components":[{"component":"Button","action": {"event": {"name":"main"}}}]}}]}`)
		},
		"after a card that asks in words": func(m *moving, _ *entity.Task) {
			m.says(4, 4, "agent", `{"type":"a2ui"}`)
			m.msgs[3].Text = "Which branch?"
		},
	} {
		t.Run("asks nothing "+name, func(t *testing.T) {
			m, task := leftOngoing(t)
			spoil(m, task)
			if _, _, ok := m.ps.AskAfterOutage(ctx, 42); ok {
				t.Fatal("the agent is asked")
			}
		})
	}

	t.Run("an answered question of the agent's is no reason to wait", func(t *testing.T) {
		m, _ := leftOngoing(t)
		m.msgs[1].Text = "Shall I push it?"
		m.says(4, 4, "human", `{}`)
		if !m.ps.LeftUnfinished(ctx, 42) {
			t.Fatal("the task waits for a person who has answered")
		}
	})

	t.Run("a card that shows the result, with a link, waits for nobody", func(t *testing.T) {
		m, _ := leftOngoing(t)
		m.says(4, 4, "agent", `{"type":"a2ui","messages":[{"updateComponents":{"components":[{"component":"Button","action":{"functionCall":{"call":"openUrl"}}}]}}]}`)
		if !m.ps.LeftUnfinished(ctx, 42) {
			t.Fatal("the task waits for a person who has nothing to answer")
		}
	})

	t.Run("a question answered on its own card does not wait", func(t *testing.T) {
		m, _ := leftOngoing(t)
		m.says(4, 4, "agent", `{"type":"elicitation_request","status":"answered"}`)
		m.msgs[3].Text = "Which one?"
		if !m.ps.LeftUnfinished(ctx, 42) {
			t.Fatal("the task waits for an answer it has")
		}
	})
}

func TestQuestionMark(t *testing.T) {
	for text, want := range map[string]bool{
		"Shall I push it?": true, "**Shall I push it?**": true, "He said \"push it?\"": true, "Shall I? Waiting for you.": true,
		"要我推送吗？": true, "要我推送吗？谢谢": true, "هل أدفعه؟": true, "Je pousse ?": true,
		"Done.": false, "See https://example.com/a?b=c for it.": false, "": false,
	} {
		if got := questionMark.MatchString(text); got != want {
			t.Errorf("%q asks: %v, want %v", text, got, want)
		}
	}
}
