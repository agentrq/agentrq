// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"context"
	"errors"
	"testing"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/glebarez/sqlite"
	"github.com/golang/mock/gomock"
	"gorm.io/gorm"
)

// The ids of the caller's own things, and of another account's.
const (
	myWorkspace, theirWorkspace = int64(1), int64(2)
	myEvent, theirEvent         = int64(11), int64(12)
	myWorkflow, theirWorkflow   = int64(21), int64(22)
	myTrigger                   = int64(31)
	myTask, theirTask           = int64(41), int64(42)
	noSuchID                    = int64(999)
)

func newTwoAccountController(t *testing.T) *controller {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{TranslateError: true})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := db.AutoMigrate(&model.Workspace{}, &model.MergedWorkspace{}, &model.Event{}, &model.EventTrigger{}, &model.Workflow{}, &model.WorkflowStep{}, &model.Task{}, &model.TaskStateTransition{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	other := testUserID + 1
	for _, row := range []any{
		&model.Workspace{ID: myWorkspace, UserID: testUserID, Name: "mine"},
		&model.Workspace{ID: theirWorkspace, UserID: other, Name: "theirs"},
		&model.Event{ID: myEvent, UserID: testUserID, Name: "mine"},
		&model.Event{ID: theirEvent, UserID: other, Name: "theirs"},
		&model.Workflow{ID: myWorkflow, UserID: testUserID, Name: "mine"},
		&model.Workflow{ID: theirWorkflow, UserID: other, Name: "theirs"},
		&model.EventTrigger{ID: myTrigger, UserID: testUserID, EventID: myEvent, WorkspaceID: myWorkspace, Title: "t"},
		&model.Task{ID: myTask, UserID: testUserID, WorkspaceID: myWorkspace},
		&model.Task{ID: theirTask, UserID: other, WorkspaceID: theirWorkspace},
	} {
		if err := db.Create(row).Error; err != nil {
			t.Fatalf("create %T: %v", row, err)
		}
	}
	return &controller{repository: base.New(&realDB{db: db}), idgen: &seqIDGen{}}
}

// An id in a request that is another account's is answered as one that does
// not exist: not found, naming which of the request's ids it was.
func TestRequestIDs_NotTheCallersAreNotFound(t *testing.T) {
	ctx := context.Background()
	trigger := func(c *controller, event, workspace, emit int64) error {
		_, err := c.CreateEventTrigger(ctx, entity.CreateEventTriggerRequest{UserID: testUserIDStr, EventID: event, WorkspaceID: workspace, EmitEventID: emit, Title: "t"})
		return err
	}
	update := func(c *controller, workspace, emit int64) error {
		_, err := c.UpdateEventTrigger(ctx, entity.UpdateEventTriggerRequest{UserID: testUserIDStr, ID: myTrigger, WorkspaceID: workspace, EmitEventID: emit, Title: "t"})
		return err
	}
	step := func(c *controller, workflow, event, workspace, emit int64) error {
		_, err := c.CreateWorkflowStep(ctx, entity.CreateWorkflowStepRequest{UserID: testUserIDStr, WorkflowID: workflow, EventID: event, WorkspaceID: workspace, EmitEventID: emit, Title: "t"})
		return err
	}
	child := func(c *controller, parent int64) error {
		_, err := c.CreateTask(ctx, entity.CreateTaskRequest{UserID: testUserIDStr, Task: entity.Task{Assignee: "agent", WorkspaceID: myWorkspace, ParentID: parent, Title: "t"}})
		return err
	}
	if err := child(newTwoAccountController(t), myTask); err != nil {
		t.Errorf("under a task of the caller's own: %v", err)
	}
	for _, tc := range []struct {
		name   string
		theirs int64
		call   func(c *controller, id int64) error
		want   string
	}{
		{"trigger's event", theirEvent, func(c *controller, id int64) error { return trigger(c, id, myWorkspace, 0) }, "event not found"},
		{"trigger's workspace", theirWorkspace, func(c *controller, id int64) error { return trigger(c, myEvent, id, 0) }, "workspace not found"},
		{"trigger's emitted event", theirEvent, func(c *controller, id int64) error { return trigger(c, myEvent, myWorkspace, id) }, "emit event not found"},
		{"updated trigger's workspace", theirWorkspace, func(c *controller, id int64) error { return update(c, id, 0) }, "workspace not found"},
		{"updated trigger's emitted event", theirEvent, func(c *controller, id int64) error { return update(c, myWorkspace, id) }, "emit event not found"},
		{"workflow's start event", theirEvent, func(c *controller, id int64) error {
			_, err := c.CreateWorkflow(ctx, entity.CreateWorkflowRequest{UserID: testUserIDStr, Name: "new", StartEventID: id})
			return err
		}, "start event not found"},
		{"updated workflow's start event", theirEvent, func(c *controller, id int64) error {
			_, err := c.UpdateWorkflow(ctx, entity.UpdateWorkflowRequest{UserID: testUserIDStr, ID: myWorkflow, StartEventID: &id})
			return err
		}, "start event not found"},
		{"step's workflow", theirWorkflow, func(c *controller, id int64) error { return step(c, id, myEvent, myWorkspace, 0) }, "workflow not found"},
		{"step's event", theirEvent, func(c *controller, id int64) error { return step(c, myWorkflow, id, myWorkspace, 0) }, "event not found"},
		{"step's workspace", theirWorkspace, func(c *controller, id int64) error { return step(c, myWorkflow, myEvent, id, 0) }, "workspace not found"},
		{"step's emitted event", theirEvent, func(c *controller, id int64) error { return step(c, myWorkflow, myEvent, myWorkspace, id) }, "emit event not found"},
		{"task's workflow", theirWorkflow, func(c *controller, id int64) error {
			_, err := c.CreateTask(ctx, entity.CreateTaskRequest{UserID: testUserIDStr, Task: entity.Task{Assignee: "agent", WorkspaceID: myWorkspace, WorkflowID: id, Title: "t"}})
			return err
		}, "workflow not found"},
		{"task's parent", theirTask, func(c *controller, id int64) error { return child(c, id) }, "parent task not found"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := newTwoAccountController(t)
			for who, id := range map[string]int64{"another account's": tc.theirs, "no such": noSuchID} {
				err := tc.call(c, id)
				if !errors.Is(err, entity.ErrNotFound) || err.Error() != tc.want {
					t.Errorf("%s id: err = %v, want ErrNotFound saying %q", who, err, tc.want)
				}
			}
		})
	}
}

