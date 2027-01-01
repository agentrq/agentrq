// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/addon/addontest"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
)

const heldFirst = impUser + 1

// newHeldEnv has a second account, which imported Monday's file already, and
// every table, so that it can be deleted.
func newHeldEnv(t *testing.T) *importEnv {
	t.Helper()
	e := newCutoffEnv(t)
	if err := e.db.AutoMigrate(model.Migrated()...); err != nil {
		t.Fatal(err)
	}
	if err := (addontest.Accounts{}).Create(e.db, addon.Account{ID: heldFirst, Email: "bob@example.com"}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.bring(context.Background(), heldFirst, 0, mondayFile()); err != nil {
		t.Fatal(err)
	}
	return e
}

// leave deletes the first account, as its person does; clear is what the
// server does some time later.
func (e *importEnv) leave(t *testing.T) {
	t.Helper()
	if err := e.c.repository.DeleteAccount(context.Background(), heldFirst, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
}

func (e *importEnv) clear(t *testing.T) {
	t.Helper()
	if _, err := e.c.repository.ClearDeletedAccount(context.Background(), heldFirst, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
}

// The same file into a second account leaves its tasks and docs out and says
// so; once the first account is deleted, the same file brings them in, into the
// workspaces of the first time, and nothing twice.
func TestImportAccountData_TheSameTasksInASecondAccount(t *testing.T) {
	e, ctx := newHeldEnv(t), context.Background()
	const what = "Left out, as they are in another account on this server: 2 tasks and 1 Pano doc. "
	n, err := e.bring(ctx, impUser, 0, mondayFile())
	if err != nil || n.Tasks != 0 || n.PanoDocs != 0 || n.Workspaces != 1 || n.Memories != 1 || n.Presets != 1 || len(n.Skipped) != 0 {
		t.Fatalf("the first time brought in %+v, %v", n, err)
	}
	if got := n.HeldBack(); got != what+"To have them here, delete that account first, if it is yours. Then import this file again: it brings in what is missing." {
		t.Errorf("says %q", got)
	}
	// Nothing changed: refused, with why, and the way out stays open.
	_, err = e.bring(ctx, impUser, 0, mondayFile())
	if p := refusal(t, err); len(p) != 2 || p[0] != "nothing in it can be imported" || !strings.HasPrefix(p[1], what) {
		t.Errorf("again at once: %q", p)
	}
	e.leave(t)
	_, err = e.bring(ctx, impUser, 0, mondayFile())
	if p := refusal(t, err); len(p) != 2 || p[1] != what+"Such an account is being deleted right now: import this file again in a few minutes, and it brings in what is missing." {
		t.Errorf("while it is being deleted: %q", p)
	}
	e.clear(t)
	n, err = e.bring(ctx, impUser, 0, mondayFile())
	if err != nil || n.Tasks != 2 || n.Messages != 1 || n.PanoDocs != 1 || n.Workspaces+n.Memories+n.Presets != 0 || n.HeldBack() != "" {
		t.Fatalf("the second time brought in %+v, %v", n, err)
	}
	var site model.Workspace
	if err := e.db.Where("user_id = ? AND name = ?", impUser, "Site").Take(&site).Error; err != nil {
		t.Fatal(err)
	}
	if got := count(t, e, &model.Task{}, "user_id = ? AND workspace_id = ?", impUser, site.ID); got != 2 {
		t.Errorf("%d tasks are in the site", got)
	}
	// Now it has all, and the file is an old one again.
	_, err = e.bring(ctx, impUser, 0, mondayFile())
	if p := refusal(t, err); len(p) != 1 || !strings.Contains(p[0], "no later than the file you imported last") {
		t.Errorf("a third time: %q", p)
	}
}

// A later file brings in what was missing too, and an older one with nothing
// that is missing stays refused.
func TestImportAccountData_ALaterFileBringsInWhatWasMissing(t *testing.T) {
	e, ctx := newHeldEnv(t), context.Background()
	if _, err := e.bring(ctx, impUser, 0, mondayFile()); err != nil {
		t.Fatal(err)
	}
	e.leave(t)
	e.clear(t)
	older := mondayFile()
	older.ExportedAt, older.Tasks, older.PanoDocs = mon10.Add(-time.Minute), nil, nil
	if _, err := e.check(ctx, impUser, older); err == nil {
		t.Error("an older file was taken")
	}
	n, err := e.bring(ctx, impUser, 0, tuesdayFile())
	if err != nil || n.Tasks != 5 || n.PanoDocs != 2 || n.Workspaces != 2 {
		t.Errorf("brought in %+v, %v", n, err)
	}
}

// What came in and the person deleted stays out, also when the same file is
// taken again for what another account had.
func TestImportAccountData_ADeletedTaskStaysOutOfASecondTime(t *testing.T) {
	e, ctx := newHeldEnv(t), context.Background()
	f := mondayFile()
	mine := mfID(mon09, 9)
	f.Tasks = append(f.Tasks, cutoffTask(mine, monSite, 0, "Mine", mon09))
	doc := f.PanoDocs[0]
	doc.ID = mfID(mon09, 10)
	f.PanoDocs = append(f.PanoDocs, doc)
	if n, err := e.bring(ctx, impUser, 0, f); err != nil || n.Tasks != 1 || n.HeldTasks != 2 {
		t.Fatalf("brought in %+v, %v", n, err)
	}
	e.db.Where("id = ?", mine).Delete(&model.Task{})
	e.db.Where("id = ?", doc.ID).Delete(&model.PanoDoc{})
	e.leave(t)
	e.clear(t)
	if n, err := e.bring(ctx, impUser, 0, f); err != nil || n.Tasks != 2 || n.PanoDocs != 1 || count(t, e, &model.Task{}, "id = ?", mine)+count(t, e, &model.PanoDoc{}, "id = ?", doc.ID) != 0 {
		t.Errorf("brought in %+v, %v", n, err)
	}
}

// A task under one that another account has waits with it, and the site of the
// first time, deleted since, takes none.
func TestImportAccountData_UnderATaskOfAnotherAccount(t *testing.T) {
	e, ctx := newHeldEnv(t), context.Background()
	e.db.Where("id = ?", monPart).Delete(&model.Task{})
	n, err := e.bring(ctx, impUser, 0, mondayFile())
	if err != nil || n.Tasks != 0 || n.HeldTasks != 2 {
		t.Fatalf("brought in %+v, %v", n, err)
	}
	e.leave(t)
	e.clear(t)
	if n, err := e.check(ctx, impUser, mondayFile()); err != nil || n.Tasks != 2 {
		t.Errorf("would bring in %+v, %v", n, err)
	}
	e.db.Where("user_id = ? AND name = ?", impUser, "Site").Delete(&model.Workspace{})
	n, err = e.check(ctx, impUser, mondayFile())
	if err != nil || n.Tasks != 0 || n.PanoDocs != 1 || !slices.ContainsFunc(n.Skipped, func(s string) bool { return strings.HasPrefix(s, `task "Fix" is left out: workspace "Site"`) }) {
		t.Errorf("with no site: %+v, %v", n, err)
	}
}

// The second time, a task still starts the event it did, made the first time,
// and no trigger comes in twice.
func TestImportAccountData_ASecondTimeWithEvents(t *testing.T) {
	e, ctx := newHeldEnv(t), context.Background()
	f := mondayFile()
	f.HasEvents = true
	deployed := mfID(mon08, 30)
	f.Events = []entity.AccountExportEvent{{ID: deployed, Name: "deployed"}}
	f.Triggers = []entity.AccountExportTrigger{{ID: mfID(mon08, 31), AccountExportWork: entity.AccountExportWork{EventID: deployed, WorkspaceID: monSite, Title: "Test it", Assignee: "agent"}}}
	f.Tasks[0].Status, f.Tasks[0].EventID = "blocked", deployed
	if n, err := e.bring(ctx, impUser, 0, f); err != nil || n.Events != 1 || n.Triggers != 1 {
		t.Fatalf("brought in %+v, %v", n, err)
	}
	e.leave(t)
	e.clear(t)
	if n, err := e.bring(ctx, impUser, 0, f); err != nil || n.Tasks != 2 || n.Events+n.Triggers != 0 {
		t.Fatalf("the second time brought in %+v, %v", n, err)
	}
	var here model.Event
	var fix model.Task
	if err := e.db.Where("user_id = ?", impUser).Take(&here).Error; err != nil {
		t.Fatal(err)
	}
	if err := e.db.Where("id = ?", monFix).Take(&fix).Error; err != nil || fix.EventID != here.ID {
		t.Errorf("Fix starts %d, want %d, %v", fix.EventID, here.ID, err)
	}
	if n := count(t, e, &model.EventTrigger{}, "user_id = ?", impUser); n != 1 {
		t.Errorf("%d triggers", n)
	}
}

// Taken again, a file brings in what is missing and nothing else, whatever
// changed here since: a setting, a memory saved while it was exported and
// deleted here, and a task moved to another workspace.
func TestImportAccountData_ASecondTimeTakesOnlyWhatIsMissing(t *testing.T) {
	e, ctx := newHeldEnv(t), context.Background()
	f := mondayFile()
	mine := mfID(mon09, 9)
	f.Tasks = append(f.Tasks, cutoffTask(mine, monSite, 0, "Mine", mon09))
	f.Settings = entity.AccountSettings{entity.SettingsDisplay: {entity.SettingTimeFormat: entity.TimeFormat24h}}
	f.Memories = append(f.Memories, entity.AccountExportMemory{WorkspaceID: monSite, Name: "during.md", Content: "d", UpdatedAt: mon10.Add(time.Second)})
	f.Presets = append(f.Presets, entity.AccountExportPreset{WorkspaceID: monSite, Name: "during", Body: "d", CreatedAt: mon10.Add(time.Second)})
	if _, err := e.bring(ctx, impUser, 0, f); err != nil {
		t.Fatal(err)
	}
	var before model.AccountImport
	e.db.Where("user_id = ?", impUser).Take(&before)
	other := model.Workspace{ID: 556, UserID: impUser, Name: "Elsewhere"}
	for _, err := range []error{
		e.db.Create(&other).Error,
		e.db.Model(&model.Task{}).Where("id = ?", mine).Update("workspace_id", other.ID).Error,
		e.db.Model(&model.AccountSetting{}).Where("user_id = ?", impUser).Update("value", `{"timeFormat":"12h"}`).Error,
		e.db.Where("name IN ?", []string{"during.md"}).Delete(&model.Memory{}).Error,
		e.db.Model(&model.Preset{}).Where("name = ?", "during").Update("body", "changed").Error,
	} {
		if err != nil {
			t.Fatal(err)
		}
	}
	e.leave(t)
	e.clear(t)
	n, err := e.bring(ctx, impUser, 0, f)
	if err != nil || n.Tasks != 2 || n.PanoDocs != 1 || n.Workspaces+n.Memories+n.Presets+n.Settings+n.Skills != 0 || len(n.Skipped) != 0 {
		t.Fatalf("brought in %+v, %v", n, err)
	}
	if got := count(t, e, &model.Task{}, "user_id = ? AND workspace_id = ?", impUser, other.ID); got != 1 {
		t.Errorf("%d tasks are in the other workspace", got)
	}
	// When an older file came in is what tells a task changed here since.
	var after model.AccountImport
	e.db.Where("user_id = ?", impUser).Take(&after)
	if after.Sections != before.Sections || !after.ExportedAt.Equal(before.ExportedAt) {
		t.Errorf("the cutoffs moved from %v %s to %v %s", before.ExportedAt, before.Sections, after.ExportedAt, after.Sections)
	}
}

// What is missing stays so past a file that says nothing of it, such as another
// server's, and the first file still brings it in.
func TestImportAccountData_AFileInBetweenForgetsNothing(t *testing.T) {
	e, ctx := newHeldEnv(t), context.Background()
	if _, err := e.bring(ctx, impUser, 0, mondayFile()); err != nil {
		t.Fatal(err)
	}
	between := &entity.AccountExport{Version: entity.AccountExportVersion, ExportedAt: tue10,
		Workspaces: []entity.AccountExportWorkspace{{ID: tueSite2, Name: "Site 2", CreatedAt: mon12}},
		Tasks:      []entity.AccountExportTask{cutoffTask(tueOther, tueSite2, 0, "Other", mon12)}}
	if n, err := e.bring(ctx, impUser, 0, between); err != nil || n.Tasks != 1 {
		t.Fatalf("in between: %+v, %v", n, err)
	}
	e.leave(t)
	e.clear(t)
	if n, err := e.bring(ctx, impUser, 0, mondayFile()); err != nil || n.Tasks != 2 || n.PanoDocs != 1 || n.Workspaces != 0 {
		t.Fatalf("the first again: %+v, %v", n, err)
	}
	var last model.AccountImport
	e.db.Where("user_id = ?", impUser).Take(&last)
	if !last.ExportedAt.Equal(tue10) || last.Held != "{}" {
		t.Errorf("the last import is of %v, with %s missing", last.ExportedAt, last.Held)
	}
}

// A task this account had and deleted is not missing, though another account
// has it now.
func TestImportAccountData_ATaskDeletedHereAndTakenThere(t *testing.T) {
	e, ctx := newHeldEnv(t), context.Background()
	mine := mfID(mon09, 9)
	f := mondayFile()
	f.Tasks, f.PanoDocs = []entity.AccountExportTask{cutoffTask(mine, monSite, 0, "Mine", mon09)}, nil
	if _, err := e.bring(ctx, impUser, 0, f); err != nil {
		t.Fatal(err)
	}
	e.db.Model(&model.Task{}).Where("id = ?", mine).Update("user_id", heldFirst)
	f.ExportedAt = tue10
	f.Presets = append(f.Presets, entity.AccountExportPreset{Name: "new", Body: "b", CreatedAt: mon12})
	if n, err := e.bring(ctx, impUser, 0, f); err != nil || n.HeldTasks != 0 || n.Presets != 1 {
		t.Errorf("brought in %+v, %v", n, err)
	}
}

// The workspace of the first time may get another id, or be a fork that is
// merged, before the file is taken again.
func TestImportAccountData_IntoAWorkspaceThatMoved(t *testing.T) {
	e, ctx := newHeldEnv(t), context.Background()
	f := mondayFile()
	fork, inFork := mfID(mon08, 40), mfID(mon09, 41)
	f.Workspaces = append(f.Workspaces, entity.AccountExportWorkspace{ID: fork, Name: "Fork", ForkOfID: monSite, CreatedAt: mon08})
	f.Tasks = append(f.Tasks, cutoffTask(inFork, fork, 0, "In the fork", mon09))
	if err := e.db.Create(&model.Task{ID: inFork, UserID: heldFirst, Title: "theirs"}).Error; err != nil {
		t.Fatal(err)
	}
	if n, err := e.bring(ctx, impUser, 0, f); err != nil || n.HeldTasks != 3 {
		t.Fatalf("brought in %+v, %v", n, err)
	}
	var site, forked model.Workspace
	e.db.Where("user_id = ? AND name = ?", impUser, "Site").Take(&site)
	e.db.Where("user_id = ? AND name = ?", impUser, "Fork").Take(&forked)
	const reset = 700
	if _, err := e.c.repository.ResetWorkspaceID(ctx, site.ID, reset, impUser); err != nil {
		t.Fatal(err)
	}
	if _, err := e.c.repository.MergeForkIntoParent(ctx, forked.ID, reset); err != nil {
		t.Fatal(err)
	}
	e.leave(t)
	e.clear(t)
	if n, err := e.bring(ctx, impUser, 0, f); err != nil || n.Tasks != 3 {
		t.Fatalf("the second time brought in %+v, %v", n, err)
	}
	if got := count(t, e, &model.Task{}, "user_id = ? AND workspace_id = ?", impUser, reset); got != 3 {
		t.Errorf("%d tasks are in the workspace", got)
	}
}

// What is missing comes from the latest file that has it: an older one would
// bring it in as it was, for good.
func TestImportAccountData_WhatIsMissingComesFromTheLatestFile(t *testing.T) {
	e, ctx := newHeldEnv(t), context.Background()
	for _, f := range []*entity.AccountExport{mondayFile(), tuesdayFile()} {
		if n, err := e.bring(ctx, impUser, 0, f); err != nil || n.HeldTasks != 2 && f.ExportedAt.Equal(mon10) {
			t.Fatalf("brought in %+v, %v", n, err)
		}
	}
	e.leave(t)
	e.clear(t)
	_, err := e.bring(ctx, impUser, 0, mondayFile())
	if p := refusal(t, err); len(p) != 1 || p[0] != "the file exported at "+stamp(tue10)+" has what is missing here as it was later: import that one again" {
		t.Errorf("the older file: %q", p)
	}
	n, err := e.bring(ctx, impUser, 0, tuesdayFile())
	if err != nil || n.Tasks != 3 || n.Messages != 2 {
		t.Errorf("the latest file brought in %+v, %v", n, err)
	}
}

// Nobody is told to delete an account for a task that would not come in then.
func TestImportAccountData_WhatWouldNotComeInIsNotHeld(t *testing.T) {
	e, ctx := newCutoffEnv(t), context.Background()
	f := mondayFile()
	f.Tasks = nil
	if _, err := e.bring(ctx, impUser, 0, f); err != nil {
		t.Fatal(err)
	}
	theirs, under := mfID(mon12, 50), mfID(mon12, 51)
	for _, id := range []int64{theirs, under} {
		if err := e.db.Create(&model.Task{ID: id, UserID: heldFirst, Title: "theirs"}).Error; err != nil {
			t.Fatal(err)
		}
	}
	f = tuesdayFile()
	// Site is from before, and no task here tells which it is; Fix is gone.
	f.Tasks = []entity.AccountExportTask{cutoffTask(theirs, monSite, 0, "Theirs", mon12), cutoffTask(monFix, tueSite2, 0, "Fix", mon09), cutoffTask(under, tueSite2, monFix, "Under", mon12)}
	n, err := e.check(ctx, impUser, f)
	if err != nil || n.HeldTasks != 0 || !slices.ContainsFunc(n.Skipped, func(s string) bool { return strings.HasPrefix(s, `task "Theirs" is left out: workspace "Site"`) }) ||
		!slices.Contains(n.Skipped, `task "Under" is left out: its parent task is not in your account`) {
		t.Errorf("would bring in %+v, %v", n, err)
	}
}

// While something is missing, what is new in a workspace still goes where its
// tasks are now.
func TestImportAccountData_ALaterFileFollowsMovedTasks(t *testing.T) {
	e, ctx := newHeldEnv(t), context.Background()
	mine, run := mfID(mon09, 9), mfID(mon12, 60)
	f := mondayFile()
	f.Tasks = append(f.Tasks, cutoffTask(mine, monSite, 0, "Mine", mon09))
	if _, err := e.bring(ctx, impUser, 0, f); err != nil {
		t.Fatal(err)
	}
	other := model.Workspace{ID: 556, UserID: impUser, Name: "Elsewhere"}
	if err := e.db.Create(&other).Error; err != nil {
		t.Fatal(err)
	}
	e.db.Model(&model.Task{}).Where("id = ?", mine).Update("workspace_id", other.ID)
	f.ExportedAt = tue10
	f.Tasks = append(f.Tasks, cutoffTask(run, monSite, mine, "Run", mon12))
	if n, err := e.bring(ctx, impUser, 0, f); err != nil || n.Tasks != 1 || count(t, e, &model.Task{}, "id = ? AND workspace_id = ?", run, other.ID) != 1 {
		t.Fatalf("brought in %+v, %v", n, err)
	}
	// And what was missing still goes to its own.
	e.leave(t)
	e.clear(t)
	if n, err := e.bring(ctx, impUser, 0, f); err != nil || n.Tasks != 2 || count(t, e, &model.Task{}, "workspace_id = ?", other.ID) != 2 {
		t.Errorf("then brought in %+v, %v", n, err)
	}
}
