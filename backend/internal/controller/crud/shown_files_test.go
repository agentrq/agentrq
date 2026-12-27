// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/golang/mock/gomock"

	"github.com/agentrq/agentrq/backend/internal/data/model"
)

// A doc's text is read once a version, and what is asked is always as the docs
// are now: one changed or commented on is read again, one deleted shows
// nothing, and what a failure left unread is read by the next call, not all of
// it.
func TestTasksShown(t *testing.T) {
	e := newTestController(t)
	c := e.controller.(*controller)
	ctx := context.Background()
	stamp := int64(0)
	docs := func(versions ...model.DocVersion) {
		stamp++
		e.repo.EXPECT().GetPanoDocsStamp(gomock.Any()).Return(model.DocsStamp{Versions: stamp}, nil)
		e.repo.EXPECT().ListPanoDocVersions(gomock.Any()).Return(versions, nil)
	}
	at := func(id, version, comments int64) model.DocVersion {
		return model.DocVersion{ID: id, Version: version, Comments: comments}
	}
	read := func(ids []int64, err error, shown ...model.ShownFile) {
		e.repo.EXPECT().ListFilesShownInDocs(gomock.Any(), ids).Return(shown, err)
	}
	owners := func(err error, ids ...int64) {
		found := map[int64]int64{}
		for _, id := range ids {
			if id < 90 {
				found[id] = testUserID
			}
		}
		e.repo.EXPECT().ListTaskOwners(gomock.Any(), ids).Return(found, err)
	}
	file := func(doc, task int64) model.ShownFile { return model.ShownFile{DocID: doc, TaskID: task, ID: "f"} }
	want := func(when string, ids ...int64) {
		t.Helper()
		if got, err := c.tasksShown(ctx, testUserID); err != nil || !slices.Equal(got, ids) {
			t.Errorf("%s: %v, %v, want %v", when, got, err, ids)
		}
		e.repo.EXPECT().GetPanoDocsStamp(gomock.Any()).Return(model.DocsStamp{Versions: stamp}, nil)
		if got, err := c.tasksShown(ctx, testUserID); err != nil || !slices.Equal(got, ids) {
			t.Errorf("%s, asked again: %v, %v, want %v", when, got, err, ids)
		}
		e.repo.EXPECT().GetPanoDocsStamp(gomock.Any()).Return(model.DocsStamp{}, errDBDown)
		if got, err := c.tasksShown(ctx, testUserID); !errors.Is(err, errDBDown) || got != nil {
			t.Errorf("%s, stamp not read: %v, %v", when, got, err)
		}
		e.repo.EXPECT().GetPanoDocsStamp(gomock.Any()).Return(model.DocsStamp{Versions: stamp + 1}, nil)
		e.repo.EXPECT().ListPanoDocVersions(gomock.Any()).Return(nil, errDBDown)
		if got, err := c.tasksShown(ctx, testUserID); !errors.Is(err, errDBDown) || got != nil {
			t.Errorf("%s, docs not read: %v, %v", when, got, err)
		}
	}

	docs(at(1, 1, 0), at(2, 1, 0))
	read([]int64{1, 2}, nil, file(1, 11), file(2, 11), file(2, 10), file(2, 90))
	owners(nil, 10, 11, 90)
	want("at first", 10, 11)
	docs(at(1, 1, 0), at(2, 1, 0))
	want("changed elsewhere", 10, 11)
	docs(at(1, 1, 0), at(2, 2, 0))
	read([]int64{2}, nil, file(2, 13))
	owners(nil, 11, 13)
	want("one changed", 11, 13)
	docs(at(1, 1, 1), at(2, 2, 0))
	read([]int64{1}, nil, file(1, 11), file(1, 12))
	owners(nil, 11, 12, 13)
	want("one commented on", 11, 12, 13)
	docs(at(2, 2, 0))
	owners(errDBDown, 13)
	if got, err := c.tasksShown(ctx, testUserID); !errors.Is(err, errDBDown) || got != nil {
		t.Errorf("accounts not read: %v, %v", got, err)
	}
	docs(at(2, 2, 0))
	owners(nil, 13)
	want("one deleted", 13)

	many, ids := make([]model.DocVersion, shownDocsBatch+2), make([]int64, shownDocsBatch+2)
	for i := range many {
		ids[i] = int64(i + 1)
		many[i] = at(ids[i], 9, 0)
	}
	docs(many...)
	read(ids[:shownDocsBatch], nil, file(1, 14))
	read(ids[shownDocsBatch:], errDBDown)
	if got, err := c.tasksShown(ctx, testUserID); !errors.Is(err, errDBDown) || got != nil {
		t.Errorf("half of them read: %v, %v", got, err)
	}
	docs(many...)
	read(ids[shownDocsBatch:], nil)
	owners(nil, 14)
	want("the rest", 14)

	c.shown.turn <- struct{}{}
	gone, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := c.tasksShown(gone, testUserID); !errors.Is(err, context.Canceled) {
		t.Errorf("while another reads: %v", err)
	}
}

