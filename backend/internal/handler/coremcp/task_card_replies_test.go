// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package coremcp

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	view "github.com/agentrq/agentrq/backend/internal/data/view/api"
)

// reportedTask is a task whose agent reported with a card, asked with one,
// and was then handed to another agent.
func reportedTask() entity.Task {
	card := []any{map[string]any{"version": "1.0", "createSurface": map[string]any{"surfaceId": "s"}}}
	return entity.Task{ID: testTriggerID, WorkspaceID: testWorkspace, Status: "ongoing", Messages: []entity.Message{
		message(0, "human", "Fix the build.", nil),
		message(1, "agent", "Fixed: 412 tests pass.", map[string]any{"type": "a2ui", "surfaceId": "s", "messages": card}),
		message(2, "agent", "Release it?", map[string]any{"type": "elicitation_request", "mode": "a2ui", "status": "accept", "messages": card}),
		message(3, "human", "Handed to codex.", map[string]any{"type": "agent_handoff"}),
	}}
}

func reportedTaskServer() *WorkspaceServer {
	return taskServer(&mockTaskCrud{getTask: func(context.Context, entity.GetTaskRequest) (*entity.GetTaskResponse, error) {
		return &entity.GetTaskResponse{Task: reportedTask()}, nil
	}})
}

// A reply with a card is a message like any other, read by its text: without
// it a report looks as if it was never written. ui marks it; the card's JSON
// stays out.
func TestTaskMessages_AReplyWithACardIsInTheThread(t *testing.T) {
	srv := reportedTaskServer()
	check := func(from string, msgs []view.TaskMessage) {
		t.Helper()
		if want := []string{"Fix the build.", "Fixed: 412 tests pass.", "Release it?"}; !slices.Equal(texts(msgs), want) {
			t.Fatalf("%s: messages = %q, want %q", from, texts(msgs), want)
		}
		if msgs[0].UI || !msgs[1].UI || !msgs[2].UI {
			t.Errorf("%s: messages = %+v, want ui on the two cards only", from, msgs)
		}
	}
	got := taskMessages(t, srv, map[string]any{})
	check("messages", got.Messages)
	if got.Total != 3 {
		t.Errorf("total = %d, want 3", got.Total)
	}
	if text := textOf(t, callTask(t, srv, "messages", map[string]any{})); strings.Contains(text, "createSurface") {
		t.Errorf("messages carries a card's JSON: %s", text)
	}

	var res view.TaskResource
	readJSON(t, srv.readTask, taskURI(testWorkspace, testTriggerID), &res)
	check("the task resource", res.Messages)
}

// The list and changes date a task by the same conversation.
func TestReplyWithACard_IsTheLastMessage(t *testing.T) {
	task := reportedTask()
	task.Messages = task.Messages[:2]
	state := replyState(task, time.Now())
	if !state.LastMessageAt.Equal(threadStart.Add(time.Minute)) || state.LastMessageBy != "agent" {
		t.Errorf("state = %+v, want the card's message, by the agent", state)
	}

	got, _ := taskChanges(t, &changesCrud{res: &entity.ListTaskChangesResponse{
		Tasks:       []entity.Task{task},
		NewMessages: map[int64]int{testTriggerID: 1},
	}}, map[string]any{"since": changesSince.Format(time.RFC3339)})
	if c := got.Changes[0]; c.NewMessages != 1 || c.LastMessageBy != "agent" || c.LastMessagePreview != "Fixed: 412 tests pass." {
		t.Errorf("change = %+v, want the card's message previewed", c)
	}
}
