// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"
	"time"

	"gorm.io/gorm"

	"github.com/agentrq/agentrq/backend/internal/data/model"
)

func forEachImportFileDB(t *testing.T, fn func(t *testing.T, db *gorm.DB, r Repository)) {
	t.Helper()
	forEachDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		if err := db.AutoMigrate(&model.AccountImportFile{}, &model.AccountImportJob{}, &model.AccountMove{}, &model.DeletedFile{}, &model.PanoDoc{}, &model.PanoFile{}, &model.Task{}, &model.Message{}, &model.Workspace{}, &model.MergedWorkspace{}); err != nil {
			t.Fatal(err)
		}
		fn(t, db, r)
	})
}

func importedFile(id, task, message int64) model.AccountImportFile {
	return model.AccountImportFile{ID: id, UserID: 1, JobID: 7, CreatedAt: dbT0, TaskID: task, MessageID: message, SourceID: "s", Link: "https://files.example.com/s", Host: "files.example.com", Name: "a.png", Status: model.AccountImportFileWaiting, DueAt: dbT0}
}

// claimed is importedFile under a claim.
func claimed(id int64, attempts int) model.AccountImportFile {
	f := importedFile(id, id, 0)
	f.Attempts = attempts
	return f
}

func TestAccountImportFiles_ALifeOfOne(t *testing.T) {
	forEachImportFileDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		ctx := context.Background()
		if _, ok, err := r.ClaimAccountImportFile(ctx, dbT0, dbT0.Add(time.Minute)); ok || err != nil {
			t.Fatalf("claimed one of none: %v, %v", ok, err)
		}
		f := importedFile(1, 5, 0)
		mustCreate(t, db, &f)
		if _, ok, err := r.ClaimAccountImportFile(ctx, dbT0.Add(-time.Second), dbT0); ok || err != nil {
			t.Errorf("claimed one that is not due: %v, %v", ok, err)
		}
		got, ok, err := r.ClaimAccountImportFile(ctx, dbT0, dbT0.Add(time.Minute))
		if err != nil || !ok || got.Attempts != 1 || got.Link != f.Link || got.TaskID != 5 {
			t.Fatalf("claimed %+v, %v, %v", got, ok, err)
		}
		if _, ok, _ := r.ClaimAccountImportFile(ctx, dbT0.Add(30*time.Second), dbT0.Add(time.Hour)); ok {
			t.Error("two have it at once")
		}
		// Its server died: another takes it, and the first ends nothing.
		if got, ok, err = r.ClaimAccountImportFile(ctx, dbT0.Add(time.Minute), dbT0.Add(2*time.Minute)); err != nil || !ok || got.Attempts != 2 {
			t.Fatalf("claimed %+v, %v, %v", got, ok, err)
		}
		if ok, err := r.FailAccountImportFile(ctx, claimed(1, 1), "gone", dbT0); ok || err != nil {
			t.Errorf("the first claim ended it: %v, %v", ok, err)
		}
		if ok, err := r.PostponeAccountImportFile(ctx, claimed(1, 2), 1, dbT0.Add(time.Hour)); !ok || err != nil {
			t.Errorf("not postponed: %v, %v", ok, err)
		}
		if got, ok, _ = r.ClaimAccountImportFile(ctx, dbT0.Add(time.Hour), dbT0.Add(2*time.Hour)); !ok || got.Attempts != 2 {
			t.Fatalf("claimed %+v, %v", got, ok)
		}
		if ok, err := r.FailAccountImportFile(ctx, claimed(1, 2), "gone", dbT0); !ok || err != nil {
			t.Errorf("not given up: %v, %v", ok, err)
		}
		var kept model.AccountImportFile
		if err := db.Take(&kept, 1).Error; err != nil || kept.Link != "" || kept.Name != "a.png" || kept.Reason != "gone" || kept.EndedAt == nil {
			t.Errorf("kept %+v, %v", kept, err)
		}

		// The same file again starts anew; one that is in, or on its way, does not.
		again := importedFile(2, 5, 0)
		again.JobID = 8
		if err := waitForFiles(db, slices.Values([]model.AccountImportFile{again})); err != nil {
			t.Fatal(err)
		}
		third := importedFile(3, 5, 0)
		if err := waitForFiles(db, slices.Values([]model.AccountImportFile{third})); err != nil {
			t.Fatal(err)
		}
		var rows []model.AccountImportFile
		if err := db.Find(&rows).Error; err != nil || len(rows) != 1 || rows[0].ID != 2 || rows[0].JobID != 8 || rows[0].Attempts != 0 || rows[0].Reason != "" || rows[0].EndedAt != nil || rows[0].Link == "" {
			t.Errorf("waits as %+v, %v", rows, err)
		}
		// Another account may have the task once the first deleted it.
		third.UserID = 2
		if err := waitForFiles(db, slices.Values([]model.AccountImportFile{third})); err != nil {
			t.Fatal(err)
		}
		if n := countRows(db, &model.AccountImportFile{}, "id = 3 AND user_id = 2"); n != 1 {
			t.Error("another account's file keeps this one's out")
		}

		if ok, err := r.FailAccountImportFile(ctx, claimed(3, 0), "gone", dbT0); !ok || err != nil {
			t.Fatal(ok, err)
		}
		if err := r.ForgetFailedImportFiles(ctx, dbT0); err != nil || countRows(db, &model.AccountImportFile{}, "1 = 1") != 1 {
			t.Errorf("one given up just now is forgotten, %v", err)
		}
		if err := r.ForgetFailedImportFiles(ctx, dbT0.Add(time.Second)); err != nil || countRows(db, &model.AccountImportFile{}, "1 = 1") != 0 {
			t.Errorf("one given up long ago is kept, %v", err)
		}
	})
}

