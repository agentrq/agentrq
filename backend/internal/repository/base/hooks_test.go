// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/internal/data/model"
)

var errHook = errors.New("the add-on refused")

// hookRec is an add-on's hooks, recording each call, and what each queued
// to run after commit; the hook named fail refuses.
type hookRec struct {
	fail  string
	calls []string
}

func (r *hookRec) call(tx *gorm.DB, name string, args ...any) error {
	r.calls = append(r.calls, strings.TrimSpace(name+" "+fmt.Sprint(args...)))
	addon.AfterCommit(tx, func(context.Context) { r.calls = append(r.calls, "after "+name) })
	if name == r.fail {
		return errHook
	}
	return nil
}

func (r *hookRec) hooks() addon.Hooks {
	return addon.Hooks{
		TaskChanged: func(tx *gorm.DB, t addon.Task) error {
			return r.call(tx, "TaskChanged", fmt.Sprintf("%d/%d/%d %s %s %v", t.ID, t.UserID, t.WorkspaceID, t.Title, t.Status, !t.CreatedAt.IsZero()))
		},
		TaskMoved: func(tx *gorm.DB, t addon.Task, fromWorkspaceID int64) error {
			return r.call(tx, "TaskMoved", fmt.Sprintf("%d/%d/%d %s from %d", t.ID, t.UserID, t.WorkspaceID, t.Status, fromWorkspaceID))
		},
		TaskDeleting: func(tx *gorm.DB, tasks *gorm.DB, userID int64, at time.Time) error {
			var ids []int64
			if err := tasks.Pluck("id", &ids).Error; err != nil {
				return err
			}
			return r.call(tx, "TaskDeleting", ids, " ", userID)
		},
		TasksDeleted: func(tx *gorm.DB, taskIDs any) error {
			var ids []int64
			if err := tx.Model(&model.Task{}).Where("id IN (?)", taskIDs).Pluck("id", &ids).Error; err != nil {
				return err
			}
			return r.call(tx, "TasksDeleted", ids)
		},
		WorkspaceArchived: func(tx *gorm.DB, workspaceID, userID int64, at time.Time) error {
			return r.call(tx, "WorkspaceArchived", workspaceID, " ", userID)
		},
		WorkspaceDeleting: func(tx *gorm.DB, workspaceID, userID int64, at time.Time) error {
			return r.call(tx, "WorkspaceDeleting", workspaceID, " ", userID)
		},
		WorkspaceDeleted: func(tx *gorm.DB, workspaceID int64) error { return r.call(tx, "WorkspaceDeleted", workspaceID) },
		WorkspaceMoved: func(tx *gorm.DB, workspaceID, from, to int64) error {
			return r.call(tx, "WorkspaceMoved", workspaceID, " ", from, " ", to)
		},
		WorkspaceIDReset: func(tx *gorm.DB, userID, oldID, newID int64) error {
			return r.call(tx, "WorkspaceIDReset", userID, " ", oldID, " ", newID)
		},
		AccountIDReset: func(tx *gorm.DB, oldID, newID int64) error {
			return r.call(tx, "AccountIDReset", oldID, " ", newID)
		},
		PanoDocDeleted: func(tx *gorm.DB, docID int64) error { return r.call(tx, "PanoDocDeleted", docID) },
		AccountDeleting: func(tx *gorm.DB, userID int64, email string, at time.Time) error {
			return r.call(tx, "AccountDeleting", userID, " ", email)
		},
		AccountDeleted: func(tx *gorm.DB, userID int64, at time.Time) error { return r.call(tx, "AccountDeleted", userID) },
		AccountEmptied: func(tx *gorm.DB, userID int64, at time.Time) error { return r.call(tx, "AccountEmptied", userID) },
		AccountCreated: func(tx *gorm.DB, a addon.Account) error { return r.call(tx, "AccountCreated", a.ID, " ", a.Email) },
		ObjectCreated: func(tx *gorm.DB, o addon.Object) error {
			return r.call(tx, "ObjectCreated", string(o.Type), " ", o.ID, " ", o.UserID)
		},
		AgentStarting: func(tx *gorm.DB, s addon.AgentSession) error {
			return r.call(tx, "AgentStarting", s.ID, " ", s.UserID, " ", s.WorkspaceID, " ", s.MachineID)
		},
	}
}

