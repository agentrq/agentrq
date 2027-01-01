// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"testing"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/golang/mock/gomock"
)

func TestUpdateWorkflowStep(t *testing.T) {
	down := errors.New("down")
	stored := model.WorkflowStep{ID: 7, WorkflowID: 5, UserID: testUserID, EventID: 1, WorkspaceID: 1, Title: "old", Body: "b", Assignee: "agent", AllowAllCommands: true}
	// code_changed -> doc_updated already, so a step on doc_updated that emits
	// code_changed closes a loop.
	other := model.WorkflowStep{ID: 8, WorkflowID: 5, EventID: 2, EmitEventID: 3}
	title, empty, body, human := "new", "", "other", "human"
	two, one, three, emit := int64(2), int64(1), int64(3), int64(4)
	off := false

	for _, tc := range []struct {
		name string
		req  entity.UpdateWorkflowStepRequest
		ctx  context.Context
		// set up is what the repository is asked before the write.
		setup func(e *testEnv)
		// written is the step the write takes, and columns what it names;
		// nil means nothing is written.
		written func(s model.WorkflowStep) model.WorkflowStep
		columns []string
		writeAs error
		want    error
		wantMsg string
	}{
		{name: "only what is given is written", req: entity.UpdateWorkflowStepRequest{Title: &title, Body: &body},
			written: func(s model.WorkflowStep) model.WorkflowStep { s.Title, s.Body = "new", "other"; return s },
			columns: []string{"Title", "Body"}},
		{name: "a new assignee takes no allow-all along", req: entity.UpdateWorkflowStepRequest{Assignee: &human},
			written: func(s model.WorkflowStep) model.WorkflowStep {
				s.Assignee, s.AllowAllCommands = "human", false
				return s
			},
			columns: []string{"Assignee", "AllowAllCommands"}},
		{name: "nor does a move", req: entity.UpdateWorkflowStepRequest{WorkspaceID: &two},
			setup: func(e *testEnv) {
				e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(2), testUserID).Return(model.Workspace{ID: 2}, nil)
			},
			written: func(s model.WorkflowStep) model.WorkflowStep { s.WorkspaceID, s.AllowAllCommands = 2, false; return s },
			columns: []string{"WorkspaceID", "AllowAllCommands"}},
		{name: "an event to fire, and none", req: entity.UpdateWorkflowStepRequest{EmitEventID: &emit, AllowAllCommands: &off, WorkspaceID: &one},
			setup: func(e *testEnv) {
				e.repo.EXPECT().GetEvent(gomock.Any(), int64(4), testUserID).Return(model.Event{ID: 4}, nil)
			},
			written: func(s model.WorkflowStep) model.WorkflowStep { s.EmitEventID, s.AllowAllCommands = 4, false; return s },
			columns: []string{"EmitEventID", "AllowAllCommands"}},
		{name: "the steps cannot be read", setup: func(e *testEnv) {}, want: down},
		{name: "a step that is gone", req: entity.UpdateWorkflowStepRequest{ID: 99, Title: &title}, want: entity.ErrNotFound},
		{name: "an empty title", req: entity.UpdateWorkflowStepRequest{Title: &empty}, want: entity.ErrTitleRequired},
		{name: "an empty assignee", req: entity.UpdateWorkflowStepRequest{Assignee: &empty}, want: entity.ErrInvalidAssignee},
		{name: "a workspace that cannot be read", req: entity.UpdateWorkflowStepRequest{WorkspaceID: &two},
			setup: func(e *testEnv) {
				e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(2), testUserID).Return(model.Workspace{}, down)
			},
			want: down},
		{name: "an agent moving it where the person sets allow-all", ctx: entity.WithAccountServer(context.Background()),
			req: entity.UpdateWorkflowStepRequest{WorkspaceID: &two, AllowAllCommands: &[]bool{true}[0]},
			setup: func(e *testEnv) {
				e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(2), testUserID).Return(model.Workspace{ID: 2}, nil)
				e.repo.EXPECT().PersonSetsAllowAll(gomock.Any(), int64(2), testUserID).Return(true, nil)
			},
			want: entity.ErrPersonSetsAllowAll},
		{name: "an event that is not theirs", req: entity.UpdateWorkflowStepRequest{EmitEventID: &emit},
			setup: func(e *testEnv) {
				e.repo.EXPECT().GetEvent(gomock.Any(), int64(4), testUserID).Return(model.Event{}, down)
			},
			want: down},
		{name: "an event that closes a loop", req: entity.UpdateWorkflowStepRequest{ID: 9, EmitEventID: &two},
			setup: func(e *testEnv) {
				e.repo.EXPECT().GetEvent(gomock.Any(), int64(2), testUserID).Return(model.Event{ID: 2}, nil)
				// As the steps stand under the lock.
				e.repo.EXPECT().UpdateWorkflowStep(gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, s model.WorkflowStep, columnsOver stepColumns) (model.WorkflowStep, error) {
					_, err := columnsOver(s, []model.WorkflowStep{{ID: 8, WorkflowID: 5, EventID: 2, EmitEventID: s.EventID}})
					return model.WorkflowStep{}, err
				})
			},
			want: ErrWorkflowCycle},
		{name: "a write that fails", req: entity.UpdateWorkflowStepRequest{Title: &title, EmitEventID: &three},
			setup: func(e *testEnv) {
				e.repo.EXPECT().GetEvent(gomock.Any(), int64(3), testUserID).Return(model.Event{ID: 3}, nil)
			},
			written: func(s model.WorkflowStep) model.WorkflowStep { s.Title, s.EmitEventID = "new", 3; return s },
			columns: []string{"EmitEventID", "Title"}, writeAs: down, want: down},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newTestController(t)
			req := tc.req
			req.UserID, req.WorkflowID = testUserIDStr, 5
			if req.ID == 0 {
				req.ID = 7
			}
			steps := []model.WorkflowStep{stored, other, {ID: 9, WorkflowID: 5, EventID: 3, Title: "t"}}
			if tc.name == "the steps cannot be read" {
				e.repo.EXPECT().ListWorkflowStepsByWorkflow(gomock.Any(), int64(5), testUserID).Return(nil, down)
			} else {
				e.repo.EXPECT().ListWorkflowStepsByWorkflow(gomock.Any(), int64(5), testUserID).Return(steps, nil)
			}
			if tc.setup != nil {
				tc.setup(e)
			}
			if tc.written != nil {
				e.repo.EXPECT().UpdateWorkflowStep(gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, s model.WorkflowStep, columnsOver stepColumns) (model.WorkflowStep, error) {
					if want := tc.written(stored); !reflect.DeepEqual(s, want) {
						t.Errorf("written %+v, want %+v", s, want)
					}
					// Over the step as it was read.
					if columns, err := columnsOver(stored, []model.WorkflowStep{other}); err != nil || !slices.Equal(columns, tc.columns) {
						t.Errorf("columns %v, %v, want %v", columns, err, tc.columns)
					}
					return s, tc.writeAs
				})
			}
			ctx := tc.ctx
			if ctx == nil {
				ctx = context.Background()
			}
			rs, err := e.controller.UpdateWorkflowStep(ctx, req)
			switch {
			case tc.wantMsg != "":
				if err == nil || err.Error() != tc.wantMsg {
					t.Errorf("err = %v, want %q", err, tc.wantMsg)
				}
			case !errors.Is(err, tc.want):
				t.Errorf("err = %v, want %v", err, tc.want)
			case err == nil && rs.WorkflowStep.ID != 7:
				t.Errorf("answered %+v", rs)
			}
		})
	}

	if _, err := newTestController(t).controller.UpdateWorkflowStep(context.Background(), entity.UpdateWorkflowStepRequest{ID: 7}); err == nil {
		t.Error("an update by nobody was taken")
	}
}