func TestAccountImportFiles_OneClaimEach(t *testing.T) {
	forEachImportFileDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		for i := range int64(8) {
			f := importedFile(i+1, i+1, 0)
			mustCreate(t, db, &f)
		}
		var mu sync.Mutex
		var claimed []int64
		var all sync.WaitGroup
		for range 4 {
			all.Go(func() {
				for {
					f, ok, err := r.ClaimAccountImportFile(context.Background(), dbT0, dbT0.Add(time.Hour))
					if err != nil {
						t.Error(err)
					}
					if !ok {
						return
					}
					mu.Lock()
					claimed = append(claimed, f.ID)
					mu.Unlock()
				}
			})
		}
		all.Wait()
		// Whoever loses every file they picked may stop while some are left.
		if slices.Sort(claimed); len(slices.Compact(slices.Clone(claimed))) != len(claimed) {
			t.Errorf("claimed %v", claimed)
		}
	})
}

func TestAddImportedFile(t *testing.T) {
	forEachImportFileDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		ctx := context.Background()
		mustCreate(t, db,
			&model.Workspace{ID: 3, UserID: 1, Name: "Site (fork)", ForkOfID: 2},
			&model.Task{ID: 5, UserID: 1, WorkspaceID: 3, UpdatedAt: dbT0, Attachments: []byte(`[{"id":"x","filename":"here.png"}]`)},
			&model.Task{ID: 6, UserID: 2, WorkspaceID: 9}, // a workspace that is gone
			&model.Message{ID: 50, TaskID: 5, UserID: 1, Text: "see"},
			&model.PanoDoc{ID: 8, UserID: 1, Title: "Plan", ExpiresAt: dbT0.Add(time.Hour)},
			&model.PanoFile{ID: 80, DocID: 8, Filename: "c.png", Linked: true},
		)
		if w, err := r.TaskWorkspace(ctx, 5); err != nil || w.ContentID() != 2 {
			t.Errorf("the task's workspace is %+v, %v", w, err)
		}
		if _, err := r.TaskWorkspace(ctx, 6); !errors.Is(err, ErrNotFound) {
			t.Errorf("a task of no workspace: %v", err)
		}
		add := func(f model.AccountImportFile, pano *model.PanoFile, expect bool) error {
			t.Helper()
			key := "k"
			f.Attempts = 0
			if f.DocID != 0 {
				f.TaskID = 0
			}
			mustCreate(t, db, &f)
			if expect {
				if err := r.ExpectFile(ctx, model.FileStoreAttachments, key, dbT0.Add(time.Hour)); err != nil {
					t.Fatal(err)
				}
			}
			err := r.AddImportedFile(ctx, ImportedFile{File: f, Attachment: []byte(`{"id":"new"}`), Pano: pano, PanoMost: 2, Store: model.FileStoreAttachments, Key: key, Size: 4}, dbT0)
			done := countRows(db, &model.AccountImportFile{}, "id = ? AND status = ?", f.ID, model.AccountImportFileDone) == 1
			listed := countRows(db, &model.DeletedFile{}, "1 = 1") == 1
			if done != (err == nil) || expect && listed == done {
				t.Errorf("after %v: in %v, to be deleted %v", err, done, listed)
			}
			db.Where("1 = 1").Delete(&model.DeletedFile{})
			db.Where("1 = 1").Delete(&model.AccountImportFile{})
			return err
		}
		if err := add(importedFile(1, 5, 0), nil, true); err != nil {
			t.Errorf("to a task: %v", err)
		}
		if err := add(importedFile(2, 5, 50), nil, true); err != nil {
			t.Errorf("to a message: %v", err)
		}
		var task model.Task
		var message model.Message
		if err := errors.Join(db.Take(&task, 5).Error, db.Take(&message, 50).Error); err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(attachmentNames(task.Attachments), []string{"here.png", ""}) || len(attachmentNames(message.Attachments)) != 1 || !task.UpdatedAt.Equal(dbT0) {
			t.Errorf("the task has %s, the message %s", task.Attachments, message.Attachments)
		}
		for name, f := range map[string]model.AccountImportFile{"another account's task": importedFile(3, 6, 0), "a message of another task": importedFile(4, 6, 50), "a message that is gone": importedFile(5, 5, 51)} {
			if err := add(f, nil, true); !errors.Is(err, ErrNotFound) {
				t.Errorf("to %s: %v", name, err)
			}
		}
		if err := add(importedFile(6, 5, 0), nil, false); !errors.Is(err, errStoredFileGone) {
			t.Errorf("one that is being deleted: %v", err)
		}
		doc := func(id, of int64) model.AccountImportFile {
			f := importedFile(id, 0, 0)
			f.DocID = of
			return f
		}
		if err := add(doc(7, 8), &model.PanoFile{ID: 81, DocID: 8, Filename: "c.png", Linked: true}, true); !errors.Is(err, ErrImportFileHere) {
			t.Errorf("a linked file of a name there is: %v", err)
		}
		if err := add(doc(8, 8), &model.PanoFile{ID: 82, DocID: 8, Filename: "c.png"}, true); err != nil {
			t.Errorf("an attached one: %v", err)
		}
		if err := add(doc(9, 8), &model.PanoFile{ID: 83, DocID: 8, Filename: "d.png"}, true); !errors.Is(err, ErrImportFileHere) {
			t.Errorf("one too many: %v", err)
		}
		if err := add(doc(10, 9), &model.PanoFile{ID: 84, DocID: 9, Filename: "d.png"}, true); !errors.Is(err, ErrNotFound) {
			t.Errorf("to a doc that is gone: %v", err)
		}
		if err := db.Model(&model.Task{}).Where("id = 5").UpdateColumn("attachments", []byte(`{"id":"no list"}`)).Error; err != nil {
			t.Fatal(err)
		}
		if err := add(importedFile(11, 5, 0), nil, true); err == nil {
			t.Error("added to what is no list")
		}
	})
}