// hooked is a repository on every table of the server's, its add-on's hooks
// rec; another add-on, registered before it, has no hooks and runs nothing.
func hooked(t *testing.T, rec *hookRec) (*gorm.DB, Repository) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file:"+filepath.Join(t.TempDir(), "hooks.db")+"?_pragma=foreign_keys(1)"), &gorm.Config{TranslateError: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(model.Migrated()...); err != nil {
		t.Fatal(err)
	}
	SetHooks([]addon.Hooks{{}, rec.hooks()})
	t.Cleanup(func() { SetHooks(nil) })
	for _, w := range []model.Workspace{{ID: 100, UserID: 10, Name: "api"}, {ID: 101, UserID: 10, Name: "web"}} {
		if err := db.Create(&w).Error; err != nil {
			t.Fatal(err)
		}
	}
	return db, New(&mockDB{db: db})
}

// took is rec's calls since the last, which it forgets.
func (r *hookRec) took() string {
	got := strings.Join(r.calls, "; ")
	r.calls = nil
	return got
}

func TestSetHooksLeavesOutWhatIsNil(t *testing.T) {
	t.Cleanup(func() { SetHooks(nil) })
	rec := &hookRec{}
	SetHooks([]addon.Hooks{{}, rec.hooks(), {WorkspaceDeleted: rec.hooks().WorkspaceDeleted}})
	if len(hooks.taskChanged) != 1 || len(hooks.workspaceDeleted) != 2 || len(hooks.panoDocDeleted) != 1 || len(hooks.accountDeleted) != 1 {
		t.Errorf("hooks set: %+v", hooks)
	}
	SetHooks(nil)
	// None is left: the server's own code has no hooks of its own.
	if !reflect.DeepEqual(hooks, hookSet{}) {
		t.Errorf("SetHooks(nil) left hooks: %+v", hooks)
	}
}

// A task's changes run TaskChanged in their transaction, with the task, and
// what it queued once it commits.
func TestTaskHooks(t *testing.T) {
	rec := &hookRec{}
	db, r := hooked(t, rec)
	ctx := context.Background()
	now := time.Now()
	task := model.Task{ID: 1, UserID: 10, WorkspaceID: 100, Title: "ship", Status: "notstarted", CreatedAt: now, UpdatedAt: now}
	if _, err := r.CreateTask(ctx, task); err != nil {
		t.Fatal(err)
	}
	if got := rec.took(); got != "TaskChanged 1/10/100 ship notstarted true; after TaskChanged" {
		t.Errorf("creating ran %q", got)
	}

	// A store's rows are written in the task's transaction.
	var stored model.Task
	if _, err := r.CreateTaskStoring(ctx, model.Task{ID: 2, UserID: 10, WorkspaceID: 100, Title: "two", Status: "notstarted"}, func(tx *gorm.DB, t model.Task) error {
		stored = t
		return tx.Model(&model.Task{}).Where("id = ?", t.ID).Count(new(int64)).Error
	}); err != nil || stored.ID != 2 {
		t.Fatalf("stored %+v: %v", stored, err)
	}
	rec.took()
	// A store's error creates nothing, and what the hooks queued never runs.
	if _, err := r.CreateTaskStoring(ctx, model.Task{ID: 3, UserID: 10, WorkspaceID: 100, Title: "three", Status: "notstarted"}, func(*gorm.DB, model.Task) error {
		return errHook
	}); !errors.Is(err, errHook) {
		t.Fatalf("a refusing store: %v", err)
	}
	if got := rec.took(); got != "TaskChanged 3/10/100 three notstarted true" {
		t.Errorf("a rolled back create ran %q", got)
	}
	if n := countRows(db, &model.Task{}, "id = 3"); n != 0 {
		t.Error("a refused store left its task")
	}

	task.Status = "ongoing"
	if _, err := r.UpdateTask(ctx, task, "Status"); err != nil {
		t.Fatal(err)
	}
	if got := rec.took(); got != "TaskChanged 1/10/100 ship ongoing true; after TaskChanged" {
		t.Errorf("updating ran %q", got)
	}
	// A question to the human changes its state, not its status.
	if err := r.CreateMessage(ctx, model.Message{ID: 9, TaskID: 1, UserID: 10, Sender: "agent", Metadata: []byte(`{"status":"pending"}`)}); err != nil {
		t.Fatal(err)
	}
	if got := rec.took(); got != "TaskChanged 1/10/100 ship ongoing true; after TaskChanged" {
		t.Errorf("asking ran %q", got)
	}

	// The hook refusing refuses the change.
	rec.fail = "TaskChanged"
	task.Status = "completed"
	if _, err := r.UpdateTask(ctx, task, "Status"); !errors.Is(err, errHook) {
		t.Errorf("a refused update: %v", err)
	}
	if got := rec.took(); got != "TaskChanged 1/10/100 ship completed true" {
		t.Errorf("a refused update ran %q", got)
	}

	for _, fail := range []string{"TaskDeleting", "TasksDeleted"} {
		rec.fail = fail
		if _, err := r.DeleteTask(ctx, 100, 1, 10); !errors.Is(err, errHook) {
			t.Errorf("%s refusing: %v", fail, err)
		}
		rec.took()
	}
	rec.fail = ""
	if _, err := r.DeleteTask(ctx, 100, 1, 10); err != nil {
		t.Fatal(err)
	}
	if got := rec.took(); got != "TaskDeleting [1] 10; TasksDeleted [1]; after TaskDeleting; after TasksDeleted" {
		t.Errorf("deleting ran %q", got)
	}
}