// A task stays when a doc shows a file of its own, and when it names one of a
// schedule that is gone, which goes with the last run; while the schedule is
// there, its runs go.
func TestShowsFileOf(t *testing.T) {
	e := newTestController(t)
	c := e.controller.(*controller)
	ctx := context.Background()
	version := int64(0)
	shown := func(files ...model.ShownFile) {
		version++
		e.repo.EXPECT().GetPanoDocsStamp(gomock.Any()).Return(model.DocsStamp{Versions: version}, nil)
		e.repo.EXPECT().ListPanoDocVersions(gomock.Any()).Return([]model.DocVersion{{ID: 1, Version: version}}, nil)
		e.repo.EXPECT().ListFilesShownInDocs(gomock.Any(), []int64{1}).Return(files, nil)
		var ids []int64
		for _, f := range files {
			ids = append(ids, f.TaskID)
		}
		e.repo.EXPECT().ListTaskOwners(gomock.Any(), ids).Return(map[int64]int64{}, nil)
	}
	names := func(err error, ids ...string) {
		files := make([]model.TaskAttachment, len(ids))
		for i, id := range ids {
			files[i] = model.TaskAttachment{TaskID: 10, ParentID: 7, ID: id}
		}
		e.repo.EXPECT().ListTaskFiles(gomock.Any(), testUserID, []int64{10}).Return(files, err)
	}
	there := func(err error, ids ...int64) {
		found := map[int64]int64{}
		for _, id := range ids {
			found[id] = testUserID
		}
		e.repo.EXPECT().ListTaskOwners(gomock.Any(), []int64{7}).Return(found, err)
	}
	want := func(when string, stays bool, fails error) {
		t.Helper()
		if got, err := c.showsFileOf(ctx, testUserID, 10); got != stays || !errors.Is(err, fails) || (err == nil) != (fails == nil) {
			t.Errorf("%s: %v, %v", when, got, err)
		}
	}
	schedules := model.ShownFile{DocID: 1, TaskID: 7, ID: "f"}

	shown()
	want("no file is shown", false, nil)
	shown(schedules, model.ShownFile{DocID: 1, TaskID: 10, ID: "own"})
	want("its own is", true, nil)
	shown(schedules)
	names(nil, "x", "f", "f")
	there(nil, 7)
	want("one of a schedule still there", false, nil)
	shown(schedules)
	names(nil, "f")
	there(nil)
	want("one of a schedule that is gone", true, nil)
	shown(schedules)
	names(nil, "x")
	want("another file of the schedule", false, nil)
	shown(schedules)
	names(errDBDown)
	want("its files not read", false, errDBDown)
	shown(schedules)
	names(nil, "f")
	there(errDBDown)
	want("the schedule not read", false, errDBDown)
	e.repo.EXPECT().GetPanoDocsStamp(gomock.Any()).Return(model.DocsStamp{}, errDBDown)
	want("the docs not read", false, errDBDown)
}