// An account with many files keeps no other waiting, and a host that says
// nothing is asked for one of them, not for each.
func TestAccountImportFiles_ManyOfOneAccount(t *testing.T) {
	forEachImportFileDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		ctx := context.Background()
		for i := range int64(60) {
			f := importedFile(i+1, i+1, 0)
			mustCreate(t, db, &f)
		}
		theirs := importedFile(100, 100, 0)
		theirs.UserID, theirs.DueAt = 2, dbT0.Add(time.Second)
		run := importedFile(101, 101, 0)
		run.FollowsTaskID = 60
		elsewhere := importedFile(102, 102, 0)
		elsewhere.Host = "b.example.com"
		mustCreate(t, db, &theirs, &run, &elsewhere)
		now := dbT0.Add(time.Minute)
		seen := map[int64]bool{}
		var last model.AccountImportFile
		for range 40 {
			f, ok, err := r.ClaimAccountImportFile(ctx, now, now.Add(time.Hour))
			if err != nil || !ok || f.ID == run.ID {
				t.Fatalf("claimed %+v, %v, %v", f, ok, err)
			}
			if seen[f.UserID] = true; f.Host == theirs.Host && f.UserID == 1 {
				last = f
			}
		}
		if !seen[2] {
			t.Error("the other account's file is not among 40 of 61")
		}
		waiting := func(q string, args ...any) int64 {
			return countRows(db, &model.AccountImportFile{}, "status = ? AND user_id = 1 AND host = 'files.example.com'"+q, append([]any{model.AccountImportFileWaiting}, args...)...)
		}
		free := waiting(" AND attempts = 0 AND follows_task_id = 0")
		if err := r.HostGaveNoAnswer(ctx, last, 1, now.Add(time.Minute), "", now); err != nil || free == 0 || waiting(" AND attempts = 0 AND follows_task_id = 0") != 0 || waiting(" AND due_at = ?", now.Add(time.Minute)) != free {
			t.Errorf("of %d files %d wait for the host, %v", free, waiting(" AND due_at = ?", now.Add(time.Minute)), err)
		}
		// The claimed ones are tried by whoever has them.
		if err := db.Model(&model.AccountImportFile{}).Where("user_id = 1").Updates(map[string]any{"attempts": 4, "due_at": dbT0}).Error; err != nil {
			t.Fatal(err)
		}
		last.Attempts = 5
		if err := r.HostGaveNoAnswer(ctx, last, 0, now, "unreachable", now); err != nil || waiting("") != 0 || countRows(db, &model.AccountImportFile{}, "status = ?", model.AccountImportFileWaiting) != 2 {
			t.Errorf("%d still wait for a host that never answered, %v", waiting(""), err)
		}
	})
}

