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

// Every place that shows a file by its address keeps the file's task, in every
// form an address has; what is finished, another account's, or no file's
// address keeps none. The count leaves the same ones out.
func TestListTasksOfLinkedFiles(t *testing.T) {
	forEachKept(t, func(t *testing.T, db *gorm.DB, r Repository) {
		ctx := context.Background()
		migrateAll(t, db)
		id := func(n int64) string { return monoflake.ID(n).String() }
		public := func(task int64) string { return "/storage/artifacts/w-" + id(1) + "/" + id(task) + "/" + id(900) }
		for n, status := range map[int64]string{50: "ongoing", 51: "cron", 52: "completed", 53: "notstarted"} {
			user, body := int64(delUser), "see ![](https://files.example/artifacts/w-"+id(1)+"/"+id(100+n)+"/"+id(900)+")"
			if n == 53 {
				user = delOther
			}
			mustCreate(t, db, &model.Task{ID: n, UserID: user, WorkspaceID: user, Title: "t", Body: body, Status: status, CreatedAt: ftOld.Local(), UpdatedAt: ftBefore.Local()})
			mustCreate(t, db, &model.Message{ID: 5000 + n, TaskID: n, UserID: user, Sender: "agent", Text: "[a](" + public(200+n) + ") and [again](" + public(200+n) + ")", CreatedAt: ftOld.Local()})
		}
		mustCreate(t, db, &model.PanoDoc{ID: 1, UserID: delUser, Markdown: fmt.Sprintf("![](%s)\n[b](/api/v1/workspaces/%s/tasks/%s/attachments/%s)\n[task](/workspaces/%s/tasks/%s)", public(1), id(1), id(2), id(900), id(1), id(3))})
		mustCreate(t, db, &model.PanoDoc{ID: 2, UserID: delOther, Markdown: public(4)})
		mustCreate(t, db, &model.PanoDoc{ID: 3, UserID: delUser, Markdown: "/storage/skills/u-" + id(1) + "/skill-" + id(5) + "/" + id(900) + " a/w-1/attachments/"})
		mustCreate(t, db, &model.PanoComment{ID: 1, DocID: 1, Body: public(6)})
		mustCreate(t, db, &model.PanoComment{ID: 2, DocID: 2, Body: public(7)})

		got, err := r.ListTasksOfLinkedFiles(ctx, delUser)
		slices.Sort(got)
		if want := []int64{1, 2, 6, 150, 151, 250, 251}; err != nil || !slices.Equal(got, want) {
			t.Errorf("linked %v, %v, want %v", got, err, want)
		}

		seedFinished(t, db)
		many := append(make([]int64, 0, exceptBatch+3), got...)
		for n := int64(1000); len(many) < exceptBatch+2; n++ {
			many = append(many, n)
		}
		if n, err := r.CountFinishedTasks(ctx, delUser, ftBefore, append(many, 12)); err != nil || n != 0 {
			t.Errorf("counted %d, %v but for 1, 2 and others", n, err)
		}
		if n, err := r.CountFinishedTasks(ctx, delUser, ftBefore, []int64{2}); err != nil || n != 1 {
			t.Errorf("counted %d, %v but for 2", n, err)
		}

		gone, cancel := context.WithCancel(ctx)
		cancel()
		if _, err := r.ListTasksOfLinkedFiles(gone, delUser); err == nil {
			t.Error("links not read are no links")
		}
		if n, err := r.CountFinishedTasks(gone, delUser, ftBefore, nil); err == nil || n != 0 {
			t.Errorf("counted %d, %v", n, err)
		}
		reads := 0
		if err := db.Callback().Query().Before("gorm:query").Register("fail_second", func(tx *gorm.DB) {
			if reads++; reads == 2 {
				_ = tx.AddError(errHook)
			}
		}); err != nil {
			t.Fatal(err)
		}
		if n, err := r.CountFinishedTasks(ctx, delUser, ftBefore, []int64{2}); !errors.Is(err, errHook) || n != 0 {
			t.Errorf("counted %d, %v without the exceptions", n, err)
		}
	})
}