// The write names allow-all for a step that moves from where it now is, which
// is not always where it was read.
func TestUpdateWorkflowStepMovedSinceItWasRead(t *testing.T) {
	e := newTestController(t)
	stored := model.WorkflowStep{ID: 7, WorkflowID: 5, UserID: testUserID, EventID: 1, WorkspaceID: 1, Title: "old", Assignee: "agent"}
	two := int64(2)
	e.repo.EXPECT().ListWorkflowStepsByWorkflow(gomock.Any(), int64(5), testUserID).Return([]model.WorkflowStep{stored}, nil)
	e.repo.EXPECT().GetWorkspace(gomock.Any(), two, testUserID).Return(model.Workspace{ID: two}, nil)
	e.repo.EXPECT().UpdateWorkflowStep(gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, s model.WorkflowStep, columnsOver stepColumns) (model.WorkflowStep, error) {
		elsewhere := stored
		elsewhere.AllowAllCommands = true
		want := []string{"WorkspaceID", "AllowAllCommands"}
		if columns, err := columnsOver(elsewhere, nil); err != nil || !slices.Equal(columns, want) || s.AllowAllCommands {
			t.Errorf("writes %v of %+v, %v, want %v with allow-all off", columns, s, err, want)
		}
		return s, nil
	})
	if _, err := e.controller.UpdateWorkflowStep(context.Background(), entity.UpdateWorkflowStepRequest{ID: 7, WorkflowID: 5, UserID: testUserIDStr, WorkspaceID: &two}); err != nil {
		t.Fatal(err)
	}
}