// The runs of a schedule end with its file: they name it, or are given up too.
func TestAccountImportFiles_ThoseThatFollow(t *testing.T) {
	forEachImportFileDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		ctx := context.Background()
		mustCreate(t, db, &model.Task{ID: 5, UserID: 1, WorkspaceID: 3}, &model.Task{ID: 6, UserID: 1, WorkspaceID: 3, ParentID: 5}, &model.Task{ID: 7, UserID: 1, WorkspaceID: 3})
		begin := func() model.AccountImportFile {
			t.Helper()
			db.Where("1 = 1").Delete(&model.AccountImportFile{})
			first, run, moved := importedFile(1, 5, 0), importedFile(2, 6, 0), importedFile(3, 7, 0)
			run.FollowsTaskID, moved.FollowsTaskID = 5, 5
			mustCreate(t, db, &first, &run, &moved)
			return first
		}
		f := begin()
		if err := r.ExpectFile(ctx, model.FileStoreAttachments, "k", dbT0.Add(time.Hour)); err != nil {
			t.Fatal(err)
		}
		if err := r.AddImportedFile(ctx, ImportedFile{File: f, Attachment: []byte(`{"id":"new"}`), Store: model.FileStoreAttachments, Key: "k", Size: 4}, dbT0); err != nil {
			t.Fatal(err)
		}
		if countRows(db, &model.AccountImportFile{}, "id = 2 AND status = ? AND size = 0", model.AccountImportFileDone) != 1 || countRows(db, &model.AccountImportFile{}, "id = 3 AND status = ? AND follows_task_id = 0", model.AccountImportFileWaiting) != 1 {
			t.Error("the run has no file, or a task no longer under the schedule does not get its own")
		}
		// A move took the task, or the run alone, to another account as the file
		// was fetched: each still gets it.
		for what, moved := range map[string][]int64{"all of them": {5, 6, 7}, "the run": {6}} {
			f := begin()
			db.Model(&model.Task{}).Where("1 = 1").Updates(map[string]any{"user_id": 1, "workspace_id": 3, "attachments": nil})
			db.Model(&model.Task{}).Where("id IN ?", moved).UpdateColumn("user_id", 2)
			db.Model(&model.AccountImportFile{}).Where("task_id IN ?", moved).UpdateColumn("user_id", 2)
			if len(moved) == 1 {
				db.Model(&model.Task{}).Where("id = 6").UpdateColumn("workspace_id", 4)
			}
			if err := r.ExpectFile(ctx, model.FileStoreAttachments, "k", dbT0.Add(time.Hour)); err != nil {
				t.Fatal(err)
			}
			if err := r.AddImportedFile(ctx, ImportedFile{File: f, Attachment: []byte(`{"id":"new"}`), Store: model.FileStoreAttachments, Key: "k", Size: 4}, dbT0); err != nil {
				t.Errorf("%s moved: %v", what, err)
			}
			if countRows(db, &model.AccountImportFile{}, "id = 1 AND status = ?", model.AccountImportFileDone) != 1 || countRows(db, &model.AccountImportFile{}, "id = 2 AND (status = ? OR follows_task_id = 0)", model.AccountImportFileDone) != 1 {
				t.Errorf("%s moved: the run waits for a file that came", what)
			}
			if f = begin(); len(moved) == 1 {
				db.Model(&model.AccountImportFile{}).Where("id = 2").UpdateColumn("user_id", 2)
				f.Attempts = 1
				if err := r.HostGaveNoAnswer(ctx, f, 0, dbT0, "unreachable", dbT0); err != nil || countRows(db, &model.AccountImportFile{}, "id = 2 AND status = ?", model.AccountImportFileFailed) != 1 {
					t.Errorf("a run that moved waits for a host given up: %v", err)
				}
			}
		}
		if ok, err := r.FailAccountImportFile(ctx, begin(), "gone", dbT0); !ok || err != nil || countRows(db, &model.AccountImportFile{}, "status = ?", model.AccountImportFileFailed) != 3 {
			t.Errorf("not all given up: %v, %v", ok, err)
		}
	})
}

