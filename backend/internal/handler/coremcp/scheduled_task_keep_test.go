// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package coremcp

import (
	"context"
	"testing"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
)

// scheduleCrud records the update it is asked for.
type scheduleCrud struct {
	failingCrud
	updateErr error
	got       entity.UpdateScheduledTaskRequest
}

func (c *scheduleCrud) UpdateScheduledTask(_ context.Context, req entity.UpdateScheduledTaskRequest) (*entity.UpdateScheduledTaskResponse, error) {
	c.got = req
	if c.updateErr != nil {
		return nil, c.updateErr
	}
	return &entity.UpdateScheduledTaskResponse{Task: entity.Task{ID: req.TaskID}}, nil
}

// The tool sets the title, body and schedule, and asks for the rest to be left
// as stored: it neither reads them nor sends them back.
func TestUpdateScheduledTaskKeepsWhatTheToolDoesNotSet(t *testing.T) {
	c := &scheduleCrud{}
	srv := &WorkspaceServer{crud: c}
	res, _, err := srv.handleUpdateScheduledTask(authedContext(), nil, UpdateScheduledTaskParams{
		WorkspaceID: base62(testWorkspace), TaskID: base62(testTriggerID), Title: new("Fixed typo"), Body: new("b"), CronSchedule: new("0 9 * * *")})
	if err != nil || res.IsError {
		t.Fatalf("answered %q (%v), want the task", toolText(res), err)
	}
	want := entity.UpdateScheduledTaskRequest{UserID: c.got.UserID, WorkspaceID: testWorkspace, TaskID: testTriggerID,
		Title: "Fixed typo", Body: "b", CronSchedule: "0 9 * * *",
		KeepRunSettings: true}
	if c.got != want {
		t.Errorf("asked %+v,\nwant %+v", c.got, want)
	}

	// A field left out is kept, and one sent empty is emptied.
	for name, tc := range map[string]struct {
		sent UpdateScheduledTaskParams
		want entity.UpdateScheduledTaskRequest
	}{
		"the title alone":    {UpdateScheduledTaskParams{Title: new("t")}, entity.UpdateScheduledTaskRequest{Title: "t", Keep: entity.KeptSchedule{Body: true, CronSchedule: true}}},
		"the body alone":     {UpdateScheduledTaskParams{Body: new("b")}, entity.UpdateScheduledTaskRequest{Body: "b", Keep: entity.KeptSchedule{Title: true, CronSchedule: true}}},
		"an empty schedule":  {UpdateScheduledTaskParams{CronSchedule: new("")}, entity.UpdateScheduledTaskRequest{Keep: entity.KeptSchedule{Title: true, Body: true}}},
		"nothing but the id": {UpdateScheduledTaskParams{}, entity.UpdateScheduledTaskRequest{Keep: entity.KeptSchedule{Title: true, Body: true, CronSchedule: true}}},
	} {
		tc.sent.WorkspaceID, tc.sent.TaskID = base62(testWorkspace), base62(testTriggerID)
		tc.want.UserID, tc.want.WorkspaceID, tc.want.TaskID, tc.want.KeepRunSettings = c.got.UserID, testWorkspace, testTriggerID, true
		if _, _, err := srv.handleUpdateScheduledTask(authedContext(), nil, tc.sent); err != nil || c.got != tc.want {
			t.Errorf("%s: asked %+v (%v),\nwant %+v", name, c.got, err, tc.want)
		}
	}

	c.updateErr = errStoreDown
	res, _, _ = srv.handleUpdateScheduledTask(authedContext(), nil, UpdateScheduledTaskParams{
		WorkspaceID: base62(testWorkspace), TaskID: base62(testTriggerID), Title: new("t")})
	if !res.IsError || toolText(res) != errStoreDown.Error() {
		t.Errorf("answered %q, want the tool error %q", toolText(res), errStoreDown)
	}
}
