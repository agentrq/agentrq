// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"

	"github.com/mustafaturan/monoflake"
	"gorm.io/gorm"

	"github.com/agentrq/agentrq/backend/internal/data/model"
)

// A doc shows a task's file in every form its address has, and a task that is
// gone, a link to the task itself or another kind of file is none.
func TestListTasksShownInDocs(t *testing.T) {
	forEachKept(t, func(t *testing.T, db *gorm.DB, r Repository) {
		ctx := context.Background()
		migrateAll(t, db)
		seedFinished(t, db)
		id := func(n int64) string { return monoflake.ID(n).String() }
		key := func(task int64) string { return "artifacts/w-" + id(1) + "/" + id(task) + "/" + id(900) }
		for _, d := range []model.PanoDoc{
			{ID: 1, UserID: delUser, Version: 3, Markdown: fmt.Sprintf("![](/storage/%s) ![](https://files.example/%s)\n[b](/api/v1/workspaces/%s/tasks/%s/attachments/%s)\n[again](/storage/%s)\n[task](/workspaces/%s/tasks/%s)", key(1), key(2), id(1), id(3), id(900), key(1), id(1), id(4))},
			{ID: 2, UserID: delOther, Version: 1, Markdown: "/storage/" + key(1) + " /storage/" + key(10) + " /storage/" + key(777)},
			{ID: 3, UserID: delUser, Version: 1, Markdown: "/storage/skills/u-" + id(1) + "/skill-" + id(5) + "/" + id(900) + " a/w-1/attachments/"},
			{ID: 4, UserID: delUser, Version: 1, Markdown: "/storage/" + key(5)},
		} {
			mustCreate(t, db, &d)
		}

		docs, err := r.ListPanoDocVersions(ctx)
		slices.SortFunc(docs, func(a, b model.PanoDoc) int { return int(a.ID - b.ID) })
		if err != nil || !slices.Equal(docs, []model.PanoDoc{{ID: 1, Version: 3}, {ID: 2, Version: 1}, {ID: 3, Version: 1}, {ID: 4, Version: 1}}) {
			t.Errorf("docs %+v, %v", docs, err)
		}
		got, err := r.ListTasksShownInDocs(ctx, []int64{1, 2, 3})
		slices.SortFunc(got, func(a, b model.ShownTask) int { return int(100*(a.DocID-b.DocID) + a.TaskID - b.TaskID) })
		if want := []model.ShownTask{{DocID: 1, TaskID: 1, UserID: delUser}, {DocID: 1, TaskID: 2, UserID: delUser}, {DocID: 1, TaskID: 3, UserID: delUser}, {DocID: 2, TaskID: 1, UserID: delUser}, {DocID: 2, TaskID: 10, UserID: delOther}}; err != nil || !slices.Equal(got, want) {
			t.Errorf("shown %+v, %v, want %+v", got, err, want)
		}

		many := []int64{12}
		for n := int64(1000); len(many) < fileNamerBatch+2; n++ {
			many = append(many, n)
		}
		if n, err := r.CountFinishedTasks(ctx, delUser, ftBefore, append(many, 1, 2)); err != nil || n != 0 {
			t.Errorf("counted %d, %v but for 1, 2 and others", n, err)
		}
		if n, err := r.CountFinishedTasks(ctx, delUser, ftBefore, []int64{2}); err != nil || n != 1 {
			t.Errorf("counted %d, %v but for 2", n, err)
		}

		for nth, ask := range map[int]func() error{
			1: func() error { _, err := r.ListTasksShownInDocs(ctx, []int64{1}); return err },
			2: func() error { _, err := r.ListTasksShownInDocs(ctx, []int64{1}); return err },
			3: func() error { _, err := r.CountFinishedTasks(ctx, delUser, ftBefore, nil); return err },
			4: func() error { _, err := r.CountFinishedTasks(ctx, delUser, ftBefore, []int64{2}); return err },
		} {
			reads := 0
			if err := db.Callback().Query().Before("gorm:query").Register("fail_nth", func(tx *gorm.DB) {
				if reads++; reads == (nth+1)%2+1 {
					_ = tx.AddError(errHook)
				}
			}); err != nil {
				t.Fatal(err)
			}
			if err := ask(); !errors.Is(err, errHook) {
				t.Errorf("%d: %v", nth, err)
			}
			if err := db.Callback().Query().Remove("fail_nth"); err != nil {
				t.Fatal(err)
			}
		}
	})
}
