// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"context"
	"errors"
	"testing"

	"github.com/golang/mock/gomock"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/agentrq/agentrq/backend/internal/service/pubsub"
)

// A message a Stop left undelivered is sent by the person: its task is
// reopened as by a reply, and a second press sends nothing.
func TestSendHeldMessage(t *testing.T) {
	task := model.Task{ID: 10, WorkspaceID: 1, Status: "completed", Assignee: "agent"}
	reopened := model.Task{ID: 10, WorkspaceID: 1, Status: "ongoing", Assignee: "agent", StatusChanged: true}
	send := func(t *testing.T, expect func(e *testEnv)) (*entity.SendHeldMessageResponse, []entity.CRUDEvent, error) {
		e := newTestController(t)
		published := &taskUpdates{}
		var all []entity.CRUDEvent
		e.controller.(*controller).pubsub = &allEvents{taskUpdates: published, events: &all}
		expect(e)
		rs, err := e.controller.SendHeldMessage(context.Background(), entity.SendHeldMessageRequest{
			WorkspaceID: 1, TaskID: 10, MessageID: 100, UserID: testUserIDStr,
		})
		return rs, all, err
	}
	read := func(e *testEnv) {
		e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(1), testUserID).Return(activeWorkspace(), nil)
		e.repo.EXPECT().GetTaskRow(gomock.Any(), int64(1), int64(10), testUserID).Return(task, nil)
	}

	t.Run("a person's task keeps the mark", func(t *testing.T) {
		theirs := task
		theirs.Assignee = "human"
		_, events, err := send(t, func(e *testEnv) {
			e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(1), testUserID).Return(activeWorkspace(), nil)
			e.repo.EXPECT().GetTaskRow(gomock.Any(), int64(1), int64(10), testUserID).Return(theirs, nil)
		})
		if !errors.Is(err, entity.ErrTaskWithPerson) || len(events) != 0 {
			t.Fatalf("got %v, %+v", err, events)
		}
	})

	t.Run("changed while being sent", func(t *testing.T) {
		_, events, err := send(t, func(e *testEnv) {
			read(e)
			e.repo.EXPECT().SendHeldMessage(gomock.Any(), gomock.Any(), task, int64(100), true, "Status").
				Return(model.Task{}, model.Message{}, base.ErrVersionConflict)
		})
		if !errors.Is(err, entity.ErrTaskChanged) || len(events) != 0 {
			t.Fatalf("got %v, %+v", err, events)
		}
	})

	t.Run("sent, and the task reopened", func(t *testing.T) {
		rs, events, err := send(t, func(e *testEnv) {
			read(e)
			e.repo.EXPECT().SendHeldMessage(gomock.Any(), gomock.Any(), task, int64(100), true, "Status").
				Return(reopened, model.Message{ID: 100, TaskID: 10, Text: "do this"}, nil)
			e.repo.EXPECT().GetTask(gomock.Any(), int64(1), int64(10), testUserID).Return(reopened, nil)
		})
		if err != nil || rs.Message == nil || rs.Message.Text != "do this" || !rs.Reopened || rs.Task.Status != "ongoing" {
			t.Fatalf("got %+v, %v", rs, err)
		}
		if len(events) != 2 || events[0].Action != entity.ActionTaskUpdate || !events[0].StatusChanged ||
			events[1].Action != entity.ActionMessageSendHeld || events[1].StatusChanged {
			t.Fatalf("published %+v", events)
		}
	})

	t.Run("sent already", func(t *testing.T) {
		rs, events, err := send(t, func(e *testEnv) {
			read(e)
			e.repo.EXPECT().SendHeldMessage(gomock.Any(), gomock.Any(), task, int64(100), true, "Status").
				Return(model.Task{}, model.Message{}, base.ErrNotFound)
			e.repo.EXPECT().GetTask(gomock.Any(), int64(1), int64(10), testUserID).Return(task, nil)
		})
		if err != nil || rs.Message != nil || rs.Reopened || rs.Task.Status != "completed" || len(events) != 0 {
			t.Fatalf("got %+v, %v, %+v", rs, err, events)
		}
	})

	for name, expect := range map[string]func(e *testEnv){
		"no workspace": func(e *testEnv) {
			e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(1), testUserID).Return(model.Workspace{}, errDBDown)
		},
		"no task": func(e *testEnv) {
			e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(1), testUserID).Return(activeWorkspace(), nil)
			e.repo.EXPECT().GetTaskRow(gomock.Any(), int64(1), int64(10), testUserID).Return(model.Task{}, errDBDown)
		},
		"a write that fails": func(e *testEnv) {
			read(e)
			e.repo.EXPECT().SendHeldMessage(gomock.Any(), gomock.Any(), task, int64(100), true, "Status").
				Return(model.Task{}, model.Message{}, errDBDown)
		},
		"a task that cannot be read back": func(e *testEnv) {
			read(e)
			e.repo.EXPECT().SendHeldMessage(gomock.Any(), gomock.Any(), task, int64(100), true, "Status").
				Return(reopened, model.Message{ID: 100}, nil)
			e.repo.EXPECT().GetTask(gomock.Any(), int64(1), int64(10), testUserID).Return(model.Task{}, errDBDown)
		},
	} {
		t.Run(name, func(t *testing.T) {
			if _, _, err := send(t, expect); !errors.Is(err, errDBDown) {
				t.Fatalf("got %v", err)
			}
		})
	}
}

// allEvents keeps every CRUD event published.
type allEvents struct {
	*taskUpdates
	events *[]entity.CRUDEvent
}

func (a *allEvents) Publish(ctx context.Context, req pubsub.PublishRequest) (*pubsub.PublishResponse, error) {
	if e, ok := req.Event.(entity.CRUDEvent); ok {
		*a.events = append(*a.events, e)
	}
	return a.taskUpdates.Publish(ctx, req)
}
