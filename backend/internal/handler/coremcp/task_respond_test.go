// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package coremcp

import (
	"cmp"
	"context"
	"testing"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
)

// respondCrud holds one task's messages and notes what respond did to it.
type respondCrud struct {
	mockServerCrud
	status   string
	messages []entity.Message
	did      []string
}

func (c *respondCrud) GetTask(_ context.Context, req entity.GetTaskRequest) (*entity.GetTaskResponse, error) {
	if req.UserID != getUserID(authedContext()) || req.WorkspaceID != testWorkspace || req.TaskID != testTriggerID {
		return nil, errStoreDown
	}
	return &entity.GetTaskResponse{Task: entity.Task{ID: req.TaskID, Status: c.status, Messages: c.messages}}, nil
}

func (c *respondCrud) RespondToTask(_ context.Context, req entity.RespondToTaskRequest) (*entity.RespondToTaskResponse, error) {
	c.did = append(c.did, req.Action)
	return &entity.RespondToTaskResponse{Task: entity.Task{ID: req.TaskID}}, nil
}

// Setting the task ongoing would read as having allowed the request, which
// goes on waiting; a task that has one can still be rejected or written to.
// A card left pending on a finished task, by a server restart or an agent that
// went away, refuses nothing: the web app does not count it either.
func TestRespond_AllowIsRefusedWhileAPermissionRequestWaits(t *testing.T) {
	const refusal = "a permission request waits on this task: respond never answers a permission request: the person does, on its card in AgentRQ."
	card := func(kind, status string) entity.Message {
		return entity.Message{Metadata: map[string]any{"type": kind, "status": status}}
	}
	waiting := []entity.Message{{Text: "hi"}, card("permission_request", "allow"), card("permission_request", "pending")}
	for _, tc := range []struct {
		name, action string
		messages     []entity.Message
		refused      bool
		status       string // the task's, ongoing when empty
	}{
		{"allow, one waits", "allow", waiting, true, ""},
		{"allow_all, one waits", "allow_all", waiting, true, ""},
		{"reject, one waits", "reject", waiting, false, ""},
		{"text, one waits", "text", waiting, false, ""},
		{"allow, all answered", "allow", waiting[:2], false, ""},
		{"allow_all, a question waits", "allow_all", []entity.Message{card("elicitation_request", "pending")}, false, ""},
		{"allow, blocked", "allow", waiting, true, "blocked"},
		{"allow, not started", "allow", waiting, true, "notstarted"},
		{"allow, completed", "allow", waiting, false, "completed"},
		{"allow_all, rejected", "allow_all", waiting, false, "rejected"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := &respondCrud{status: cmp.Or(tc.status, "ongoing"), messages: tc.messages}
			res := toolResult((&WorkspaceServer{crud: c}).handleTask(authedContext(), nil, TaskParams{Action: "respond", Payload: map[string]any{
				"workspaceId": base62(testWorkspace), "taskId": base62(testTriggerID), "action": tc.action,
			}}))
			if tc.refused {
				if !res.isError || res.text != refusal || len(c.did) != 0 {
					t.Errorf("answered %q (error %v) and did %v, want only the refusal", res.text, res.isError, c.did)
				}
				return
			}
			if res.isError || len(c.did) != 1 || c.did[0] != tc.action {
				t.Errorf("answered %q (error %v) and did %v, want %s done", res.text, res.isError, c.did, tc.action)
			}
		})
	}
}