// A read that failed says nothing of whether the thing is there, so it is not
// reported as not found, and its cause, which an agent would be shown, is not in
// the text.
func TestRequestIDs_FailedReadIsNotNotFound(t *testing.T) {
	ctx := context.Background()
	noEvent := func(e *testEnv) {
		e.repo.EXPECT().GetEvent(gomock.Any(), gomock.Any(), testUserID).Return(model.Event{}, errDBDown)
	}
	noWorkflow := func(e *testEnv) {
		e.repo.EXPECT().GetWorkflow(gomock.Any(), gomock.Any(), testUserID).Return(model.Workflow{}, errDBDown)
	}
	for _, tc := range []struct {
		name  string
		what  string
		setup func(e *testEnv)
		call  func(c Controller) error
	}{
		{"trigger", "event", noEvent, func(c Controller) error {
			_, err := c.CreateEventTrigger(ctx, entity.CreateEventTriggerRequest{UserID: testUserIDStr, EventID: 1, WorkspaceID: 1, Title: "t"})
			return err
		}},
		{"workflow", "start event", noEvent, func(c Controller) error {
			_, err := c.CreateWorkflow(ctx, entity.CreateWorkflowRequest{UserID: testUserIDStr, Name: "new", StartEventID: 1})
			return err
		}},
		{"step", "workflow", noWorkflow, func(c Controller) error {
			_, err := c.CreateWorkflowStep(ctx, entity.CreateWorkflowStepRequest{UserID: testUserIDStr, WorkflowID: 1, EventID: 1, WorkspaceID: 1, Title: "t"})
			return err
		}},
		{"task", "workflow", func(e *testEnv) {
			e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(1), testUserID).Return(activeWorkspace(), nil)
			e.idgen.EXPECT().NextID().Return(int64(42))
			noWorkflow(e)
		}, func(c Controller) error {
			_, err := c.CreateTask(ctx, entity.CreateTaskRequest{UserID: testUserIDStr, Task: entity.Task{Assignee: "agent", WorkspaceID: 1, WorkflowID: 1}})
			return err
		}},
		{"task under another", "parent task", func(e *testEnv) {
			e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(1), testUserID).Return(activeWorkspace(), nil)
			e.repo.EXPECT().CheckTaskOwner(gomock.Any(), int64(5), testUserID).Return(errDBDown)
		}, func(c Controller) error {
			_, err := c.CreateTask(ctx, entity.CreateTaskRequest{UserID: testUserIDStr, Task: entity.Task{Assignee: "agent", WorkspaceID: 1, ParentID: 5}})
			return err
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newTestController(t)
			tc.setup(e)
			err := tc.call(e.controller)
			if want := tc.what + " could not be read, try again"; !errors.Is(err, errDBDown) || err.Error() != want {
				t.Errorf("err = %v, want the failure saying %q", err, want)
			}
			if errors.Is(err, entity.ErrNotFound) {
				t.Errorf("err = %v, a failed read reported as not found", err)
			}
		})
	}
}

