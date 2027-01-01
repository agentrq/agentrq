// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"context"
	"errors"
	"testing"

	"github.com/agentrq/agentrq/backend/internal/data/model"
	"gorm.io/datatypes"
	"gorm.io/gorm"
)

var errStale = errors.New("stale")

func stepSeed(t *testing.T) (*gorm.DB, Repository) {
	db, repo := crudDB(t)
	mustCreate(t, db,
		&model.Workspace{ID: crudWS, UserID: crudUser, Name: "ws", NotificationSettings: datatypes.JSON(`{"a":true}`)},
		&model.Workflow{ID: 3, UserID: crudUser, Name: "wf", StartEventID: 1},
		&model.WorkflowStep{ID: 4, UserID: crudUser, WorkflowID: 3, EventID: 1, WorkspaceID: crudWS, Title: "one", AllowAllCommands: true},
	)
	return db, repo
}

func TestRepository_WorkflowWritesOnlyWhatIsThere(t *testing.T) {
	ctx := context.Background()
	_, repo := stepSeed(t)

	if _, err := repo.CreateWorkflowStep(ctx, model.WorkflowStep{ID: 5, UserID: crudOther, WorkflowID: 3}, allow); !errors.Is(err, ErrNotFound) {
		t.Errorf("a step into another account's workflow: %v", err)
	}
	if _, err := repo.UpdateWorkflowStep(ctx, model.WorkflowStep{ID: 99, UserID: crudUser, WorkflowID: 3}, write("Title")); !errors.Is(err, ErrNotFound) {
		t.Errorf("an update of a step that is gone: %v", err)
	}
	if _, err := repo.UpdateWorkflowStep(ctx, model.WorkflowStep{ID: 4, UserID: crudUser, WorkflowID: 99}, write("Title")); !errors.Is(err, ErrNotFound) {
		t.Errorf("an update in a workflow that is gone: %v", err)
	}
	// A new step is checked against the others as they stand, and may be
	// refused.
	full := errors.New("full")
	if _, err := repo.CreateWorkflowStep(ctx, model.WorkflowStep{ID: 5, UserID: crudUser, WorkflowID: 3}, func(steps []model.WorkflowStep) error {
		if len(steps) != 1 || steps[0].ID != 4 {
			t.Errorf("checked against %+v", steps)
		}
		return full
	}); !errors.Is(err, full) {
		t.Errorf("a refused step: %v", err)
	}
	if steps, _ := repo.ListWorkflowStepsByWorkflow(ctx, 3, crudUser); len(steps) != 1 {
		t.Errorf("a refused step left %d steps", len(steps))
	}
	got, err := repo.UpdateWorkflowStep(ctx, model.WorkflowStep{ID: 4, UserID: crudUser, WorkflowID: 3, Title: "two"}, write("Title"))
	if err != nil || got.Title != "two" || got.WorkspaceID != crudWS || !got.AllowAllCommands {
		t.Errorf("a new title: %+v, %v", got, err)
	}
	// What is written is chosen over the step and the others as they stand,
	// and may be refused.
	moved := model.WorkflowStep{ID: 4, UserID: crudUser, WorkflowID: 3, WorkspaceID: crudWS + 1}
	refused := errors.New("refused")
	if _, err := repo.UpdateWorkflowStep(ctx, moved, func(model.WorkflowStep, []model.WorkflowStep) ([]string, error) { return nil, refused }); !errors.Is(err, refused) {
		t.Errorf("a refused update: %v", err)
	}
	got, err = repo.UpdateWorkflowStep(ctx, moved, func(now model.WorkflowStep, others []model.WorkflowStep) ([]string, error) {
		if now.Title != "two" || now.WorkspaceID != crudWS || len(others) != 0 {
			t.Errorf("chosen over %+v and %+v", now, others)
		}
		return []string{"WorkspaceID", "AllowAllCommands"}, nil
	})
	if err != nil || got.WorkspaceID != crudWS+1 || got.AllowAllCommands {
		t.Errorf("a move: %+v, %v", got, err)
	}

	if _, err := repo.ReplaceWorkflow(ctx, model.Workflow{ID: 99, UserID: crudUser}, nil, nil); !errors.Is(err, ErrNotFound) {
		t.Errorf("a replace of a workflow that is gone: %v", err)
	}
	_, err = repo.ReplaceWorkflow(ctx, model.Workflow{ID: 3, UserID: crudUser, Name: "new"}, nil, func(now model.Workflow, was []model.WorkflowStep) error {
		if now.Name != "wf" || len(was) != 1 || was[0].ID != 4 {
			t.Errorf("the check saw %+v and %+v", now, was)
		}
		return errStale
	})
	if !errors.Is(err, errStale) {
		t.Errorf("a refused replace: %v", err)
	}
	if steps, _ := repo.ListWorkflowStepsByWorkflow(ctx, 3, crudUser); len(steps) != 1 {
		t.Errorf("a refused replace left %d steps", len(steps))
	}

	ws, err := repo.UpdateWorkspaceNotifications(ctx, model.Workspace{ID: crudWS, UserID: crudUser, Name: "renamed"}, func(stored datatypes.JSON) datatypes.JSON {
		if string(stored) != `{"a":true}` {
			t.Errorf("merged from %s", stored)
		}
		return datatypes.JSON(`{"b":true}`)
	}, "Name", "NotificationSettings")
	if err != nil || ws.Name != "renamed" || string(ws.NotificationSettings) != `{"b":true}` {
		t.Errorf("notifications: %+v, %v", ws, err)
	}
}

func TestRepository_WorkflowWrites_StatementFailures(t *testing.T) {
	ctx := context.Background()
	step := model.WorkflowStep{ID: 4, UserID: crudUser, WorkflowID: 3, Title: "two"}
	replace := func(r Repository) error {
		_, err := r.ReplaceWorkflow(ctx, model.Workflow{ID: 3, UserID: crudUser}, []model.WorkflowStep{{ID: 9, UserID: crudUser, WorkflowID: 3}},
			func(model.Workflow, []model.WorkflowStep) error { return nil })
		return err
	}
	update := func(r Repository) error {
		_, err := r.UpdateWorkflowStep(ctx, step, write("Title"))
		return err
	}
	notify := func(r Repository) error {
		_, err := r.UpdateWorkspaceNotifications(ctx, model.Workspace{ID: crudWS, UserID: crudUser}, func(s datatypes.JSON) datatypes.JSON { return s }, "NotificationSettings")
		return err
	}
	for _, tc := range []struct {
		name, kind, table string
		call              func(Repository) error
	}{
		{"update step: workflow", "query", "workflows", update},
		{"update step: read", "query", "workflow_steps", update},
		{"update step: write", "update", "workflow_steps", update},
		{"replace: workflow", "query", "workflows", replace},
		{"replace: steps read", "query", "workflow_steps", replace},
		{"replace: delete", "delete", "workflow_steps", replace},
		{"replace: workflow write", "update", "workflows", replace},
		{"notifications: lock", "query", "workspaces", notify},
		{"notifications: write", "update", "workspaces", notify},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db, repo := stepSeed(t)
			failOn(t, db, tc.kind, tc.table)
			wantInjected(t, tc.name, tc.call(repo))
		})
	}
}

// allow refuses no new step.
func allow([]model.WorkflowStep) error { return nil }

// write names the fields to write, whatever the row holds.
func write(columns ...string) func(model.WorkflowStep, []model.WorkflowStep) ([]string, error) {
	return func(model.WorkflowStep, []model.WorkflowStep) ([]string, error) { return columns, nil }
}