// A task moved to another workspace runs TaskMoved, by a person or by its
// fork merging into the parent, each task in the merge's transaction.
func TestTaskMovedHooks(t *testing.T) {
	rec := &hookRec{}
	db, r := hooked(t, rec)
	ctx := context.Background()
	if err := db.Create(&model.Workspace{ID: 102, UserID: 10, Name: "api-fork", ForkOfID: 100}).Error; err != nil {
		t.Fatal(err)
	}
	for _, task := range []model.Task{
		{ID: 1, UserID: 10, WorkspaceID: 100, Title: "a", Status: "notstarted"},
		{ID: 2, UserID: 10, WorkspaceID: 102, Title: "b", Status: "completed"},
		{ID: 3, UserID: 10, WorkspaceID: 102, Title: "c", Status: "rejected"},
	} {
		if _, err := r.CreateTask(ctx, task); err != nil {
			t.Fatal(err)
		}
	}
	rec.took()

	// Another column runs nothing.
	if _, err := r.UpdateTask(ctx, model.Task{ID: 1, Title: "a2"}, "Title"); err != nil || rec.took() != "" {
		t.Fatalf("a title: %v", err)
	}
	rec.fail = "TaskMoved"
	if _, err := r.UpdateTask(ctx, model.Task{ID: 1, WorkspaceID: 101}, "WorkspaceID"); !errors.Is(err, errHook) {
		t.Errorf("a refused move: %v", err)
	}
	if got := rec.took(); got != "TaskMoved 1/10/101 notstarted from 100" {
		t.Errorf("a refused move ran %q", got)
	}
	if n := countRows(db, &model.Task{}, "id = 1 AND workspace_id = 100"); n != 1 {
		t.Error("a refused move moved the task")
	}
	if _, err := r.MergeForkIntoParent(ctx, 102, 100); !errors.Is(err, errHook) {
		t.Errorf("a refused merge: %v", err)
	}
	if got := rec.took(); got != "TaskMoved 2/10/100 completed from 102" {
		t.Errorf("a refused merge ran %q", got)
	}
	rec.fail = ""
	if _, err := r.UpdateTask(ctx, model.Task{ID: 1, WorkspaceID: 101}, "WorkspaceID"); err != nil {
		t.Fatal(err)
	}
	if got := rec.took(); got != "TaskMoved 1/10/101 notstarted from 100; after TaskMoved" {
		t.Errorf("moving ran %q", got)
	}
	if moved, err := r.MergeForkIntoParent(ctx, 102, 100); err != nil || len(moved) != 2 {
		t.Fatalf("merged %v: %v", moved, err)
	}
	if got := rec.took(); !strings.HasPrefix(got, "TaskMoved 2/10/100 completed from 102; TaskMoved 3/10/100 rejected from 102; ") {
		t.Errorf("merging ran %q", got)
	}
}

