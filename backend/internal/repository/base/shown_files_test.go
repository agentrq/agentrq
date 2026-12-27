// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/mustafaturan/monoflake"
	"gorm.io/gorm"

	"github.com/agentrq/agentrq/backend/internal/data/model"
)

// A doc shows a task's file in every form its address has, itself or in a
// comment, once for each doc, also where a character of it is escaped as
// Markdown, HTML or an address may. A link to the task itself is one with no id,
// and another kind of file none.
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
			{ID: 5, UserID: delUser, Version: 1, Markdown: strings.Join([]string{
				"/storage/" + strings.Replace(key(1), "-", `\-`, 1), "/storage/" + strings.Replace(key(2), "-", "&#45;", 1),
				"https://files.example/" + strings.Replace(key(3), "-", "%2D", 1), "https://img.example/?url=" + url.QueryEscape("https://a.example/storage/"+key(4)),
				`{"url":"\/api\/v1\/workspaces\/` + id(1) + `\/tasks\/` + id(6) + `\/attachments\/old\_1"}`, "100% \\ &amp; %2",
			}, "\n")},
		} {
			mustCreate(t, db, &d)
		}
		for n, c := range []model.PanoComment{{DocID: 2, Body: "/storage/" + key(1) + " /storage/" + key(6)}, {DocID: 2, Body: "ok"}, {DocID: 4, Body: "/storage/" + key(7)}} {
			c.ID = int64(n + 1)
			mustCreate(t, db, &c)
		}

		stamp(model.DocsStamp{Docs: 5, Versions: 7, Ids: 15, Comments: 3, LastComment: 3})
		docs, err := r.ListPanoDocVersions(ctx)
		slices.SortFunc(docs, func(a, b model.DocVersion) int { return int(a.ID - b.ID) })
		if err != nil || !slices.Equal(docs, []model.DocVersion{{ID: 1, Version: 3}, {ID: 2, Version: 1, Comments: 2}, {ID: 3, Version: 1}, {ID: 4, Version: 1, Comments: 1}, {ID: 5, Version: 1}}) {
			t.Errorf("docs %+v, %v", docs, err)
		}
		got, err := r.ListFilesShownInDocs(ctx, []int64{1, 2, 3, 5})
		slices.SortFunc(got, func(a, b model.ShownFile) int { return int(100*(a.DocID-b.DocID) + a.TaskID - b.TaskID) })
		if want := []model.ShownFile{{DocID: 1, TaskID: 1, ID: id(900)}, {DocID: 1, TaskID: 2, ID: id(900)}, {DocID: 1, TaskID: 3, ID: "old-1_a"}, {DocID: 1, TaskID: 4}, {DocID: 2, TaskID: 1, ID: id(900)}, {DocID: 2, TaskID: 6, ID: id(900)},
			{DocID: 5, TaskID: 1, ID: id(900)}, {DocID: 5, TaskID: 2, ID: id(900)}, {DocID: 5, TaskID: 3, ID: id(900)}, {DocID: 5, TaskID: 4, ID: id(900)}, {DocID: 5, TaskID: 6, ID: "old_1"}}; err != nil || !slices.Equal(got, want) {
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

// A doc links to a task by any page of the app that opens it, with the server's
// name or without, in Markdown or HTML, and with characters escaped.
func TestListFilesShownInDocs_Links(t *testing.T) {
	forEachKept(t, func(t *testing.T, db *gorm.DB, r Repository) {
		migrateAll(t, db)
		id := func(n int64) string { return monoflake.ID(n).String() }
		ws, task := id(1), id(42)
		page := "/workspaces/" + ws + "/tasks/" + task
		linked := map[string]bool{
			"see [it](" + page + ") there": true, "https://old.example" + page + "?a=1#m": true, `<a href="` + page + `">it</a>`: true,
			"<https://a.example" + page + "/instances>": true, "[it][1]\n\n[1]: " + page + "/edit": true,
			strings.ReplaceAll(page, "/", `\/`): true, strings.ReplaceAll(page, "/", "&#47;"): true, "https://b.example/?to=" + url.QueryEscape(page): true,
			"/tasks/active/" + ws + "/" + task: true, "/workspaces/" + ws + "/board/chat/" + task: true, "/kanban/chat/" + ws + "/" + task: true,
			"/pano/chat/" + ws + "/" + task: true, "/pano/" + id(5) + "/chat/" + ws + "/" + task: true, "/teams/" + id(6) + "/tasks/" + task: true,
			"/workspaces/" + ws: false, page[:len(page)-1]: false, "/workspaces/" + ws + "/tasks/new": false, "task " + task: false, "/pano/" + task: false, "/tasks/active": false,
		}
		var ids int64
		for text, want := range linked {
			ids += 2
			mustCreate(t, db, &model.PanoDoc{ID: ids, UserID: delUser, Version: 1, Markdown: text})
			mustCreate(t, db, &model.PanoDoc{ID: ids + 1, UserID: delUser, Version: 1})
			mustCreate(t, db, &model.PanoComment{ID: ids, DocID: ids + 1, Body: text})
			for what, doc := range map[string]int64{"a doc": ids, "a comment": ids + 1} {
				got, err := r.ListFilesShownInDocs(context.Background(), []int64{doc})
				if err != nil || slices.Contains(got, model.ShownFile{DocID: doc, TaskID: 42}) != want || !want && len(got) > 0 {
					t.Errorf("%q in %s: %+v, %v, want it linked %v", text, what, got, err, want)
				}
			}
		}
	})
}

// A doc takes its id before its files are stored, so one saved last may have a
// lower id than another: the stamp tells it, also from one deleted meanwhile.
func TestDocsStampTellsADocSavedLate(t *testing.T) {
	forEachKept(t, func(t *testing.T, db *gorm.DB, r Repository) {
		migrateAll(t, db)
		for _, id := range []int64{10, 30} {
			mustCreate(t, db, &model.PanoDoc{ID: id, UserID: delUser, Version: 1})
		}
		before, err := r.GetPanoDocsStamp(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if _, err := r.DeletePanoDoc(context.Background(), delUser, 10); err != nil {
			t.Fatal(err)
		}
		mustCreate(t, db, &model.PanoDoc{ID: 20, UserID: delUser, Version: 1})
		if after, err := r.GetPanoDocsStamp(context.Background()); err != nil || after == before {
			t.Errorf("another doc, and the same stamp %+v, %v", after, err)
		}
	})
}

// A doc saved, or commented on, after the caller looked keeps the task, with
// all it has.
func TestDeleteFinishedTask_KeepsItWhenADocChanged(t *testing.T) {
	forEachKept(t, func(t *testing.T, db *gorm.DB, r Repository) {
		ctx := context.Background()
		migrateAll(t, db)
		seedFinished(t, db)
		for _, change := range []any{&model.PanoDoc{ID: 5, UserID: delUser, Version: 1}, &model.PanoComment{ID: 6, DocID: 5}} {
			looked, err := r.GetPanoDocsStamp(ctx)
			if err != nil {
				t.Fatal(err)
			}
			mustCreate(t, db, change)
			all := rowsByTable(t, db)
			if _, err := r.DeleteFinishedTask(ctx, delUser, 1, delUser, ftBefore, looked); !errors.Is(err, ErrDocsChanged) {
				t.Errorf("after %T: %v", change, err)
			}
			if left := rowsByTable(t, db); !slices.Equal(left, all) {
				t.Errorf("after %T, something was deleted", change)
			}
		}
		looked, err := r.GetPanoDocsStamp(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := r.DeleteFinishedTask(ctx, delUser, 1, delUser, ftBefore, looked); err != nil {
			t.Errorf("no doc changed: %v", err)
		}
	})
}
