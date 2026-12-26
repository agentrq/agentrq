// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/golang/mock/gomock"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
)

// A time given wrong never reaches the tasks: none, one to come, or today's.
func TestFinishedTasks_RefusesATimeTooNew(t *testing.T) {
	e := newTestController(t)
	for name, before := range map[string]time.Time{
		"none": {}, "to come": time.Now().Add(time.Hour), "now": time.Now(), "today": time.Now().Add(-23 * time.Hour),
	} {
		req := entity.FinishedTasksRequest{UserID: testUserID, Before: before, Most: 10}
		if n, err := e.controller.CountFinishedTasks(context.Background(), req); err == nil || n != 0 {
			t.Errorf("%s: counted %d, %v", name, n, err)
		}
		if n, err := e.controller.DeleteFinishedTasks(context.Background(), req); err == nil || n != 0 {
			t.Errorf("%s: deleted %d, %v", name, n, err)
		}
	}
}

// It passes over a task touched since and one it cannot delete, says which,
// and stops at most: the tasks it was not asked for are not even read.
func TestDeleteFinishedTasks(t *testing.T) {
	e := newTestController(t)
	before := time.Now().Add(-48 * time.Hour)
	row := func(id int64) model.Task { return model.Task{ID: id, WorkspaceID: 1} }
	list := func(after int64, limit int, tasks ...model.Task) {
		e.repo.EXPECT().ListFinishedTasks(gomock.Any(), testUserID, before, after, limit).Return(tasks, nil)
	}
	remove := func(id int64, err error) {
		e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(1), testUserID).Return(activeWorkspace(), nil)
		e.repo.EXPECT().GetTask(gomock.Any(), int64(1), id, testUserID).Return(row(id), nil)
		e.repo.EXPECT().ListPanoDocIDsOfTask(gomock.Any(), testUserID, id).Return(nil, nil)
		e.repo.EXPECT().DeleteFinishedTask(gomock.Any(), int64(1), id, testUserID, before).Return(err)
	}
	list(0, 3, row(10), row(11), row(12))
	remove(10, nil)
	remove(11, base.ErrNotFound)
	remove(12, errDBDown)
	list(12, 2, row(13), row(14))
	remove(13, nil)
	e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(1), testUserID).Return(model.Workspace{}, errDBDown)
	list(14, 1, row(15))
	remove(15, nil)
	req := entity.FinishedTasksRequest{UserID: testUserID, Before: before, Most: 3}
	n, err := e.controller.DeleteFinishedTasks(context.Background(), req)
	if n != 3 || !errors.Is(err, errDBDown) {
		t.Errorf("deleted %d, %v, want 3 and what failed", n, err)
	}

	list(0, 3)
	if n, err := e.controller.DeleteFinishedTasks(context.Background(), req); n != 0 || err != nil {
		t.Errorf("with none left: %d, %v", n, err)
	}
	e.repo.EXPECT().ListFinishedTasks(gomock.Any(), testUserID, before, int64(0), 3).Return(nil, errDBDown)
	if n, err := e.controller.DeleteFinishedTasks(context.Background(), req); n != 0 || !errors.Is(err, errDBDown) {
		t.Errorf("not listed: %d, %v", n, err)
	}
	// A server that stops deletes no more.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	list(0, 3, row(10))
	if n, err := e.controller.DeleteFinishedTasks(ctx, req); n != 0 || !errors.Is(err, context.Canceled) {
		t.Errorf("stopped: %d, %v", n, err)
	}
	// A page is never longer than a batch.
	list(0, finishedTasksBatch)
	req.Most = 5000
	if n, err := e.controller.DeleteFinishedTasks(context.Background(), req); n != 0 || err != nil {
		t.Errorf("many asked for: %d, %v", n, err)
	}
	e.repo.EXPECT().CountFinishedTasks(gomock.Any(), testUserID, before).Return(int64(7), nil)
	if n, err := e.controller.CountFinishedTasks(context.Background(), req); n != 7 || err != nil {
		t.Errorf("counted %d, %v", n, err)
	}
}

// Where nothing can be deleted, one call does not try every task there is.
func TestDeleteFinishedTasks_GivesUp(t *testing.T) {
	e := newTestController(t)
	before := time.Now().Add(-48 * time.Hour)
	next := int64(0)
	e.repo.EXPECT().ListFinishedTasks(gomock.Any(), testUserID, before, gomock.Any(), 10).DoAndReturn(
		func(_ context.Context, _ int64, _ time.Time, _ int64, limit int) ([]model.Task, error) {
			tasks := make([]model.Task, limit)
			for i := range tasks {
				next++
				tasks[i] = model.Task{ID: next, WorkspaceID: 1}
			}
			return tasks, nil
		}).AnyTimes()
	e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(1), testUserID).Return(model.Workspace{}, errDBDown).Times(maxFinishedFailures)
	n, err := e.controller.DeleteFinishedTasks(context.Background(), entity.FinishedTasksRequest{UserID: testUserID, Before: before, Most: 10})
	if n != 0 || !errors.Is(err, errDBDown) {
		t.Errorf("deleted %d, %v", n, err)
	}
}