func TestImportsWithFilesOver(t *testing.T) {
	forEachImportFileDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		over, waits, ended, none := importJob(7, 1, model.AccountImportDone, dbT0), importJob(8, 1, model.AccountImportDone, dbT0), importJob(9, 1, model.AccountImportDone, dbT0), importJob(10, 1, model.AccountImportDone, dbT0)
		ended.FilesEndedAt = &over.CreatedAt
		mustCreate(t, db, &over, &waits, &ended, &none)
		for i, job := range []int64{7, 8, 8, 9} {
			f := importedFile(int64(i+1), int64(i+1), 0)
			if f.JobID = job; i != 2 {
				f.Status = model.AccountImportFileDone
			}
			mustCreate(t, db, &f)
		}
		if ids, err := r.ImportsWithFilesOver(context.Background()); err != nil || !slices.Equal(ids, []int64{7}) {
			t.Errorf("over are %v, %v", ids, err)
		}
	})
}

func TestAccountImportFilesNow(t *testing.T) {
	forEachImportFileDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		ctx, now := context.Background(), dbT0
		over, open, last, theirs := importJob(6, 1, model.AccountImportDone, dbT0), importJob(7, 1, model.AccountImportDone, dbT0), importJob(8, 1, model.AccountImportDone, dbT0), importJob(9, 2, model.AccountImportDone, dbT0)
		over.FilesEndedAt, last.FilesEndedAt = &now, &now
		mustCreate(t, db, &over, &open, &last, &theirs)
		file := func(id, job int64, status int16, name string) {
			f := importedFile(id, id, 0)
			f.JobID, f.Status, f.Name = job, status, name
			if job == 9 {
				f.UserID = 2
			}
			if status == model.AccountImportFileFailed {
				f.Reason = "gone"
			}
			mustCreate(t, db, &f)
		}
		file(1, 6, model.AccountImportFileFailed, "old.png")
		file(2, 7, model.AccountImportFileWaiting, "a.png")
		file(3, 7, model.AccountImportFileFailed, "c.png")
		file(4, 8, model.AccountImportFileFailed, "b.png")
		file(5, 8, model.AccountImportFileDone, "")
		file(6, 9, model.AccountImportFileWaiting, "theirs.png")
		counts := func() []model.AccountImportFileCount {
			t.Helper()
			got, err := r.AccountImportFilesNow(ctx, 1, 8)
			if err != nil {
				t.Fatal(err)
			}
			return got
		}
		if got := counts(); !slices.Equal(got, []model.AccountImportFileCount{{Status: model.AccountImportFileWaiting, Files: 1}, {Status: model.AccountImportFileDone, Files: 1}, {Status: model.AccountImportFileFailed, AtHost: "files.example.com", Reason: "gone", Files: 2}}) {
			t.Errorf("counted %+v", got)
		}
		names, err := r.FailedImportFileNames(ctx, 1, 8, false, "files.example.com", "gone", 5)
		if err != nil || !slices.Equal(names, []string{"b.png", "c.png"}) {
			t.Errorf("named %q, %v", names, err)
		}
		if names, _ = r.FailedImportFileNames(ctx, 1, 8, false, "files.example.com", "gone", 1); len(names) != 1 {
			t.Errorf("named %q of at most one", names)
		}
		if names, err = r.FailedImportFileNames(ctx, 1, 8, true, "files.example.com", "gone", 5); err != nil || !slices.Equal(names, []string{"b.png"}) {
			t.Errorf("named %q of the last alone, %v", names, err)
		}
		// All of its files ended, and nobody said so yet.
		untold := importJob(10, 1, model.AccountImportDone, dbT0)
		mustCreate(t, db, &untold)
		file(7, 10, model.AccountImportFileDone, "")

		if n, err := r.StopAccountImportFiles(ctx, 1, "stopped", now); n != 1 || err != nil {
			t.Errorf("stopped %d, %v", n, err)
		}
		if n, err := r.StopAccountImportFiles(ctx, 1, "stopped", now); n != 0 || err != nil {
			t.Errorf("stopped %d again, %v", n, err)
		}
		if _, last, err := r.EndAccountImportFiles(ctx, 7, now); last || err != nil {
			t.Errorf("another ends it too: %v, %v", last, err)
		}
		if countRows(db, &model.AccountImportFile{}, "id = 2 AND link = '' AND reason = 'stopped' AND status = ?", model.AccountImportFileFailed) != 1 || countRows(db, &model.AccountImportFile{}, "id = 6 AND status = ?", model.AccountImportFileWaiting) != 1 {
			t.Error("it stopped others, or kept the link")
		}
		if _, last, err := r.EndAccountImportFiles(ctx, 10, now); !last || err != nil {
			t.Errorf("a stop kept another import's end from its person: %v, %v", last, err)
		}
	})
}

