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
// are now: one changed is read again, one deleted shows nothing, and what a
// failure left unread is read by the next call, not all of it.
func TestShownTasks(t *testing.T) {
	e := newTestController(t)
	c := e.controller.(*controller)
	docs := func(versions ...int64) {
		var out []model.PanoDoc
		for i, v := range versions {
			if v > 0 {
				out = append(out, model.PanoDoc{ID: int64(i + 1), Version: v})
			}
		}
		e.repo.EXPECT().ListPanoDocVersions(gomock.Any()).Return(out, nil)
	}
	read := func(ids []int64, err error, shown ...model.ShownTask) {
		e.repo.EXPECT().ListTasksShownInDocs(gomock.Any(), ids).Return(shown, err)
	}
	mine := func(doc, task int64) model.ShownTask {
		return model.ShownTask{DocID: doc, TaskID: task, UserID: testUserID}
	}
	want := func(when string, ids ...int64) {
		t.Helper()
		if got, err := c.shownTasks(context.Background(), testUserID); err != nil || !slices.Equal(got, ids) {
			t.Errorf("%s: %v, %v, want %v", when, got, err, ids)
		}
	}

	docs(1, 1)
	read([]int64{1, 2}, nil, mine(1, 11), mine(2, 11), mine(2, 10), model.ShownTask{DocID: 2, TaskID: 12, UserID: testUserID + 1})
	want("at first", 10, 11)
	docs(1, 1)
	want("unchanged", 10, 11)
	docs(1, 2)
	read([]int64{2}, nil, mine(2, 13))
	want("one changed", 11, 13)
	docs(0, 2)
	want("one deleted", 13)

	many := make([]int64, shownDocsBatch+2)
	for i := range many {
		many[i] = 9
	}
	docs(many...)
	ids := make([]int64, len(many))
	for i := range ids {
		ids[i] = int64(i + 1)
	}
	read(ids[:shownDocsBatch], nil, mine(1, 14))
	read(ids[shownDocsBatch:], errDBDown)
	if got, err := c.shownTasks(context.Background(), testUserID); !errors.Is(err, errDBDown) || got != nil {
		t.Errorf("half of them read: %v, %v", got, err)
	}
	docs(many...)
	read(ids[shownDocsBatch:], nil)
	want("the rest", 14)

	c.shown.turn <- struct{}{}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := c.shownTasks(ctx, testUserID); !errors.Is(err, context.Canceled) {
		t.Errorf("while another reads: %v", err)
	}
}
