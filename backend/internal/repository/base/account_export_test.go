// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

func exportDB(t *testing.T) (*gorm.DB, Repository) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file::memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := db.AutoMigrate(&model.AccountExport{}, &model.AccountMove{}, &model.Workspace{}, &model.MergedWorkspace{}, &model.Preset{}, &model.WorkspaceGitSync{}, &model.Memory{}, &model.PanoDoc{}, &model.PanoFile{}, &model.Task{}, &model.Message{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return db, New(&mockDB{db: db})
}

func create(t *testing.T, db *gorm.DB, rows ...any) {
	t.Helper()
	for _, r := range rows {
		if err := db.Create(r).Error; err != nil {
			t.Fatalf("create %T: %v", r, err)
		}
	}
}

func TestExportPresetsAndMemories_OnlyTheAccountsInOrder(t *testing.T) {
	db, repo := exportDB(t)
	ctx := context.Background()
	create(t, db,
		&model.Workspace{ID: 7, UserID: memUserID, Name: "seven"},
		&model.Workspace{ID: 8, UserID: memUserID, Name: "eight"},
		&model.Workspace{ID: 9, UserID: memUserID, Name: "nine"},
		// Left of a workspace that is gone.
		&model.Preset{ID: 5, UserID: memUserID, WorkspaceID: 6, Name: "gone"},
		&model.Memory{ID: 5, UserID: memUserID, WorkspaceID: 6, Name: "gone.md"},
		&model.Preset{ID: 1, UserID: memUserID, WorkspaceID: 7, Name: "b"},
		&model.Preset{ID: 2, UserID: memUserID, WorkspaceID: 0, Name: "z"},
		&model.Preset{ID: 3, UserID: memUserID, WorkspaceID: 7, Name: "a"},
		&model.Preset{ID: 4, UserID: memOtherUserID, WorkspaceID: 7, Name: "c"},
		&model.Memory{ID: 1, UserID: memUserID, WorkspaceID: 9, Name: "b.md"},
		&model.Memory{ID: 2, UserID: memUserID, WorkspaceID: 8, Name: "z.md"},
		&model.Memory{ID: 3, UserID: memOtherUserID, WorkspaceID: 8, Name: "a.md"},
	)

	presets, err := repo.ExportPresets(ctx, memUserID)
	if err != nil || len(presets) != 3 || presets[0].ID != 2 || presets[1].ID != 3 || presets[2].ID != 1 {
		t.Fatalf("ExportPresets returned %+v, %v; want 2, 3, 1", presets, err)
	}
	memories, err := repo.ExportMemories(ctx, memUserID, 0, "", 10)
	if err != nil || len(memories) != 2 || memories[0].ID != 2 || memories[1].ID != 1 {
		t.Fatalf("ExportMemories returned %+v, %v; want 2, 1", memories, err)
	}
	create(t, db, &model.Memory{ID: 4, UserID: memUserID, WorkspaceID: 9, Name: "c.md"})
	var read []int64
	for last := (model.Memory{}); ; {
		page, err := repo.ExportMemories(ctx, memUserID, last.WorkspaceID, last.Name, 1)
		if err != nil {
			t.Fatal(err)
		}
		if len(page) == 0 {
			break
		}
		last = page[0]
		read = append(read, last.ID)
	}
	if !slices.Equal(read, []int64{2, 1, 4}) {
		t.Errorf("read a page at a time: %v, want 2, 1, 4", read)
	}
}

func TestExportPanoDocs_LeavesOutTheExpiredAndKeepsTheMarkdown(t *testing.T) {
	db, repo := exportDB(t)
	now := time.Now()
	create(t, db,
		&model.PanoDoc{ID: 2, UserID: memUserID, Markdown: "# two", ExpiresAt: now.Add(time.Hour)},
		&model.PanoDoc{ID: 1, UserID: memUserID, Markdown: "# one", ExpiresAt: now.Add(time.Hour)},
		&model.PanoDoc{ID: 3, UserID: memUserID, ExpiresAt: now.Add(-time.Hour)},
		&model.PanoDoc{ID: 4, UserID: memOtherUserID, ExpiresAt: now.Add(time.Hour)},
	)
	docs, err := repo.ExportPanoDocs(context.Background(), memUserID, now, 0, 10)
	if err != nil || len(docs) != 2 || docs[0].ID != 1 || docs[0].Markdown != "# one" || docs[1].ID != 2 {
		t.Fatalf("ExportPanoDocs returned %+v, %v; want 1 then 2 with markdown", docs, err)
	}
	if docs, err := repo.ExportPanoDocs(context.Background(), memUserID, now, 0, 1); err != nil || len(docs) != 1 || docs[0].ID != 1 {
		t.Errorf("a page of one is %+v, %v", docs, err)
	}
	if docs, err := repo.ExportPanoDocs(context.Background(), memUserID, now, 1, 1); err != nil || len(docs) != 1 || docs[0].ID != 2 {
		t.Errorf("the page after 1 is %+v, %v", docs, err)
	}
}

func TestExportTasks_PagesByIDWithoutRepeats(t *testing.T) {
	db, repo := exportDB(t)
	ctx := context.Background()
	at := time.Now()
	create(t, db,
		&model.Task{ID: 30, UserID: memUserID, CreatedAt: at},
		&model.Task{ID: 10, UserID: memUserID, CreatedAt: at},
		&model.Task{ID: 20, UserID: memUserID, CreatedAt: at},
		&model.Task{ID: 15, UserID: memOtherUserID, CreatedAt: at},
	)
	first, err := repo.ExportTasks(ctx, memUserID, 0, 2)
	if err != nil || len(first) != 2 || first[0].ID != 10 || first[1].ID != 20 {
		t.Fatalf("the first page is %+v, %v; want 10, 20", first, err)
	}
	second, err := repo.ExportTasks(ctx, memUserID, 20, 2)
	if err != nil || len(second) != 1 || second[0].ID != 30 {
		t.Fatalf("the second page is %+v, %v; want 30", second, err)
	}
}

func TestExportMessages_OldestFirstWithinEachTask(t *testing.T) {
	db, repo := exportDB(t)
	ctx := context.Background()
	at := time.Now()
	create(t, db,
		&model.Message{ID: 1, TaskID: 20, CreatedAt: at},
		&model.Message{ID: 2, TaskID: 10, CreatedAt: at.Add(time.Minute)},
		&model.Message{ID: 3, TaskID: 10, CreatedAt: at},
		&model.Message{ID: 4, TaskID: 99, CreatedAt: at},
	)
	got, err := repo.ExportMessages(ctx, []int64{10, 20})
	if err != nil || len(got) != 3 || got[0].ID != 3 || got[1].ID != 2 || got[2].ID != 1 {
		t.Fatalf("ExportMessages returned %+v, %v; want 3, 2, 1", got, err)
	}
	none, err := repo.ExportMessages(ctx, nil)
	if err != nil || none == nil || len(none) != 0 {
		t.Fatalf("ExportMessages of no tasks returned %+v, %v; want an empty list", none, err)
	}
}

func TestAccountExports_RecordListAndForget(t *testing.T) {
	db, _ := exportDB(t)
	repo := keptByAddOn(t, db)
	mustCreate(t, db, &model.User{ID: memUserID, Email: "a@example.com"}, &model.User{ID: memOtherUserID, Email: "b@example.com"})
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Second)
	for _, e := range []model.AccountExport{
		{ID: 1, UserID: memUserID, CreatedAt: now.Add(-25 * time.Hour)},
		{ID: 2, UserID: memUserID, CreatedAt: now.Add(-time.Hour)},
		{ID: 3, UserID: memUserID, CreatedAt: now.Add(-2 * time.Hour)},
		{ID: 4, UserID: memOtherUserID, CreatedAt: now},
	} {
		if err := repo.RecordAccountExport(ctx, e); err != nil {
			t.Fatalf("RecordAccountExport(%d) returned %v", e.ID, err)
		}
	}
	since := now.Add(-24 * time.Hour)
	got, err := repo.ListAccountExportsSince(ctx, FileOf{UserID: memUserID, Kind: "account"}, since)
	if err != nil || len(got) != 2 || !got[0].Equal(now.Add(-2*time.Hour)) || !got[1].Equal(now.Add(-time.Hour)) {
		t.Fatalf("ListAccountExportsSince returned %v, %v; want the two of the last day, oldest first", got, err)
	}
	if err := repo.ForgetAccountExport(ctx, 2); err != nil {
		t.Fatalf("ForgetAccountExport returned %v", err)
	}
	got, err = repo.ListAccountExportsSince(ctx, FileOf{UserID: memUserID, Kind: "account"}, since)
	if err != nil || len(got) != 1 {
		t.Fatalf("after forgetting one, ListAccountExportsSince returned %v, %v; want one", got, err)
	}
	none, err := repo.ListAccountExportsSince(ctx, FileOf{UserID: 99, Kind: "account"}, since)
	if err != nil || none == nil || len(none) != 0 {
		t.Fatalf("an account with no exports read %v, %v; want an empty list", none, err)
	}
}

