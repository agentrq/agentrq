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
)

// A task created with a store is saved by it, in place of the plain
// insert, and answered as it saved it; its refusal is the creation's.
func TestCreateTaskStoring_SavesThroughTheStore(t *testing.T) {
	e := newResetEnv(t)
	e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(1), testUserID).Return(activeWorkspace(), nil).AnyTimes()
	var stored model.Task
	store := func(_ context.Context, m model.Task) (model.Task, error) {
		stored = m
		m.Title = "stored: " + m.Title
		return m, nil
	}
	rs, err := e.controller.CreateTaskStoring(context.Background(), entity.CreateTaskRequest{UserID: testUserIDStr,
		Task: entity.Task{Assignee: "agent", WorkspaceID: 1, Title: "ENG-4"}}, store)
	if err != nil {
		t.Fatal(err)
	}
	if stored.ID != resetNewID || stored.Status != "notstarted" || rs.Task.Title != "stored: ENG-4" {
		t.Errorf("stored %+v, answered %+v", stored, rs.Task)
	}

	refused := errors.New("refused")
	_, err = e.controller.CreateTaskStoring(context.Background(), entity.CreateTaskRequest{UserID: testUserIDStr,
		Task: entity.Task{Assignee: "agent", WorkspaceID: 1, Title: "x"}}, func(context.Context, model.Task) (model.Task, error) { return model.Task{}, refused })
	if !errors.Is(err, refused) {
		t.Errorf("a refused store answered %v", err)
	}
}

// following records what the follower was asked to follow and tell.
type following struct {
	ctxs  []context.Context
	tells [][2]int64
}

type followKey struct{}

func (f *following) Follow(ctx context.Context) (context.Context, func(ctx context.Context, userID, teamID int64)) {
	ctx = context.WithValue(ctx, followKey{}, len(f.ctxs))
	f.ctxs = append(f.ctxs, ctx)
	return ctx, func(_ context.Context, userID, teamID int64) { f.tells = append(f.tells, [2]int64{userID, teamID}) }
}

func (f *following) TeamPartsDropped(context.Context, int64, int64) {}

// A task's deletion runs in the follower's collecting context, and once it
// is done the follower tells the caller's pages of it.
func TestDeleteTask_TellsTheFollower(t *testing.T) {
	e := newResetEnv(t)
	f := &following{}
	e.controller.(*controller).follower = f
	e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(1), testUserID).Return(activeWorkspace(), nil)
	e.repo.EXPECT().GetTask(gomock.Any(), int64(1), int64(10), testUserID).Return(model.Task{ID: 10, WorkspaceID: 1}, nil)
	e.repo.EXPECT().ListPanoDocIDsOfTask(gomock.Any(), testUserID, int64(10)).Return(nil, nil)
	e.repo.EXPECT().DeleteTask(gomock.Any(), int64(1), int64(10), testUserID).DoAndReturn(func(ctx context.Context, _, _, _ int64) error {
		if ctx.Value(followKey{}) == nil {
			t.Error("the deletion ran outside the follower's context")
		}
		return nil
	})
	if _, err := e.controller.DeleteTask(context.Background(), entity.DeleteTaskRequest{WorkspaceID: 1, TaskID: 10, UserID: testUserIDStr}); err != nil {
		t.Fatal(err)
	}
	if len(f.tells) != 1 || f.tells[0] != [2]int64{testUserID, 0} {
		t.Errorf("told %v, want the caller's pages once", f.tells)
	}
}

// heard records the messages an edition hears.
type heard struct{ messages []model.Message }

func (h *heard) FromMessage(_ context.Context, _ model.Task, m model.Message) {
	h.messages = append(h.messages, m)
}

// A saved message is handed to the edition's observer, and to nothing
// without one.
func TestHeardMessage(t *testing.T) {
	h := &heard{}
	(&controller{messages: h}).heardMessage(context.Background(), model.Task{ID: 1}, model.Message{ID: 2})
	(&controller{}).heardMessage(context.Background(), model.Task{ID: 1}, model.Message{ID: 3})
	if len(h.messages) != 1 || h.messages[0].ID != 2 {
		t.Errorf("heard %+v", h.messages)
	}
}
