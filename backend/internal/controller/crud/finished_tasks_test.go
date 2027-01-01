// Copyright 2027 Contextual, Inc. https://agentrq.com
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
		if n, err := e.controller.DeleteFinishedTasks(context.Background(), req); err == nil || n.Deleted != 0 {
			t.Errorf("%s: deleted %+v, %v", name, n, err)
		}
	}
}

// It tries as many as asked, from where the last call ended, and passes over a
// task touched since and those it cannot delete, naming them. A call to the end
// so reaches every task, whatever fails before it.
func TestDeleteFinishedTasks(t *testing.T) {
	e := newTestController(t)
	before := time.Now().Add(-48 * time.Hour)
	list := func(after int64, limit int, ids ...int64) {
		tasks := make([]model.Task, len(ids))
		for i, id := range ids {
			tasks[i] = model.Task{ID: id, WorkspaceID: 1}
		}
		e.repo.EXPECT().ListFinishedTasks(gomock.Any(), testUserID, before, after, limit).Return(tasks, nil)
	}
	looked := func() {
		e.repo.EXPECT().GetPanoDocsStamp(gomock.Any()).Return(model.DocsStamp{Docs: 1}, nil)
	}
	// One that no doc shows a file of.
	free := func(id int64) {
		looked()
		e.repo.EXPECT().ListTaskFiles(gomock.Any(), testUserID, []int64{id}).Return([]model.TaskAttachment{{TaskID: id, ID: "other"}}, nil)
	}
	remove := func(id int64, err error) {
		free(id)
		e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(1), testUserID).Return(activeWorkspace(), nil)
		e.repo.EXPECT().ListPanoDocIDsOfTask(gomock.Any(), testUserID, id).Return(nil, nil)
		e.repo.EXPECT().DeleteFinishedTask(gomock.Any(), int64(1), id, testUserID, before, model.DocsStamp{Docs: 1}).Return(nil, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	call := func(when string, after int64, most, deleted int, last int64, fails error) {
		t.Helper()
		rs, err := e.controller.DeleteFinishedTasks(ctx, entity.FinishedTasksRequest{UserID: testUserID, Before: before, After: after, Most: most})
		if rs != (entity.FinishedTasksResponse{Deleted: deleted, Last: last}) || !errors.Is(err, fails) || (err == nil) != (fails == nil) {
			t.Errorf("%s: %+v, %v, want %d up to %d, %v", when, rs, err, deleted, last, fails)
		}
	}

	// Read once, as the doc does not change.
	e.repo.EXPECT().ListPanoDocVersions(gomock.Any()).Return([]model.DocVersion{{ID: 5, Version: 1}}, nil)
	e.repo.EXPECT().ListFilesShownInDocs(gomock.Any(), []int64{5}).Return([]model.ShownFile{{DocID: 5, TaskID: 20, ID: "a"}, {DocID: 5, TaskID: 30, ID: "b"}}, nil)
	list(0, 3, 10, 11, 12)
	remove(10, nil)
	remove(11, base.ErrNotFound)
	remove(12, errDBDown)
	call("the first three", 0, 3, 1, 12, errDBDown)
	list(12, 3, 13)
	remove(13, nil)
	list(13, 2, 14)
	free(14)
	e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(1), testUserID).Return(model.Workspace{}, errDBDown)
	list(14, 1)
	call("to the end", 12, 3, 1, 0, errDBDown)

	e.repo.EXPECT().ListFinishedTasks(gomock.Any(), testUserID, before, int64(14), 3).Return(nil, errDBDown)
	call("not listed", 14, 3, 0, 14, errDBDown)
	list(0, finishedTasksBatch)
	call("a page is never longer than a batch", 0, 5000, 0, 0, nil)

	list(15, 3, 20, 21, 22)
	looked()
	remove(21, nil)
	remove(22, nil)
	call("one whose file a doc shows stays", 15, 3, 2, 22, nil)
	list(15, 2, 21, 22)
	remove(21, base.ErrDocsChanged)
	remove(21, nil)
	for range docsLooks {
		remove(22, base.ErrDocsChanged)
	}
	call("a doc saved meanwhile is looked at again, but not for ever", 15, 2, 1, 22, nil)
	e.repo.EXPECT().ListFinishedTasks(gomock.Any(), testUserID, before, int64(15), 3).Return([]model.Task{{ID: 20, WorkspaceID: 1}}, nil)
	e.repo.EXPECT().GetPanoDocsStamp(gomock.Any()).Return(model.DocsStamp{}, errDBDown)
	call("none goes while the docs cannot be read", 15, 3, 0, 15, errDBDown)
	cancel()
	list(9, 3, 10)
	call("a server that stops deletes no more", 9, 3, 0, 9, context.Canceled)

	// None tried must not read as none left, which a Last of 0 says.
	for _, most := range []int{0, -1} {
		if rs, err := e.controller.DeleteFinishedTasks(context.Background(), entity.FinishedTasksRequest{UserID: testUserID, Before: before, Most: most}); err == nil || rs.Deleted != 0 {
			t.Errorf("at most %d: %+v, %v", most, rs, err)
		}
	}

	looked()
	e.repo.EXPECT().ListTaskOwners(gomock.Any(), []int64{20, 30}).Return(map[int64]int64{20: testUserID, 30: testUserID + 1}, nil)
	e.repo.EXPECT().CountFinishedTasks(gomock.Any(), testUserID, before, []int64{20}).Return(int64(7), nil)
	if n, err := e.controller.CountFinishedTasks(context.Background(), entity.FinishedTasksRequest{UserID: testUserID, Before: before}); n != 7 || err != nil {
		t.Errorf("counted %d, %v", n, err)
	}
	e.repo.EXPECT().GetPanoDocsStamp(gomock.Any()).Return(model.DocsStamp{}, errDBDown)
	if n, err := e.controller.CountFinishedTasks(context.Background(), entity.FinishedTasksRequest{UserID: testUserID, Before: before}); n != 0 || !errors.Is(err, errDBDown) {
		t.Errorf("counted %d, %v while the docs cannot be read", n, err)
	}
}