// With no TaskMoved hook, a merge reads no task again; a read that fails
// fails it.
func TestForkTasksMoved(t *testing.T) {
	t.Cleanup(func() { SetHooks(nil) })
	SetHooks(nil)
	if err := forkTasksMoved(nil, []int64{1}, 2); err != nil {
		t.Error(err)
	}
	SetHooks([]addon.Hooks{(&hookRec{}).hooks()})
	db, err := gorm.Open(sqlite.Open("file:"+filepath.Join(t.TempDir(), "empty.db")), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := forkTasksMoved(db, []int64{1}, 2); err == nil {
		t.Error("read tasks with no table")
	}
}

func TestWorkspaceHooks(t *testing.T) {
	rec := &hookRec{}
	db, r := hooked(t, rec)
	ctx := context.Background()
	if _, err := r.CreateTask(ctx, model.Task{ID: 1, UserID: 10, WorkspaceID: 101, Title: "a", Status: "notstarted"}); err != nil {
		t.Fatal(err)
	}
	rec.took()

	at := time.Now()
	rec.fail = "WorkspaceArchived"
	if _, err := r.ArchiveWorkspace(ctx, model.Workspace{ID: 100, UserID: 10, Name: "api", ArchivedAt: &at}); !errors.Is(err, errHook) {
		t.Errorf("a refused archive: %v", err)
	}
	rec.fail = ""
	rec.took()
	// Unarchived, it runs nothing.
	if _, err := r.ArchiveWorkspace(ctx, model.Workspace{ID: 100, UserID: 10, Name: "api"}); err != nil || rec.took() != "" {
		t.Fatalf("unarchiving: %v", err)
	}
	if _, err := r.ArchiveWorkspace(ctx, model.Workspace{ID: 100, UserID: 10, Name: "api", ArchivedAt: &at}); err != nil {
		t.Fatal(err)
	}
	if got := rec.took(); got != "WorkspaceArchived 100 10; after WorkspaceArchived" {
		t.Errorf("archiving ran %q", got)
	}

	mustCreate(t, db, &model.SlackWorkspaceLink{WorkspaceID: 101, SlackChannelID: "C1", AccessToken: "enc"})
	rec.fail = "WorkspaceIDReset"
	if _, err := r.ResetWorkspaceID(ctx, 101, 102, 10); !errors.Is(err, errHook) {
		t.Errorf("a refused reset: %v", err)
	}
	rec.fail = ""
	rec.took()
	if _, err := r.ResetWorkspaceID(ctx, 101, 102, 10); err != nil {
		t.Fatal(err)
	}
	if got := rec.took(); got != "WorkspaceIDReset 10 101 102; after WorkspaceIDReset" {
		t.Errorf("resetting ran %q", got)
	}

	for _, fail := range []string{"WorkspaceDeleting", "TasksDeleted", "WorkspaceDeleted"} {
		rec.fail = fail
		if _, err := r.DeleteWorkspace(ctx, 102, 10); !errors.Is(err, errHook) {
			t.Errorf("%s refusing: %v", fail, err)
		}
		rec.took()
	}
	if n := countRows(db, &model.Workspace{}, "id = 102"); n != 1 {
		t.Error("a refused delete deleted the workspace")
	}
	if n := countRows(db, &model.SlackWorkspaceLink{}, "workspace_id = 102"); n != 1 {
		t.Error("a refused delete deleted the workspace's Slack link")
	}
	rec.fail = ""
	if _, err := r.DeleteWorkspace(ctx, 102, 10); err != nil {
		t.Fatal(err)
	}
	if got := rec.took(); got != "WorkspaceDeleting 102 10; TasksDeleted [1]; WorkspaceDeleted 102; after WorkspaceDeleting; after TasksDeleted; after WorkspaceDeleted" {
		t.Errorf("deleting ran %q", got)
	}
	if n := countRows(db, &model.SlackWorkspaceLink{}, "1 = 1"); n != 0 {
		t.Error("the deleted workspace's Slack link is left")
	}
}

// Deleting a Pano doc runs PanoDocDeleted in its transaction: a refusal
// refuses the delete.
func TestPanoDocDeleteHooks(t *testing.T) {
	rec := &hookRec{}
	db, r := hooked(t, rec)
	ctx := context.Background()
	expires := time.Now().Add(time.Hour)
	for _, d := range []model.PanoDoc{{ID: 7, UserID: 10, Title: "plan", ExpiresAt: expires}, {ID: 8, UserID: 10, Title: "notes", ExpiresAt: expires}} {
		if err := db.Create(&d).Error; err != nil {
			t.Fatal(err)
		}
	}
	rec.fail = "PanoDocDeleted"
	if _, err := r.DeletePanoDoc(ctx, 10, 7); !errors.Is(err, errHook) {
		t.Errorf("a refused delete: %v", err)
	}
	rec.took()
	rec.fail = ""
	if n := countRows(db, &model.PanoDoc{}, "id = 7"); n != 1 {
		t.Error("a refused delete deleted the doc")
	}
	if _, err := r.DeletePanoDoc(ctx, 10, 8); err != nil {
		t.Fatal(err)
	}
	if got := rec.took(); got != "PanoDocDeleted 8; after PanoDocDeleted" {
		t.Errorf("deleting a doc ran %q", got)
	}
	if n := countRows(db, &model.PanoDoc{}, "id = 8"); n != 0 {
		t.Error("the doc is still there")
	}
}

// A trigger into an add-on's target names no workspace: the sweep of
// triggers whose workspace is gone leaves it to the add-on, and an update
// writes its target.
func TestTriggersIntoATarget(t *testing.T) {
	db, repo := hooked(t, &hookRec{})
	ctx := context.Background()
	for _, tr := range []model.EventTrigger{
		{ID: 1, EventID: 5, UserID: 10, WorkspaceID: 999, Title: "gone"},
		{ID: 2, EventID: 5, UserID: 10, TargetKind: "box", TargetID: 7, Title: "boxed"},
		{ID: 3, EventID: 5, UserID: 10, WorkspaceID: 100, Title: "kept"},
	} {
		if _, err := repo.CreateEventTrigger(ctx, tr); err != nil {
			t.Fatal(err)
		}
	}
	if n, err := repo.SystemDeleteOrphanedEventRouting(ctx); err != nil || n != 1 {
		t.Fatalf("swept %d, %v", n, err)
	}
	var left []int64
	if err := db.Model(&model.EventTrigger{}).Order("id").Pluck("id", &left).Error; err != nil || fmt.Sprint(left) != "[2 3]" {
		t.Errorf("left %v, %v", left, err)
	}
	got, err := repo.UpdateEventTrigger(ctx, 3, 10, model.EventTrigger{TargetKind: "box", TargetID: 8, Title: "moved"}, "WorkspaceID", "TargetKind", "TargetID", "Title")
	if err != nil || got.TargetKind != "box" || got.TargetID != 8 || got.WorkspaceID != 0 {
		t.Errorf("updated %+v, %v", got, err)
	}
}

// Hooks runs every add-on's hook of each kind in turn, as they are when it
// runs, and stops at the first that fails.
func TestHooksRunsEveryAddOns(t *testing.T) {
	t.Cleanup(func() { SetHooks(nil) })
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(model.Migrated()...); err != nil {
		t.Fatal(err)
	}
	all := Hooks()
	first, second := &hookRec{}, &hookRec{}
	SetHooks([]addon.Hooks{first.hooks(), {}, second.hooks()})
	at := time.Unix(0, 0)
	if err := db.Transaction(func(tx *gorm.DB) error {
		for _, run := range []func() error{
			func() error { return all.TaskChanged(tx, addon.Task{ID: 1}) },
			func() error { return all.TaskMoved(tx, addon.Task{ID: 1}, 2) },
			func() error { return all.TaskDeleting(tx, tx.Model(&model.Task{}), 3, at) },
			func() error { return all.TasksDeleted(tx, []int64{}) },
			func() error { return all.WorkspaceArchived(tx, 4, 3, at) },
			func() error { return all.WorkspaceDeleting(tx, 4, 3, at) },
			func() error { return all.WorkspaceDeleted(tx, 4) },
			func() error { return all.WorkspaceIDReset(tx, 3, 4, 5) },
			func() error { return all.WorkspaceMoved(tx, 4, 3, 5) },
			func() error { return all.AccountIDReset(tx, 3, 1) },
			func() error { return all.PanoDocDeleted(tx, 8) },
			func() error { return all.AccountDeleting(tx, 3, "ada@example.com", at) },
			func() error { return all.AccountDeleted(tx, 3, at) },
			func() error { return all.AccountEmptied(tx, 3, at) },
		} {
			if err := run(); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if len(first.calls) != 28 || len(second.calls) != 28 {
		t.Errorf("the add-ons heard %d and %d calls, and what ran after; want 14 and 14 each", len(first.calls), len(second.calls))
	}
	first.calls, second.calls = nil, nil
	first.fail = "WorkspaceDeleted"
	if err := all.WorkspaceDeleted(db, 4); !errors.Is(err, errHook) || len(second.calls) != 0 {
		t.Errorf("a refused hook: %v; the next add-on heard %v", err, second.calls)
	}
}
