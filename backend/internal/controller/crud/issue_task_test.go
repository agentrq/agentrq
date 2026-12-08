// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"context"
	"errors"
	"testing"

	"github.com/golang/mock/gomock"

	"github.com/agentrq/agentrq/backend/commercial/internal/issuelink"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	mock_idgen "github.com/agentrq/agentrq/backend/internal/service/mocks/idgen"
)

// issueCopies records what each copy of links onto an issue was given.
type issueCopies struct{ got []projectrepo.IssueLinkCopy }

func (c *issueCopies) CopyIssueLinks(_ context.Context, in projectrepo.IssueLinkCopy) (int64, int, error) {
	c.got = append(c.got, in)
	return 3, 0, nil
}

// A task started on an issue gives the issue the links in its body.
func TestCreateTask_OnAnIssueCopiesItsBodysLinks(t *testing.T) {
	e := newResetEnv(t)
	ids := mock_idgen.NewMockService(gomock.NewController(t))
	ids.EXPECT().NextID().Return(int64(77)).AnyTimes()
	rec := &issueCopies{}
	c := New(Params{IDGen: ids, Repository: e.repo, Storage: e.storage,
		IssueLinks: issuelink.New(issuelink.Params{Repository: rec, IDGen: ids, Origin: "https://x.io"})})
	e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(1), testUserID).Return(activeWorkspace(), nil).AnyTimes()
	e.repo.EXPECT().CreateIssueTask(gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ context.Context, m model.Task, w projectrepo.IssueWork) (projectrepo.IssueWorkResult, error) {
			m.IssueID = w.IssueID
			return projectrepo.IssueWorkResult{Task: m}, nil
		})
	if _, err := c.CreateTask(context.Background(), entity.CreateTaskRequest{UserID: testUserIDStr, Issue: &projectentity.IssueWork{TeamID: 3, IssueID: 4},
		Task: entity.Task{Assignee: "agent", WorkspaceID: 1, Title: "ENG-4", Body: "see https://github.com/o/r/issues/9"}}); err != nil {
		t.Fatal(err)
	}
	if len(rec.got) != 1 || rec.got[0].IssueID != 4 || len(rec.got[0].Links) != 1 || rec.got[0].Links[0].URL != "https://github.com/o/r/issues/9" {
		t.Errorf("copied %+v", rec.got)
	}
}

// A task working on an issue is created with the issue linked, in one
// repository call, and starts not started; any other status is refused
// before anything is written.
func TestCreateTask_WorkingOnAnIssue(t *testing.T) {
	e := newResetEnv(t)
	e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(1), testUserID).Return(activeWorkspace(), nil).AnyTimes()
	e.repo.EXPECT().CreateIssueTask(gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ context.Context, m model.Task, w projectrepo.IssueWork) (projectrepo.IssueWorkResult, error) {
			if w.TeamID != 3 || w.IssueID != 4 || w.MapID != resetNewID || w.MaxWorkspaces != 5 || w.At.IsZero() || m.Status != "notstarted" {
				t.Errorf("CreateIssueTask(%+v, %+v), want the issue's work on a task not started", m, w)
			}
			return projectrepo.IssueWorkResult{Task: model.Task{ID: m.ID, WorkspaceID: 1, Title: m.Title, Status: m.Status}, ProjectID: 6, MappedWorkspace: 1}, nil
		})
	work := &projectentity.IssueWork{TeamID: 3, IssueID: 4, MaxWorkspaces: 5}
	rs, err := e.controller.CreateTask(context.Background(), entity.CreateTaskRequest{UserID: testUserIDStr, Issue: work,
		Task: entity.Task{Assignee: "agent", WorkspaceID: 1, Title: "ENG-4: Fix it"}})
	if err != nil {
		t.Fatal(err)
	}
	if rs.Task.ID != resetNewID || work.ProjectID != 6 || work.MappedWorkspace != 1 {
		t.Errorf("task %+v, work %+v; want the task, its project and the workspace mapped", rs.Task, work)
	}

	_, err = e.controller.CreateTask(context.Background(), entity.CreateTaskRequest{UserID: testUserIDStr, Issue: &projectentity.IssueWork{TeamID: 3, IssueID: 4},
		Task: entity.Task{Assignee: "agent", WorkspaceID: 1, Title: "later", CronSchedule: "0 9 * * *"}})
	if !errors.Is(err, projectentity.ErrIssueTaskStatus) {
		t.Errorf("a cron task for an issue returned %v, want ErrIssueTaskStatus", err)
	}
}

// A clean-up tells the members of each issue it touched, one event an issue.
func TestDeleteTask_TellsTheIssuesItTouched(t *testing.T) {
	e := newResetEnv(t)
	e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(1), testUserID).Return(activeWorkspace(), nil)
	e.repo.EXPECT().GetTask(gomock.Any(), int64(1), int64(10), testUserID).Return(model.Task{ID: 10, WorkspaceID: 1}, nil)
	e.repo.EXPECT().ListPanoDocIDsOfTask(gomock.Any(), testUserID, int64(10)).Return(nil, nil)
	e.repo.EXPECT().DeleteTask(gomock.Any(), int64(1), int64(10), testUserID).DoAndReturn(func(ctx context.Context, _, _, _ int64) error {
		projectrepo.TouchIssue(ctx, 8)
		projectrepo.TouchIssue(ctx, 7)
		return nil
	})
	if _, err := e.controller.DeleteTask(context.Background(), entity.DeleteTaskRequest{WorkspaceID: 1, TaskID: 10, UserID: testUserIDStr}); err != nil {
		t.Fatal(err)
	}
	var got []int64
	for _, ev := range *e.events {
		if ev.Action == entity.ActionIssueSync {
			if ev.ResourceType != entity.ResourceTeamIssue || ev.UserID != testUserID {
				t.Errorf("issue event %+v, want a team issue's, by the caller", ev)
			}
			got = append(got, ev.ResourceID)
		}
	}
	if len(got) != 2 || got[0] != 7 || got[1] != 8 {
		t.Errorf("issue events for %v, want 7 and 8", got)
	}
}