// What an edit of a scheduled task may not set, and what a new assignee takes
// along when the edit does not say.
func TestUpdateScheduledTaskSetting(t *testing.T) {
	stored := model.Task{ID: 10, WorkspaceID: 1, Status: "cron", Title: "t", Assignee: "agent", AllowAllCommands: true, CronSchedule: "0 9 * * *"}
	all := entity.KeptSchedule{Title: true, Body: true, CronSchedule: true, Assignee: true, AllowAllCommands: true, ClearContext: true, Choice: true}
	untitled, handed, nobody := all, all, all
	untitled.Title, handed.Assignee, nobody.Assignee = false, false, false

	for name, tc := range map[string]struct {
		req     entity.UpdateScheduledTaskRequest
		want    error
		columns []any
	}{
		"an emptied title":     {req: entity.UpdateScheduledTaskRequest{Keep: untitled}, want: entity.ErrTitleRequired},
		"nobody to work on it": {req: entity.UpdateScheduledTaskRequest{Keep: nobody, Assignee: "cat"}, want: entity.ErrInvalidAssignee},
		"handed to a person":   {req: entity.UpdateScheduledTaskRequest{Keep: handed, Assignee: "human"}, columns: []any{"Assignee", "AllowAllCommands"}},
		"the same assignee":    {req: entity.UpdateScheduledTaskRequest{Keep: handed, Assignee: "agent"}, columns: []any{"Assignee"}},
	} {
		t.Run(name, func(t *testing.T) {
			e := newTestController(t)
			e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(1), testUserID).Return(activeWorkspace(), nil)
			e.repo.EXPECT().GetTaskRow(gomock.Any(), int64(1), int64(10), testUserID).Return(stored, nil)
			if tc.columns != nil {
				e.repo.EXPECT().UpdateTask(gomock.Any(), gomock.Any(), tc.columns...).DoAndReturn(func(_ context.Context, m model.Task, _ ...string) (model.Task, error) {
					if m.Assignee != tc.req.Assignee || m.AllowAllCommands != (tc.req.Assignee == "agent") {
						t.Errorf("written %q, allow-all %v", m.Assignee, m.AllowAllCommands)
					}
					return m, nil
				})
			}
			tc.req.WorkspaceID, tc.req.TaskID, tc.req.UserID = 1, 10, testUserIDStr
			if _, err := e.controller.UpdateScheduledTask(context.Background(), tc.req); !errors.Is(err, tc.want) {
				t.Errorf("err = %v, want %v", err, tc.want)
			}
		})
	}
}

type stepColumns = func(model.WorkflowStep, []model.WorkflowStep) ([]string, error)

// Turned on, allow-all is written with the workspace it was turned on for, so
// a move made meanwhile does not take it along.
func TestUpdateWorkflowStepAllowAllNamesItsWorkspace(t *testing.T) {
	e := newTestController(t)
	stored := model.WorkflowStep{ID: 7, WorkflowID: 5, UserID: testUserID, EventID: 1, WorkspaceID: 1, Title: "old", Assignee: "agent"}
	on := true
	e.repo.EXPECT().ListWorkflowStepsByWorkflow(gomock.Any(), int64(5), testUserID).Return([]model.WorkflowStep{stored}, nil)
	e.repo.EXPECT().UpdateWorkflowStep(gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, s model.WorkflowStep, columnsOver stepColumns) (model.WorkflowStep, error) {
		moved := stored
		moved.WorkspaceID = 2
		want := []string{"AllowAllCommands", "WorkspaceID", "Assignee"}
		if columns, err := columnsOver(moved, nil); err != nil || !slices.Equal(columns, want) || s.WorkspaceID != 1 {
			t.Errorf("writes %v of %+v, %v, want %v for workspace 1", columns, s, err, want)
		}
		return s, nil
	})
	if _, err := e.controller.UpdateWorkflowStep(context.Background(), entity.UpdateWorkflowStepRequest{ID: 7, WorkflowID: 5, UserID: testUserIDStr, AllowAllCommands: &on}); err != nil {
		t.Fatal(err)
	}
}

// A step handed to a person takes no allow-all along, one turned on since it
// was read included.
func TestUpdateWorkflowStepHandedOverTakesNoAllowAll(t *testing.T) {
	e := newTestController(t)
	stored := model.WorkflowStep{ID: 7, WorkflowID: 5, UserID: testUserID, EventID: 1, WorkspaceID: 1, Title: "old", Assignee: "agent"}
	human := "human"
	e.repo.EXPECT().ListWorkflowStepsByWorkflow(gomock.Any(), int64(5), testUserID).Return([]model.WorkflowStep{stored}, nil)
	e.repo.EXPECT().UpdateWorkflowStep(gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, s model.WorkflowStep, columnsOver stepColumns) (model.WorkflowStep, error) {
		elsewhere := stored
		elsewhere.AllowAllCommands = true
		want := []string{"Assignee", "AllowAllCommands"}
		if columns, err := columnsOver(elsewhere, nil); err != nil || !slices.Equal(columns, want) || s.AllowAllCommands {
			t.Errorf("writes %v of %+v, %v, want %v with allow-all off", columns, s, err, want)
		}
		return s, nil
	})
	if _, err := e.controller.UpdateWorkflowStep(context.Background(), entity.UpdateWorkflowStepRequest{ID: 7, WorkflowID: 5, UserID: testUserIDStr, Assignee: &human}); err != nil {
		t.Fatal(err)
	}
}
