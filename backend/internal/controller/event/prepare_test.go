// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package event

import (
	"context"
	"errors"
	"testing"

	"github.com/golang/mock/gomock"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
)

var errRead = errors.New("db down")

// A read that fails is an error, so whoever can try again does; something
// that is gone is not.
func TestPrepareTellsAFailedReadFromWhatIsGone(t *testing.T) {
	trigger := model.EventTrigger{ID: 2, EventID: 42, UserID: 100, WorkspaceID: 20, EmitEventID: 43, Title: "t", Body: "{{EVENT_PAYLOAD}}"}
	ws := model.Workspace{ID: 20, UserID: 100}
	for name, tc := range map[string]struct {
		list, workspace, emit error
		works                 int
		failed                bool
	}{
		"triggers unread":  {list: errRead, failed: true},
		"workspace unread": {workspace: errRead, failed: true},
		"workspace gone":   {workspace: base.ErrNotFound},
		"chained unread":   {emit: errRead, failed: true},
		"chained gone":     {emit: base.ErrNotFound, works: 1},
	} {
		t.Run(name, func(t *testing.T) {
			c, repo, _, ids := newTestController(t)
			repo.EXPECT().SystemListEventTriggersByEventID(gomock.Any(), int64(42)).Return([]model.EventTrigger{trigger}, tc.list)
			repo.EXPECT().SystemGetWorkspace(gomock.Any(), int64(20)).Return(ws, tc.workspace).MaxTimes(1)
			repo.EXPECT().GetEvent(gomock.Any(), int64(43), int64(100)).Return(model.Event{}, tc.emit).MaxTimes(1)
			ids.EXPECT().NextID().Return(int64(111)).MaxTimes(1)

			works, err := c.Prepare(context.Background(), entity.EventPublishedPayload{EventID: 42, Payload: "a\x00b"})
			if len(works) != tc.works || (err != nil) != tc.failed {
				t.Fatalf("works %d, err %v", len(works), err)
			}
			// Postgres refuses a NUL, so none reaches a task.
			if tc.works == 1 && works[0].Task.Body != "ab" {
				t.Errorf("body = %q", works[0].Task.Body)
			}
		})
	}
}

// A step whose workspace or list cannot be read fails the publish as a
// trigger's does: half a workflow would run on with nobody told.
func TestPrepareFailsOnAStepItCannotRead(t *testing.T) {
	for name, tc := range map[string]struct{ list, workspace error }{
		"steps unread":     {list: errRead},
		"workspace unread": {workspace: errRead},
	} {
		t.Run(name, func(t *testing.T) {
			c, repo, _, _ := newTestController(t)
			repo.EXPECT().SystemListWorkflowStepsByEvent(gomock.Any(), int64(7), int64(42)).
				Return([]model.WorkflowStep{{ID: 1, WorkflowID: 7, UserID: 100, EventID: 42, WorkspaceID: 20, Title: "t"}}, tc.list)
			repo.EXPECT().SystemGetWorkspace(gomock.Any(), int64(20)).Return(model.Workspace{}, tc.workspace).MaxTimes(1)
			if works, err := c.Prepare(context.Background(), entity.EventPublishedPayload{EventID: 42, WorkflowID: 7}); !errors.Is(err, errRead) || works != nil {
				t.Errorf("works %v, err %v", works, err)
			}
		})
	}
}