// Two at once for one task lose neither.
func TestAddImportedFile_TwoAtOnce(t *testing.T) {
	forEachImportFileDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		ctx := context.Background()
		mustCreate(t, db, &model.Task{ID: 5, UserID: 1})
		var all sync.WaitGroup
		for i := range int64(4) {
			f := importedFile(i+1, 5, 0)
			f.SourceID = string(rune('a' + i))
			mustCreate(t, db, &f)
			if err := r.ExpectFile(ctx, model.FileStoreAttachments, f.SourceID, dbT0.Add(time.Hour)); err != nil {
				t.Fatal(err)
			}
			all.Go(func() {
				if err := r.AddImportedFile(ctx, ImportedFile{File: f, Attachment: []byte(`{"id":"new"}`), Store: model.FileStoreAttachments, Key: f.SourceID}, dbT0); err != nil {
					t.Error(err)
				}
			})
		}
		all.Wait()
		var task model.Task
		if err := db.Take(&task, 5).Error; err != nil || len(attachmentNames(task.Attachments)) != 4 {
			t.Errorf("the task has %s, %v", task.Attachments, err)
		}
	})
}

func TestEndAccountImportFiles(t *testing.T) {
	forEachImportFileDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		ctx, now := context.Background(), dbT0
		job := importJob(7, 1, model.AccountImportDone, dbT0)
		in, failed, waiting := importedFile(1, 1, 0), importedFile(2, 2, 0), importedFile(3, 3, 0)
		in.Status, in.Size, in.EndedAt = model.AccountImportFileDone, 5, &now
		failed.Status, failed.Reason, failed.Size, failed.EndedAt = model.AccountImportFileFailed, "gone", 9, &now
		mustCreate(t, db, &job, &in, &failed, &waiting)
		if _, last, err := r.EndAccountImportFiles(ctx, 7, now); last || err != nil {
			t.Errorf("ended with one waiting: %v, %v", last, err)
		}
		if ok, err := r.FailAccountImportFile(ctx, claimed(3, 0), "gone", now); !ok || err != nil {
			t.Fatal(ok, err)
		}
		if j, last, err := r.EndAccountImportFiles(ctx, 7, now); !last || err != nil || j.UserID != 1 || j.ByUserID != 9 {
			t.Errorf("ended %+v, %v, %v", j, last, err)
		}
		if _, last, err := r.EndAccountImportFiles(ctx, 7, now); last || err != nil {
			t.Errorf("ended twice: %v, %v", last, err)
		}
		counts, err := r.CountAccountImportFiles(ctx, 7)
		if err != nil || !slices.Equal(counts, []model.AccountImportFileCount{{Status: model.AccountImportFileDone, Files: 1}, {Status: model.AccountImportFileFailed, AtHost: "files.example.com", Reason: "gone", Files: 2}}) {
			t.Errorf("counted %+v, %v", counts, err)
		}
		if size, err := r.AccountImportFilesSize(ctx, 1, now); size != 5 || err != nil {
			t.Errorf("%d bytes, %v", size, err)
		}
		if size, err := r.AccountImportFilesSize(ctx, 1, now.Add(time.Second)); size != 0 || err != nil {
			t.Errorf("%d bytes later, %v", size, err)
		}
	})
}

