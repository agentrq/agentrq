// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"context"
	"errors"
	"reflect"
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
		{name: "an empty title", req: entity.UpdateWorkflowStepRequest{Title: &empty}, wantMsg: "title is required"},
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
				var columns []any
				for _, c := range tc.columns {
					columns = append(columns, c)
				}
				e.repo.EXPECT().UpdateWorkflowStep(gomock.Any(), gomock.Any(), columns...).DoAndReturn(func(_ context.Context, s model.WorkflowStep, _ ...string) (model.WorkflowStep, error) {
					if want := tc.written(stored); !reflect.DeepEqual(s, want) {
						t.Errorf("written %+v, want %+v", s, want)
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