// Text that is no id names no machine, session or workspace: not found, with
// nothing read.
func TestUnreadableIDs_AreNotFound(t *testing.T) {
	ctx := context.Background()
	c := newTestController(t).controller // no repository calls may happen
	const bad = "0"
	name := "n"
	for what, call := range map[string]func() error{
		"GetMachine": func() error {
			_, err := c.GetMachine(ctx, entity.GetMachineRequest{UserID: testUserIDStr, MachineID: bad})
			return err
		},
		"UpdateMachine": func() error {
			_, err := c.UpdateMachine(ctx, entity.UpdateMachineRequest{UserID: testUserIDStr, MachineID: bad, Name: &name})
			return err
		},
		"DeleteMachine": func() error {
			return c.DeleteMachine(ctx, entity.DeleteMachineRequest{UserID: testUserIDStr, MachineID: bad})
		},
		"ApproveMachineUpdate": func() error {
			_, err := c.ApproveMachineUpdate(ctx, entity.ApproveMachineUpdateRequest{UserID: testUserIDStr, MachineID: bad})
			return err
		},
		"RestartDaemon": func() error {
			_, err := c.RestartDaemon(ctx, entity.RestartDaemonRequest{UserID: testUserIDStr, MachineID: bad})
			return err
		},
		"GetSession": func() error {
			_, err := c.GetSession(ctx, entity.GetSessionRequest{UserID: testUserIDStr, SessionID: bad})
			return err
		},
		"ListSessions": func() error {
			_, err := c.ListSessions(ctx, entity.ListSessionsRequest{UserID: testUserIDStr, MachineID: bad})
			return err
		},
		"ActiveSessionForWorkspace": func() error {
			_, err := c.ActiveSessionForWorkspace(ctx, entity.ActiveSessionRequest{UserID: testUserIDStr, WorkspaceID: bad})
			return err
		},
		"ActiveSessionsForWorkspace": func() error {
			_, err := c.ActiveSessionsForWorkspace(ctx, entity.ActiveSessionRequest{UserID: testUserIDStr, WorkspaceID: bad})
			return err
		},
	} {
		wantErrIs(t, what, call(), entity.ErrNotFound)
	}
}