// A message is found by its time to the millisecond, as Postgres rounds it,
// and its text; of two alike, each is found once.
func TestAccountImportFilesHere_FindsMessages(t *testing.T) {
	forEachImportFileDB(t, func(t *testing.T, db *gorm.DB, _ Repository) {
		at := dbT0.Add(123*time.Millisecond + 999_999*time.Nanosecond)
		mustCreate(t, db,
			&model.Task{ID: 5, UserID: 1}, &model.Task{ID: 6, UserID: 2},
			&model.Message{ID: 1, TaskID: 5, UserID: 1, Text: "see", CreatedAt: at},
			&model.Message{ID: 2, TaskID: 5, UserID: 1, Text: "see", CreatedAt: at, Attachments: []byte(`[{"filename":"a.png"}]`)},
			&model.Message{ID: 3, TaskID: 5, UserID: 1, Text: "other", CreatedAt: at},
			&model.Message{ID: 4, TaskID: 5, UserID: 1, Text: "see", CreatedAt: at.Add(time.Minute)},
			&model.Message{ID: 5, TaskID: 6, UserID: 2, Text: "see", CreatedAt: at},
		)
		first := MessageKey(5, at, "see")
		second, theirs := first, MessageKey(6, at, "see")
		second.Nth = 1
		ids := AccountImportIDs{FileMessages: map[model.AccountImportMessageKey]bool{first: true, second: true, theirs: true}}
		got, err := accountImportFilesHere(db, 1, ids, model.AccountImportState{Tasks: map[int64]model.AccountImportHeld{5: {Mine: true}, 6: {}}})
		if err != nil {
			t.Fatal(err)
		}
		if len(got.Messages) != 2 || got.Messages[first].ID != 1 || got.Messages[second].ID != 2 || !slices.Equal(got.Messages[second].Files, []string{"a.png"}) {
			t.Errorf("found %+v", got.Messages)
		}
	})
}

