// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package coremcp

import (
	"context"
	"strings"
	"testing"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
)

// movingCrud records the move it is asked for, and answers it with refusal
// when one is set.
type movingCrud struct {
	mockServerCrud
	got     entity.MoveTaskRequest
	refusal error
}

func (m *movingCrud) MoveTask(_ context.Context, req entity.MoveTaskRequest) (*entity.MoveTaskResponse, error) {
	m.got = req
	if m.refusal != nil {
		return nil, m.refusal
	}
	return &entity.MoveTaskResponse{Task: entity.Task{ID: req.TaskID, WorkspaceID: req.DestinationWorkspaceID, Title: "t", Status: "notstarted"}}, nil
}

// The supervisor moves only a task not started, to the workspace it names,
// and is told where the task is now.
func TestTaskTool_MoveAsksForANotStartedTaskInTheOtherWorkspace(t *testing.T) {
	fake := &movingCrud{}
	srv := &WorkspaceServer{crud: fake}
	ws, task, to := base62(testWorkspace), base62(testTriggerID), base62(testWorkspace+1)
	res := toolResult(srv.handleTask(authedContext(), nil, TaskParams{Action: "move", Payload: map[string]any{"workspaceId": ws, "taskId": task, "toWorkspaceId": to}}))
	if res.isError {
		t.Fatalf("move failed: %s", res.text)
	}
	want := entity.MoveTaskRequest{WorkspaceID: testWorkspace, TaskID: testTriggerID, DestinationWorkspaceID: testWorkspace + 1, UserID: fake.got.UserID, OnlyNotStarted: true}
	if fake.got != want || fake.got.UserID == "" {
		t.Errorf("the controller was asked %+v, want %+v from the signed-in account", fake.got, want)
	}
	if !strings.Contains(res.text, `"workspaceId":"`+to+`"`) {
		t.Errorf("move answered %s, want the task in workspace %s", res.text, to)
	}
}

// A refused move says why, as the controller put it.
func TestTaskTool_MoveSaysWhyItWasRefused(t *testing.T) {
	why := "only a not started task moves: this one is ongoing"
	srv := &WorkspaceServer{crud: &movingCrud{refusal: &entity.MoveTaskError{Message: why}}}
	res := toolResult(srv.handleTask(authedContext(), nil, TaskParams{Action: "move", Payload: map[string]any{
		"workspaceId": base62(testWorkspace), "taskId": base62(testTriggerID), "toWorkspaceId": base62(testWorkspace + 1)}}))
	if !res.isError || res.text != why {
		t.Errorf("a refused move answered %q (error %v), want the error %q", res.text, res.isError, why)
	}
}

// A payload without the workspace to move to is refused with the fields move
// takes and its example, before anything runs.
func TestTaskTool_MoveNeedsTheWorkspaceToMoveTo(t *testing.T) {
	fake := &movingCrud{}
	srv := &WorkspaceServer{crud: fake}
	res := toolResult(srv.handleTask(authedContext(), nil, TaskParams{Action: "move", Payload: map[string]any{
		"workspaceId": base62(testWorkspace), "taskId": base62(testTriggerID)}}))
	for _, want := range []string{"payload needs toWorkspaceId", "move takes {workspaceId, taskId, toWorkspaceId, verbose?}", `"toWorkspaceId": "0ZzhYQH9xKm"`} {
		if !res.isError || !strings.Contains(res.text, want) {
			t.Errorf("move without toWorkspaceId answered %q (error %v), want it to say %q", res.text, res.isError, want)
		}
	}
	if fake.got != (entity.MoveTaskRequest{}) {
		t.Errorf("the controller was asked %+v for a refused payload", fake.got)
	}
}
