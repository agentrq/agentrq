// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"testing"

	"github.com/mustafaturan/monoflake"
	"gorm.io/gorm"

	"github.com/agentrq/agentrq/backend/internal/data/model"
)

// A doc shows a task's file in every form its address has, itself or in a
// comment, once for each doc. A link to the task itself or another kind of file
// is none.
func TestListFilesShownInDocs(t *testing.T) {
	forEachKept(t, func(t *testing.T, db *gorm.DB, r Repository) {
		ctx := context.Background()
		migrateAll(t, db)
		seedFinished(t, db)
		stamp := func(want model.DocsStamp) {
			t.Helper()
			if got, err := r.GetPanoDocsStamp(ctx); err != nil || got != want {
				t.Errorf("stamp %+v, %v, want %+v", got, err, want)
			}
		}
		stamp(model.DocsStamp{})
		id := func(n int64) string { return monoflake.ID(n).String() }
		key := func(task int64) string { return "artifacts/w-" + id(1) + "/" + id(task) + "/" + id(900) }
		for _, d := range []model.PanoDoc{
			{ID: 1, UserID: delUser, Version: 3, Markdown: fmt.Sprintf("![](/storage/%s) ![](https://files.example/%s)\n[b](/api/v1/workspaces/%s/tasks/%s/attachments/old-1_a)\n[again](/storage/%s)\n[task](/workspaces/%s/tasks/%s)", key(1), key(2), id(1), id(3), key(1), id(1), id(4))},
			{ID: 2, UserID: delOther, Version: 1, Markdown: "/storage/" + key(1)},
			{ID: 3, UserID: delUser, Version: 1, Markdown: "/storage/skills/u-" + id(1) + "/skill-" + id(5) + "/" + id(900) + " a/w-1/attachments/"},
			{ID: 4, UserID: delUser, Version: 1, Markdown: "/storage/" + key(5)},
		} {
			mustCreate(t, db, &d)
		}
		for n, c := range []model.PanoComment{{DocID: 2, Body: "/storage/" + key(1) + " /storage/" + key(6)}, {DocID: 2, Body: "ok"}, {DocID: 4, Body: "/storage/" + key(7)}} {
			c.ID = int64(n + 1)
			mustCreate(t, db, &c)
		}

		stamp(model.DocsStamp{Docs: 4, Versions: 6, LastDoc: 4, Comments: 3, LastComment: 3})
		docs, err := r.ListPanoDocVersions(ctx)
		slices.SortFunc(docs, func(a, b model.DocVersion) int { return int(a.ID - b.ID) })
		if err != nil || !slices.Equal(docs, []model.DocVersion{{ID: 1, Version: 3}, {ID: 2, Version: 1, Comments: 2}, {ID: 3, Version: 1}, {ID: 4, Version: 1, Comments: 1}}) {
			t.Errorf("docs %+v, %v", docs, err)
		}
		got, err := r.ListFilesShownInDocs(ctx, []int64{1, 2, 3})
		slices.SortFunc(got, func(a, b model.ShownFile) int { return int(100*(a.DocID-b.DocID) + a.TaskID - b.TaskID) })
		if want := []model.ShownFile{{DocID: 1, TaskID: 1, ID: id(900)}, {DocID: 1, TaskID: 2, ID: id(900)}, {DocID: 1, TaskID: 3, ID: "old-1_a"}, {DocID: 2, TaskID: 1, ID: id(900)}, {DocID: 2, TaskID: 6, ID: id(900)}}; err != nil || !slices.Equal(got, want) {
			t.Errorf("shown %+v, %v, want %+v", got, err, want)
		}

		many := []int64{12}
		for n := int64(1000); len(many) < fileNamerBatch+2; n++ {
			many = append(many, n)
		}
		many = append(many, 1, 2)
		if owners, err := r.ListTaskOwners(ctx, append(many, 10)); err != nil || !maps.Equal(owners, map[int64]int64{1: delUser, 2: delUser, 10: delOther, 12: delUser}) {
			t.Errorf("owners %v, %v", owners, err)
		}
		if n, err := r.CountFinishedTasks(ctx, delUser, ftBefore, many); err != nil || n != 0 {
			t.Errorf("counted %d, %v but for 1, 2 and others", n, err)
		}
		if n, err := r.CountFinishedTasks(ctx, delUser, ftBefore, []int64{2}); err != nil || n != 1 {
			t.Errorf("counted %d, %v but for 2", n, err)
		}

		for what, fail := range map[string]struct {
			nth int
			ask func() error
		}{
			"stamp":            {1, func() error { _, err := r.GetPanoDocsStamp(ctx); return err }},
			"comments' stamp":  {2, func() error { _, err := r.GetPanoDocsStamp(ctx); return err }},
			"docs":             {1, func() error { _, err := r.ListPanoDocVersions(ctx); return err }},
			"comments":         {2, func() error { _, err := r.ListPanoDocVersions(ctx); return err }},
			"texts":            {1, func() error { _, err := r.ListFilesShownInDocs(ctx, []int64{1}); return err }},
			"comments' texts":  {2, func() error { _, err := r.ListFilesShownInDocs(ctx, []int64{1}); return err }},
			"owners":           {1, func() error { _, err := r.ListTaskOwners(ctx, []int64{1}); return err }},
			"count":            {1, func() error { _, err := r.CountFinishedTasks(ctx, delUser, ftBefore, nil); return err }},
			"count's excepted": {2, func() error { _, err := r.CountFinishedTasks(ctx, delUser, ftBefore, []int64{2}); return err }},
		} {
			reads := 0
			if err := db.Callback().Query().Before("gorm:query").Register("fail_nth", func(tx *gorm.DB) {
				if reads++; reads == fail.nth {
					_ = tx.AddError(errHook)
				}
			}); err != nil {
				t.Fatal(err)
			}
			if err := fail.ask(); !errors.Is(err, errHook) {
				t.Errorf("%s not read: %v", what, err)
			}
			if err := db.Callback().Query().Remove("fail_nth"); err != nil {
				t.Fatal(err)
			}
		}
	})
}