// Each statement can fail, and its caller is told.
func TestAccountImportFiles_EveryStatementFailure(t *testing.T) {
	ctx := context.Background()
	doc := importedFile(2, 0, 0)
	doc.DocID, doc.SourceID = 8, "d"
	key := MessageKey(5, dbT0, "see")
	ids := AccountImportIDs{FileTasks: []int64{5}, FileDocs: []int64{8}, FileMessages: map[model.AccountImportMessageKey]bool{key: true}}
	state := model.AccountImportState{Tasks: map[int64]model.AccountImportHeld{5: {Mine: true}}, PanoDocs: map[int64]model.AccountImportHeld{8: {Mine: true}}}
	add := func(r Repository, f model.AccountImportFile) error {
		return r.AddImportedFile(ctx, ImportedFile{File: f, Attachment: []byte(`{}`), Pano: &model.PanoFile{ID: 9, DocID: 8}, PanoMost: 5, Store: "pano", Key: "k"}, dbT0)
	}
	for name, do := range map[string]func(db *gorm.DB, r Repository) error{
		"what is here": func(db *gorm.DB, _ Repository) error {
			_, err := accountImportFilesHere(db, 1, ids, state)
			return err
		},
		"a claim": func(_ *gorm.DB, r Repository) error {
			_, _, err := r.ClaimAccountImportFile(ctx, dbT0, dbT0.Add(time.Minute))
			return err
		},
		"to a task": func(_ *gorm.DB, r Repository) error { return add(r, importedFile(1, 5, 0)) },
		"to a doc":  func(_ *gorm.DB, r Repository) error { return add(r, doc) },
		"a give-up": func(_ *gorm.DB, r Repository) error {
			_, err := r.FailAccountImportFile(ctx, importedFile(1, 5, 0), "gone", dbT0)
			return err
		},
		"a silent host": func(_ *gorm.DB, r Repository) error {
			return r.HostGaveNoAnswer(ctx, claimed(1, 1), 0, dbT0, "gone", dbT0)
		},
		"a workspace": func(_ *gorm.DB, r Repository) error {
			_, err := r.TaskWorkspace(ctx, 5)
			return err
		},
		"a stop": func(_ *gorm.DB, r Repository) error {
			_, err := r.StopAccountImportFiles(ctx, 1, "stopped", dbT0)
			return err
		},
		"the end": func(db *gorm.DB, r Repository) error {
			_, _, err := r.EndAccountImportFiles(ctx, 7, dbT0)
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			for n := 1; ; n++ {
				db, r := crudDB(t)
				if err := db.AutoMigrate(&model.AccountImportFile{}, &model.AccountImportJob{}, &model.AccountMove{}, &model.DeletedFile{}, &model.PanoDoc{}, &model.PanoFile{}); err != nil {
					t.Fatal(err)
				}
				task, page, run := importedFile(1, 5, 0), doc, importedFile(3, 6, 0)
				run.FollowsTaskID = 5
				job := importJob(7, 1, model.AccountImportDone, dbT0)
				rows := []any{&model.Workspace{ID: 3, UserID: 1, Name: "Site"}, &model.Task{ID: 5, UserID: 1, WorkspaceID: 3}, &model.Message{ID: 50, TaskID: 5, UserID: 1, Text: "see", CreatedAt: dbT0},
					&model.PanoDoc{ID: 8, UserID: 1, Title: "Plan", ExpiresAt: dbT0.Add(time.Hour)}, &job}
				if name != "the end" {
					rows = append(rows, &task, &page, &run, &model.Task{ID: 6, UserID: 1, WorkspaceID: 3, ParentID: 5})
				}
				mustCreate(t, db, rows...)
				if err := r.ExpectFile(ctx, "pano", "k", dbT0.Add(time.Hour)); err != nil {
					t.Fatal(err)
				}
				ran := failNth(db, n)
				err := do(db, r)
				if *ran < n {
					if err != nil {
						t.Errorf("with none failing: %v", err)
					}
					return
				}
				if !errors.Is(err, errInjected) {
					t.Errorf("statement %d failed, and it answered %v", n, err)
				}
			}
		})
	}
}
