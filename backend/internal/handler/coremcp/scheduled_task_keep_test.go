// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package coremcp

import (
	"context"
	"testing"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
)

// scheduleCrud reads back a scheduled task with every field the tool does
// not set, and records the update it is asked for.
type scheduleCrud struct {
	failingCrud
	updateErr error
	got       entity.UpdateScheduledTaskRequest
}

func (c *scheduleCrud) GetTask(_ context.Context, req entity.GetTaskRequest) (*entity.GetTaskResponse, error) {
	return &entity.GetTaskResponse{Task: entity.Task{ID: req.TaskID, WorkspaceID: req.WorkspaceID, Status: "cron",
		Assignee: "agent", AllowAllCommands: true, ClearContext: true,
		ChosenAgent: "codex-acp", ChosenModel: "gpt-5", ChosenEffort: "high"}}, nil
}

func (c *scheduleCrud) UpdateScheduledTask(_ context.Context, req entity.UpdateScheduledTaskRequest) (*entity.UpdateScheduledTaskResponse, error) {
	c.got = req
	if c.updateErr != nil {
		return nil, c.updateErr
	}
	return &entity.UpdateScheduledTaskResponse{Task: entity.Task{ID: req.TaskID}}, nil
}

// The update replaces the whole template, so what the tool does not set is
// kept as the task has it: editing a title must not wipe who the runs are for,
// their commands, clearing the context, or the agent, model and effort they
// run on.
func TestUpdateScheduledTaskKeepsWhatTheToolDoesNotSet(t *testing.T) {
	c := &scheduleCrud{}
	srv := &WorkspaceServer{crud: c}
	res, _, err := srv.handleUpdateScheduledTask(authedContext(), nil, UpdateScheduledTaskParams{
		WorkspaceID: base62(testWorkspace), TaskID: base62(testTriggerID), Title: "Fixed typo", Body: "b", CronSchedule: "0 9 * * *"})
	if err != nil || res.IsError {
		t.Fatalf("answered %q (%v), want the task", toolText(res), err)
	}
	want := entity.UpdateScheduledTaskRequest{UserID: c.got.UserID, WorkspaceID: testWorkspace, TaskID: testTriggerID,
		Title: "Fixed typo", Body: "b", CronSchedule: "0 9 * * *",
		Assignee: "agent", AllowAllCommands: true, ClearContext: true,
		ChosenAgent: "codex-acp", ChosenModel: "gpt-5", ChosenEffort: "high"}
	if c.got != want {
		t.Errorf("asked %+v,\nwant %+v", c.got, want)
	}

	c.updateErr = errStoreDown
	res, _, _ = srv.handleUpdateScheduledTask(authedContext(), nil, UpdateScheduledTaskParams{
		WorkspaceID: base62(testWorkspace), TaskID: base62(testTriggerID), Title: "t"})
	if !res.IsError || toolText(res) != errStoreDown.Error() {
		t.Errorf("answered %q, want the tool error %q", toolText(res), errStoreDown)
	}
}
