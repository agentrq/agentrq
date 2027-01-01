// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mustafaturan/monoflake"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
)

// A task that only waited waits on in its new account, and must not start by
// itself: not once it came in, and not when what it waited on is done.
// Deleting an account takes its tasks' links along, and nobody else's.
func TestImportAccountData_ATaskThatWaitedDoesNotStart(t *testing.T) {
	noExportCap(t)
	e, ctx := newHeldEnv(t), context.Background()
	r := e.c.repository
	var site model.Workspace
	if err := e.db.Where("user_id = ?", heldFirst).Take(&site).Error; err != nil {
		t.Fatal(err)
	}
	first, second, third := mfID(mon09, 70), mfID(mon09, 71), mfID(mon09, 72)
	wait := func(user, workspace, task int64, on ...int64) {
		t.Helper()
		if err := r.ChangeTaskBlockers(ctx, model.Task{ID: task, UserID: user, WorkspaceID: workspace}, on, nil, 10); err != nil {
			t.Fatal(err)
		}
	}
	for id, status := range map[int64]string{first: "ongoing", second: "notstarted", third: "notstarted"} {
		if err := e.db.Create(&model.Task{ID: id, UserID: heldFirst, WorkspaceID: site.ID, Title: status, Status: status, Assignee: "agent", CreatedBy: "human", CreatedAt: mon09, UpdatedAt: mon09}).Error; err != nil {
			t.Fatal(err)
		}
	}
	wait(heldFirst, site.ID, second, first)
	wait(heldFirst, site.ID, third, second, monFix)
	// A link of the other account, which stays.
	other := model.Workspace{ID: 557, UserID: impUser, Name: "Other"}
	for _, row := range []any{&other, &model.Task{ID: 1, UserID: impUser, WorkspaceID: other.ID, Status: "blocked"}, &model.Task{ID: 2, UserID: impUser, WorkspaceID: other.ID, Status: "blocked"}} {
		if err := e.db.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	wait(impUser, other.ID, 1, 2)

	exported, err := exportWhole(New(Params{Repository: r, IDGen: &seqIDGen{n: 95000}}), entity.ExportAccountDataRequest{UserID: monoflake.ID(heldFirst).String(), PersonID: monoflake.ID(heldFirst).String()})
	if err != nil {
		t.Fatal(err)
	}
	// Its tasks as exported, in a workspace with an id that a server makes.
	f := mondayFile()
	f.ExportedAt, f.Tasks, f.TaskBlockers = exported.ExportedAt, exported.Tasks, exported.TaskBlockers
	for i := range f.Tasks {
		f.Tasks[i].WorkspaceID = monSite
	}
	e.leave(t)
	e.clear(t)
	if mine, all := count(t, e, &model.TaskBlocker{}, "task_id = 1 AND blocker_id = 2"), count(t, e, &model.TaskBlocker{}, "1 = 1"); mine != 1 || all != 1 {
		t.Fatalf("%d links are left, %d of them the other account's", all, mine)
	}

	if _, err := e.bring(ctx, impUser, 0, f); err != nil {
		t.Fatal(err)
	}
	var in []model.Task
	if err := e.db.Where("id IN ?", []int64{first, second, third}).Find(&in).Error; err != nil || len(in) != 3 {
		t.Fatalf("%d tasks came in, %v", len(in), err)
	}
	nothingStarts := func(when string) {
		t.Helper()
		for _, task := range in {
			if next, err := r.GetNextTask(ctx, task.WorkspaceID, impUser, []int64{0}); !errors.Is(err, base.ErrNotFound) {
				t.Errorf("%s: an agent would start %q, %v", when, next.Title, err)
			}
		}
	}
	for _, task := range in {
		if task.UserID != impUser || task.Status != "blocked" {
			t.Errorf("%q came in as %s of %d", task.Title, task.Status, task.UserID)
		}
	}
	if n := count(t, e, &model.TaskBlocker{}, "1 = 1"); n != 4 {
		t.Errorf("%d links after the import", n)
	}
	nothingStarts("after the import")
	e.db.Model(&model.Task{}).Where("id = ?", first).Update("status", "completed")
	nothingStarts("once what it waited on is done")

	// The account goes, and its links with it.
	if err := r.DeleteAccount(ctx, impUser, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	if _, err := r.ClearDeletedAccount(ctx, impUser, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	if n := count(t, e, &model.TaskBlocker{}, "1 = 1") + count(t, e, &model.Task{}, "1 = 1"); n != 0 {
		t.Errorf("%d tasks and links are left", n)
	}
}

// A file turns nothing on that an agent may do unasked, and the person is told
// which workspaces had it, in the last lines; a fork has its parent's.
func TestImportAccountData_NamesTheWorkspacesThatAllowedMore(t *testing.T) {
	e, ctx := newCutoffEnv(t), context.Background()
	f := mondayFile()
	for i := range f.Workspaces {
		f.Workspaces[i].AllowAllCommands, f.Workspaces[i].AllowedTools = f.Workspaces[i].ID == monSite, true
	}
	f.Workspaces = append(f.Workspaces, entity.AccountExportWorkspace{ID: mfID(mon08, 81), Name: "Fork", ForkOfID: monSite, CreatedAt: mon08, AllowAllCommands: true, AllowedTools: true})
	n, err := e.bring(ctx, impUser, 0, f)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		`Allow all commands is off here, and was on there, in workspaces: "Site". Turn it on where you want it`,
		`No tools are allowed here, and some were there, in workspaces: "supervisor", "Site". Allow them where you want them`,
	}
	if !slices.Equal(n.Skipped, want) {
		t.Errorf("left out %q", n.Skipped)
	}
	if on := count(t, e, &model.Workspace{}, "user_id = ? AND name <> 'supervisor' AND (allow_all_commands = ? OR LENGTH(auto_allowed_tools) > 4)", impUser, true); on != 0 {
		t.Errorf("%d workspaces allow something", on)
	}

	// Nothing new says only that; and what was turned on here is no more named.
	same := *f
	same.ExportedAt = mon12
	_, err = e.bring(ctx, impUser, 0, &same)
	if p := refusal(t, err); len(p) != 1 || p[0] != "nothing in it is newer than the file you imported last" {
		t.Errorf("a file with nothing new: %q", p)
	}
	if err := e.db.Model(&model.Workspace{}).Where("user_id = ? AND name = ?", impUser, "Site").Updates(map[string]any{"allow_all_commands": true, "name": "My site"}).Error; err != nil {
		t.Fatal(err)
	}
	later := tuesdayFile()
	for i := range later.Workspaces {
		if later.Workspaces[i].ID == monSite {
			later.Workspaces[i].AllowAllCommands, later.Workspaces[i].AllowedTools = true, true
		}
	}
	n, err = e.bring(ctx, impUser, 0, later)
	if err != nil || len(n.Skipped) == 0 || n.Skipped[len(n.Skipped)-1] != `No tools are allowed here, and some were there, in workspaces: "My site". Allow them where you want them` ||
		slices.ContainsFunc(n.Skipped, func(s string) bool { return strings.HasPrefix(s, "Allow all commands") }) {
		t.Errorf("a later file says %q, %v", n.Skipped, err)
	}
}

func TestCheckAccountImport_SaysWhenAFileIsFromBeforeLinks(t *testing.T) {
	e, ctx := newCutoffEnv(t), context.Background()
	f := mondayFile()
	if n, err := e.check(ctx, impUser, f); err != nil || !n.Unlinked {
		t.Errorf("a file without: %v, %v", n.Unlinked, err)
	}
	f.HasLinks = true
	if n, err := e.check(ctx, impUser, f); err != nil || n.Unlinked {
		t.Errorf("a file with: %v, %v", n.Unlinked, err)
	}
	f.HasLinks, f.PanoDocs, f.Tasks = false, nil, nil
	if n, err := e.check(ctx, impUser, f); err != nil || n.Unlinked {
		t.Errorf("a file of no tasks and docs: %v, %v", n.Unlinked, err)
	}
}

// A setting changed here after an import stays, and refuses no later file.
func TestImportAccountData_ASettingChangedSinceStays(t *testing.T) {
	e, ctx := newCutoffEnv(t), context.Background()
	with := func(f *entity.AccountExport, format string) *entity.AccountExport {
		f.Settings = entity.AccountSettings{entity.SettingsDisplay: {entity.SettingTimeFormat: format}}
		return f
	}
	stored := func(want string) {
		t.Helper()
		var s model.AccountSetting
		if err := e.db.Where("user_id = ? AND name = ?", impUser, entity.SettingsDisplay).Take(&s).Error; err != nil || s.Value != want {
			t.Errorf("stored %q, %v; want %q", s.Value, err, want)
		}
	}
	if n, err := e.bring(ctx, impUser, 0, with(mondayFile(), entity.TimeFormat24h)); err != nil || n.Settings != 1 {
		t.Fatalf("the first import brought %+v, %v", n, err)
	}
	stored(`{"timeFormat":"24h"}`)
	if err := e.db.Model(&model.AccountSetting{}).Where("user_id = ?", impUser).Update("value", `{"timeFormat":"12h"}`).Error; err != nil {
		t.Fatal(err)
	}
	n, err := e.bring(ctx, impUser, 0, with(tuesdayFile(), entity.TimeFormat24h))
	if err != nil || n.Tasks == 0 || n.Settings != 0 || !slices.Contains(n.Skipped, `your setting timeFormat stays "12h", not the file's "24h"`) {
		t.Errorf("a later import brought %+v, %v", n, err)
	}
	stored(`{"timeFormat":"12h"}`)
}