func TestExportPanoFiles_OfTheDocsAsked(t *testing.T) {
	db, repo := exportDB(t)
	create(t, db, &model.PanoFile{ID: 3, DocID: 1}, &model.PanoFile{ID: 2, DocID: 5}, &model.PanoFile{ID: 1, DocID: 5}, &model.PanoFile{ID: 4, DocID: 6})
	files, err := repo.ExportPanoFiles(context.Background(), []int64{5, 1})
	if err != nil || len(files) != 3 || files[0].ID != 3 || files[1].ID != 1 || files[2].ID != 2 {
		t.Errorf("read %+v, %v", files, err)
	}
}

func TestExportLinks_AreTheAccountsOwn(t *testing.T) {
	db, repo := exportDB(t)
	if err := db.AutoMigrate(&model.TaskBlocker{}, &model.PanoDocTask{}); err != nil {
		t.Fatal(err)
	}
	for _, row := range []any{
		&model.TaskBlocker{TaskID: 902, BlockerID: 901, UserID: memUserID}, &model.TaskBlocker{TaskID: 901, BlockerID: 903, UserID: memUserID}, &model.TaskBlocker{TaskID: 904, BlockerID: 905, UserID: memUserID + 1},
		&model.PanoDoc{ID: 911, UserID: memUserID}, &model.PanoDoc{ID: 912, UserID: memUserID + 1},
		&model.PanoDocTask{ID: 1, UserID: memUserID, DocID: 911, TaskID: 902, Unticked: true}, &model.PanoDocTask{ID: 2, UserID: memUserID + 1, DocID: 912, TaskID: 904}, &model.PanoDocTask{ID: 3, UserID: memUserID, DocID: 913, TaskID: 902},
	} {
		if err := db.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	blockers, err := repo.ExportTaskBlockers(context.Background(), memUserID)
	if err != nil || len(blockers) != 2 || blockers[0].TaskID != 901 || blockers[0].BlockerID != 903 || blockers[1].TaskID != 902 {
		t.Errorf("waits %+v, %v", blockers, err)
	}
	docs, err := repo.ExportPanoDocTasks(context.Background(), memUserID)
	if err != nil || len(docs) != 1 || docs[0].DocID != 911 || docs[0].TaskID != 902 || !docs[0].Unticked {
		t.Errorf("docs %+v, %v", docs, err)
	}
}
