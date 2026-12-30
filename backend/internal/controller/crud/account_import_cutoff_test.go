// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/golang/mock/gomock"
)

// Monday's file is exported at 10:00 and imported; Tuesday's has all of it
// and more. Times are UTC.
var (
	mon08 = time.Date(2026, 12, 7, 8, 0, 0, 0, time.UTC)
	mon09 = mon08.Add(time.Hour)
	mon10 = mon08.Add(2 * time.Hour)
	mon12 = mon08.Add(4 * time.Hour)
	tue10 = mon10.Add(24 * time.Hour)
)

// Monday's records, by their ids.
var (
	monSite    = mfID(mon08, 1)
	monSup     = mfID(mon08, 2)
	monFix     = mfID(mon09, 1)
	monPart    = mfID(mon09, 2)
	monDoc     = mfID(mon09, 3)
	monAtTen   = mfID(mon10, 1)
	tueNew     = mfID(mon12, 1)
	tueSub     = mfID(mon12, 2)
	tueSite2   = mfID(mon12, 3)
	tueOther   = mfID(mon12, 4)
	tueFork    = mfID(mon12, 5)
	tueDoc     = mfID(mon12, 6)
	tueOnly    = mfID(mon12, 7)
	tueAnother = mfID(mon12, 8)
)

func cutoffTask(id, ws, parent int64, title string, at time.Time, msgs ...string) entity.AccountExportTask {
	t := entity.AccountExportTask{ID: id, WorkspaceID: ws, ParentID: parent, Title: title, Status: "completed", CreatedBy: "human", Assignee: "agent", CreatedAt: at, UpdatedAt: at}
	for i, m := range msgs {
		t.Messages = append(t.Messages, entity.AccountExportMessage{Sender: "human", Text: m, CreatedAt: at.Add(time.Duration(i) * time.Second)})
	}
	return t
}

// mondayFile is Monday's export: the supervisor and a site, a task with a
// subtask, a doc, a memory and a preset.
func mondayFile() *entity.AccountExport {
	return &entity.AccountExport{
		Version: entity.AccountExportVersion, ExportedAt: mon10,
		Workspaces: []entity.AccountExportWorkspace{
			{ID: monSup, Name: "supervisor", CreatedAt: mon08},
			{ID: monSite, Name: "Site", CreatedAt: mon08},
		},
		Tasks: []entity.AccountExportTask{
			cutoffTask(monFix, monSite, 0, "Fix", mon09, "go"),
			cutoffTask(monPart, monSite, monFix, "Part", mon09),
		},
		PanoDocs: []entity.AccountExportPanoDoc{{ID: monDoc, Title: "Plan", Markdown: "# plan", CreatedAt: mon09, UpdatedAt: mon09}},
		Memories: []entity.AccountExportMemory{{WorkspaceID: monSite, Name: "memory.md", Content: "# site", UpdatedAt: mon09}},
		Presets:  []entity.AccountExportPreset{{WorkspaceID: monSite, Name: "ship", Body: "Ship", CreatedAt: mon09}},
	}
}

// tuesdayFile has all of Monday's, Fix with a message more, and what was made
// after Monday's export: a task and a subtask of Fix in the site, a second
// site with a task, a fork of the site, a doc, a memory and a preset.
func tuesdayFile() *entity.AccountExport {
	f := mondayFile()
	f.ExportedAt = tue10
	f.Tasks[0].Messages = append(f.Tasks[0].Messages, entity.AccountExportMessage{Sender: "agent", Text: "later", CreatedAt: mon12})
	f.Workspaces = append(f.Workspaces,
		entity.AccountExportWorkspace{ID: tueSite2, Name: "Site 2", CreatedAt: mon12},
		entity.AccountExportWorkspace{ID: tueFork, Name: "Site (fork)", ForkOfID: monSite, CreatedAt: mon12},
	)
	f.Tasks = append(f.Tasks,
		cutoffTask(monAtTen, monSite, 0, "At ten", mon10),
		cutoffTask(tueNew, monSite, 0, "New", mon12, "one", "two"),
		cutoffTask(tueSub, monSite, monFix, "Sub", mon12),
		cutoffTask(tueOther, tueSite2, 0, "Other", mon12),
	)
	f.PanoDocs = append(f.PanoDocs, entity.AccountExportPanoDoc{ID: tueDoc, Title: "Later", Markdown: "# later", CreatedAt: mon12, UpdatedAt: mon12})
	f.Memories = append(f.Memories, entity.AccountExportMemory{WorkspaceID: monSite, Name: "later.md", Content: "l", UpdatedAt: mon12})
	f.Presets = append(f.Presets, entity.AccountExportPreset{WorkspaceID: monSite, Name: "land", Body: "Land", CreatedAt: mon12})
	return f
}

func newCutoffEnv(t *testing.T) *importEnv {
	t.Helper()
	e := newImportEnv(t, true, "")
	e.image.EXPECT().ResizeBase64(gomock.Any(), 32, 32).Return("", nil).AnyTimes()
	return e
}

func count(t *testing.T, e *importEnv, m any, where string, args ...any) int64 {
	t.Helper()
	var n int64
	if err := e.db.Model(m).Where(where, args...).Count(&n).Error; err != nil {
		t.Fatal(err)
	}
	return n
}

func refusal(t *testing.T, err error) []string {
	t.Helper()
	var refused *entity.AccountImportRefused
	if !errors.As(err, &refused) {
		t.Fatalf("got %v, want a refusal", err)
	}
	return refused.Problems
}

func TestImportAccountData_EachRecordComesInOnce(t *testing.T) {
	e := newCutoffEnv(t)
	ctx := context.Background()
	monday := mondayFile()
	monday.ExportedAt = mon10.Add(123456 * time.Nanosecond)
	n, err := e.bring(ctx, impUser, 1, monday)
	if err != nil || n.Tasks != 2 || n.Workspaces != 1 || n.Unchanged != 0 {
		t.Fatalf("Monday imported %+v, %v", n, err)
	}
	var last model.AccountImport
	e.db.Where("user_id = ?", impUser).Take(&last)
	if !last.ExportedAt.Equal(mon10) || last.JobID != 1 {
		t.Errorf("last import %+v, want Monday's export time to the millisecond and its job", last)
	}

	// The same run again finds it done, and writes nothing.
	again, err := e.bring(ctx, impUser, 1, mondayFile())
	if err != nil || !reflect.DeepEqual(again, n) || count(t, e, &model.Task{}, "user_id = ?", impUser) != 2 {
		t.Errorf("the retry answered %+v, %v, want Monday's %+v and nothing written", again, err, n)
	}
	// Another run of the same file is refused whole.
	_, err = e.bring(ctx, impUser, 2, mondayFile())
	if p := refusal(t, err); len(p) != 1 || !strings.Contains(p[0], "no later than the file you imported last") {
		t.Errorf("Monday's file again: %q", p)
	}
	if _, err := e.check(ctx, impUser, mondayFile()); err == nil {
		t.Error("the check took Monday's file again")
	}

	var site model.Workspace
	e.db.Where("user_id = ? AND name = ?", impUser, "Site").Take(&site)
	n, err = e.bring(ctx, impUser, 3, tuesdayFile())
	if err != nil {
		t.Fatalf("Tuesday: %v", err)
	}
	// Monday's site, tasks, doc, memory and preset, and the task at ten,
	// are left as they are; its supervisor merges, as every file's does.
	want := entity.AccountImported{Workspaces: 2, Tasks: 3, Messages: 2, Memories: 1, Presets: 1, PanoDocs: 1, Unchanged: 7}
	if !reflect.DeepEqual(n, want) {
		t.Errorf("Tuesday imported %+v, want %+v", n, want)
	}
	tasks := map[int64]model.Task{}
	var rows []model.Task
	e.db.Where("user_id = ?", impUser).Find(&rows)
	for _, r := range rows {
		tasks[r.ID] = r
	}
	switch {
	case tasks[tueNew].WorkspaceID != site.ID || tasks[tueNew].Title != "New":
		t.Errorf("New %+v, want it in Monday's site, its id kept", tasks[tueNew])
	case tasks[tueSub].ParentID != monFix || tasks[tueSub].WorkspaceID != site.ID:
		t.Errorf("Sub %+v, want it under Fix", tasks[tueSub])
	case tasks[tueOther].WorkspaceID == site.ID || tasks[tueOther].WorkspaceID == 0:
		t.Errorf("Other %+v, want it in the new site", tasks[tueOther])
	case tasks[monAtTen].ID != 0:
		t.Error("the task made at Monday's export time came in")
	}
	if got := count(t, e, &model.Message{}, "task_id = ?", monFix); got != 1 {
		t.Errorf("Fix has %d messages, want Monday's one: its conversation came in with it", got)
	}
	var msgs []model.Message
	e.db.Where("task_id = ?", tueNew).Find(&msgs)
	if len(msgs) != 2 || msgs[0].ID == msgs[1].ID || msgs[0].ID > 1000000 {
		t.Errorf("New's messages %+v, want two with this server's ids", msgs)
	}
	var fork model.Workspace
	e.db.Where("user_id = ? AND name = ?", impUser, "Site (fork)").Take(&fork)
	if fork.ForkOfID != site.ID {
		t.Errorf("fork %+v, want a fork of Monday's site", fork)
	}
	if count(t, e, &model.PanoDoc{}, "id = ?", tueDoc) != 1 || count(t, e, &model.Memory{}, "workspace_id = ? AND name = ?", site.ID, "later.md") != 1 ||
		count(t, e, &model.Preset{}, "workspace_id = ? AND name = ?", site.ID, "land") != 1 {
		t.Error("Tuesday's doc, memory or preset is missing")
	}
	e.db.Where("user_id = ?", impUser).Take(&last)
	if !last.ExportedAt.Equal(tue10) || last.JobID != 3 {
		t.Errorf("last import %+v, want Tuesday's", last)
	}
}

// A task the account deleted stays out: it came in once.
func TestImportAccountData_ADeletedTaskStaysOut(t *testing.T) {
	e := newCutoffEnv(t)
	ctx := context.Background()
	if _, err := e.bring(ctx, impUser, 0, mondayFile()); err != nil {
		t.Fatal(err)
	}
	e.db.Where("id IN ?", []int64{monFix, monPart}).Delete(&model.Task{})
	f := tuesdayFile()
	f.Tasks = f.Tasks[:2]
	f.Tasks = append(f.Tasks, cutoffTask(tueOnly, monSite, 0, "Only", mon12))
	f.Workspaces, f.PanoDocs, f.Memories, f.Presets = f.Workspaces[:2], f.PanoDocs[:1], f.Memories[:1], f.Presets[:1]
	n, err := e.check(ctx, impUser, f)
	// Its tasks gone, Monday's site cannot be told: Only is left out.
	if err == nil || n.Tasks != 0 {
		t.Fatalf("Check answered %+v, %v", n, err)
	}
	p := refusal(t, err)
	if p[0] != "nothing in it can be imported" || !strings.Contains(p[1], `task "Only" is left out: workspace "Site" is from before the file you imported last`) {
		t.Errorf("problems %q", p)
	}
}

func TestImportAccountData_ANewerFileWithNothingNewIsRefused(t *testing.T) {
	e := newCutoffEnv(t)
	ctx := context.Background()
	if _, err := e.bring(ctx, impUser, 0, mondayFile()); err != nil {
		t.Fatal(err)
	}
	f := mondayFile()
	f.ExportedAt = tue10
	_, err := e.bring(ctx, impUser, 0, f)
	if p := refusal(t, err); len(p) != 1 || p[0] != "nothing in it is newer than the file you imported last" {
		t.Errorf("problems %q", p)
	}
	var last model.AccountImport
	e.db.Where("user_id = ?", impUser).Take(&last)
	if !last.ExportedAt.Equal(mon10) {
		t.Errorf("the cutoff moved to %v", last.ExportedAt)
	}
}

// What is new, but whose place here cannot be told for sure, is left out and
// said so; what another account has the id of is counted.
func TestImportAccountData_LeavesOutWhatItCannotPlace(t *testing.T) {
	e := newCutoffEnv(t)
	ctx := context.Background()
	if _, err := e.bring(ctx, impUser, 0, mondayFile()); err != nil {
		t.Fatal(err)
	}
	var site model.Workspace
	e.db.Where("user_id = ? AND name = ?", impUser, "Site").Take(&site)
	placed, here := mfID(mon09, 50), mfID(mon12, 40)
	for _, r := range []any{
		&model.Workspace{ID: 555, UserID: impUser + 1, Name: "theirs"},
		&model.Workspace{ID: 556, UserID: impUser, Name: "Elsewhere", CreatedAt: mon08, ArchivedAt: &mon12},
		// Another account's task and doc with ids of the file's.
		&model.Task{ID: tueAnother, UserID: impUser + 1, WorkspaceID: 555, Title: "theirs"},
		&model.PanoDoc{ID: tueDoc, UserID: impUser + 1, Title: "theirs"},
		// A subtask of Fix already made a minute past noon.
		&model.Task{ID: 557, UserID: impUser, WorkspaceID: site.ID, ParentID: monFix, Title: "run", CreatedAt: mon12.Add(time.Minute)},
		// Elsewhere's task, and a task of the account's in the site.
		&model.Task{ID: placed, UserID: impUser, WorkspaceID: 556, Title: "placed"},
		&model.Task{ID: here, UserID: impUser, WorkspaceID: site.ID, Title: "here"},
	} {
		if err := e.db.Create(r).Error; err != nil {
			t.Fatal(err)
		}
	}

	f := tuesdayFile()
	gone := mfID(mon08, 9)
	f.Workspaces = append(f.Workspaces,
		// From Monday, but its tasks here tell nothing.
		entity.AccountExportWorkspace{ID: mfID(mon08, 10), Name: "Unknown", CreatedAt: mon08},
		entity.AccountExportWorkspace{ID: mfID(mon12, 20), Name: "Unknown (fork)", ForkOfID: mfID(mon08, 10), CreatedAt: mon12},
		// A fork of one archived here.
		entity.AccountExportWorkspace{ID: mfID(mon12, 21), Name: "Of elsewhere", ForkOfID: mfID(mon08, 11), CreatedAt: mon12},
		entity.AccountExportWorkspace{ID: mfID(mon08, 11), Name: "Elsewhere", CreatedAt: mon08},
	)
	f.Tasks = append(f.Tasks,
		cutoffTask(mfID(mon12, 30), mfID(mon08, 10), 0, "Lost", mon12),
		cutoffTask(tueAnother, tueSite2, 0, "Taken", mon12),
		cutoffTask(mfID(mon12, 31), tueSite2, tueAnother, "Under taken", mon12),
		cutoffTask(here, tueSite2, 0, "Here", mon12),
		cutoffTask(mfID(mon12, 32), tueSite2, here, "Under here", mon12),
		cutoffTask(gone, monSite, 0, "Gone", mon08),
		cutoffTask(mfID(mon12, 33), monSite, gone, "Under gone", mon12),
		cutoffTask(mfID(mon12, 34), monSite, monFix, "Same moment", mon12.Add(time.Minute)),
		cutoffTask(placed, mfID(mon08, 11), 0, "Placed", mon09),
	)
	f.Memories = append(f.Memories, entity.AccountExportMemory{WorkspaceID: mfID(mon08, 10), Name: "lost.md", Content: "x", UpdatedAt: mon12})

	n, err := e.bring(ctx, impUser, 0, f)
	if err != nil {
		t.Fatalf("ImportAccountData: %v", err)
	}
	want := []string{
		`workspace "Unknown (fork)", a fork of it, is left out: workspace "Unknown" is from before the file you imported last, and its tasks here do not tell which of your workspaces it is`,
		`workspace "Of elsewhere" is a fork of "Elsewhere", which is archived, a fork, or a supervisor here`,
		`memory "lost.md" is left out: workspace "Unknown" is from before`,
		`task "Lost" is left out: workspace "Unknown" is from before`,
		`task "Under here" is left out: its parent task is in another of your workspaces`,
		`task "Under gone" is left out: its parent task is not in your account`,
		`task "Same moment" is left out: its parent here has another subtask created at the same moment`,
	}
	got := strings.Join(n.Skipped, "\n")
	for _, w := range want {
		if !strings.Contains(got, w) {
			t.Errorf("skipped\n%s\nwant a line with %q", got, w)
		}
	}
	if len(n.Skipped) != len(want) {
		t.Errorf("%d skipped, want %d", len(n.Skipped), len(want))
	}
	// Tuesday's site 2 still comes in, and New.
	if n.Tasks != 3 || n.HeldTasks != 2 || n.HeldPanoDocs != 1 || count(t, e, &model.Task{}, "id = ?", tueNew) != 1 {
		t.Errorf("imported %+v", n)
	}
}

// A workspace whose tasks here are in two of the account's cannot be told.
func TestImportAccountData_AWorkspaceItsTasksSplitIsUnplaced(t *testing.T) {
	e := newCutoffEnv(t)
	ctx := context.Background()
	if _, err := e.bring(ctx, impUser, 0, mondayFile()); err != nil {
		t.Fatal(err)
	}
	if err := e.db.Create(&model.Workspace{ID: 556, UserID: impUser, Name: "Elsewhere"}).Error; err != nil {
		t.Fatal(err)
	}
	e.db.Model(&model.Task{}).Where("id = ?", monPart).Update("workspace_id", 556)
	f := tuesdayFile()
	n, err := e.check(ctx, impUser, f)
	if err != nil || !strings.Contains(strings.Join(n.Skipped, "\n"), `task "New" is left out: workspace "Site" is from before`) {
		t.Errorf("Check answered %+v, %v", n, err)
	}
}

// Skipped lines stop at the cap, and the rest are counted.
func TestImportAccountData_CountsTheSkippedPastTheCap(t *testing.T) {
	e := newCutoffEnv(t)
	f := &entity.AccountExport{Version: entity.AccountExportVersion, ExportedAt: tue10,
		Workspaces: []entity.AccountExportWorkspace{{ID: monSite, Name: "Site", CreatedAt: mon12}}}
	for i := range entity.AccountImportMaxProblems + 3 {
		// Made after the export.
		f.Tasks = append(f.Tasks, cutoffTask(mfID(tue10.Add(time.Hour), int64(100+i)), monSite, 0, fmt.Sprint(i), mon12))
	}
	n, err := e.check(context.Background(), impUser, f)
	if err != nil || len(n.Skipped) != entity.AccountImportMaxProblems+1 || n.Skipped[entity.AccountImportMaxProblems] != "and 3 more left out" {
		t.Errorf("Check answered %d skipped, %v", len(n.Skipped), err)
	}
}

// A task or doc the account has already, with no import before, is left as
// it is.
func TestImportAccountData_WhatTheAccountHasIsUnchanged(t *testing.T) {
	e := newCutoffEnv(t)
	for _, r := range []any{&model.Task{ID: monFix, UserID: impUser, Title: "mine"}, &model.PanoDoc{ID: monDoc, UserID: impUser, Title: "mine"}} {
		if err := e.db.Create(r).Error; err != nil {
			t.Fatal(err)
		}
	}
	n, err := e.check(context.Background(), impUser, mondayFile())
	// Fix is in none of the account's workspaces, so Part cannot be under it
	// in the site.
	if err != nil || n.Unchanged != 2 || n.Tasks != 0 || n.PanoDocs != 0 ||
		!reflect.DeepEqual(n.Skipped, []string{`task "Part" is left out: its parent task is in another of your workspaces`}) {
		t.Errorf("Check answered %+v, %v", n, err)
	}
}

func TestCheckAccountImport_RefusesAFileItCannotTimeOrWhoseIDsAreNotAgentRQs(t *testing.T) {
	now := time.Now().UTC()
	for _, c := range []struct {
		name   string
		change func(*entity.AccountExport)
		want   string
	}{
		{"no export time", func(f *entity.AccountExport) { f.ExportedAt = time.Time{} }, "it has no export time"},
		{"an export time ahead", func(f *entity.AccountExport) { f.ExportedAt = now.Add(2 * time.Hour) }, "later than this server's clock"},
		{"an id before inception", func(f *entity.AccountExport) { f.Tasks[0].ID = mfID(time.Date(2026, 2, 28, 0, 0, 0, 0, time.UTC), 1) }, `task "Fix" has an id that is not one AgentRQ makes`},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := newCutoffEnv(t)
			f := mondayFile()
			c.change(f)
			_, err := e.check(context.Background(), impUser, f)
			if p := refusal(t, err); !strings.Contains(strings.Join(p, "\n"), c.want) {
				t.Errorf("problems %q, want %q", p, c.want)
			}
		})
	}
}

func TestCheckAccountImport_NoFileIsNoExport(t *testing.T) {
	e := newCutoffEnv(t)
	_, err := e.check(context.Background(), impUser, nil)
	if p := refusal(t, err); p[0] != "it is not an AgentRQ data export" {
		t.Errorf("problems %q", p)
	}
}

func TestCheckAccountImport_RefusesTooManyRecords(t *testing.T) {
	e := newCutoffEnv(t)
	messages, tasks := mondayFile(), mondayFile()
	messages.Tasks[0].Messages = make([]entity.AccountExportMessage, entity.AccountImportMaxMessages+1)
	tasks.Tasks = make([]entity.AccountExportTask, entity.AccountImportMaxRecords)
	for want, f := range map[string]*entity.AccountExport{
		"it holds more than 500000 messages, the most an import takes":                    messages,
		"it holds more than 100000 records beside its messages, the most an import takes": tasks,
	} {
		_, err := e.check(context.Background(), impUser, f)
		if p := refusal(t, err); len(p) != 1 || p[0] != want {
			t.Errorf("problems %q, want %q", p, want)
		}
	}
}

// A schedule that comes in during the minute it is due runs again from its next
// time.
func TestPlanTask_ItsScheduleIsDueNow(t *testing.T) {
	a := (&controller{}).newAccountImport(entity.AccountImportRequest{File: &entity.AccountExport{}})
	a.now = time.Date(2026, 12, 30, 9, 30, 20, 0, time.UTC)
	f := cutoffTask(1, monSite, 0, "Daily", mon09)
	f.Status, f.CronSchedule = "cron", "30 9 * * *"
	m, unscheduled, ok := a.planTask(f)
	if want := time.Date(2026, 12, 31, 9, 30, 0, 0, time.UTC).Unix(); !ok || unscheduled != "" || m.Status != "cron" || m.CronDueAt != want {
		t.Errorf("planned %q due at %d, %q, %v, want %d", m.Status, m.CronDueAt, unscheduled, ok, want)
	}
}

// A doc keeps its color and how long it lives, up to this server's most; one
// that says neither, or something else, is as a new one.
func TestImportAccountData_ADocKeepsItsColorAndLifetime(t *testing.T) {
	e := newCutoffEnv(t)
	f := mondayFile()
	doc := f.PanoDocs[0]
	f.PanoDocs = nil
	for i, d := range []struct {
		color string
		ttl   int
	}{{"blue", 30}, {"", 0}, {"<b>", -5}, {"pink", PanoMaxTTLDays + 1}} {
		doc.ID, doc.Color, doc.TTLDays = mfID(mon09, int64(20+i)), d.color, d.ttl
		f.PanoDocs = append(f.PanoDocs, doc)
	}
	if _, err := e.bring(context.Background(), impUser, 0, f); err != nil {
		t.Fatal(err)
	}
	var docs []model.PanoDoc
	if err := e.db.Order("id").Find(&docs).Error; err != nil || len(docs) != 4 {
		t.Fatalf("%d docs, %v", len(docs), err)
	}
	for i, want := range []model.PanoDoc{{Color: uint8(entity.PanoColorBlue), TTLDays: 30}, {TTLDays: PanoDefaultTTLDays}, {TTLDays: PanoDefaultTTLDays}, {Color: uint8(entity.PanoColorPink), TTLDays: PanoMaxTTLDays}} {
		d := docs[i]
		if d.Color != want.Color || d.TTLDays != want.TTLDays || d.ExpiresAt.Sub(time.Now()).Round(24*time.Hour) != time.Duration(want.TTLDays)*24*time.Hour {
			t.Errorf("doc %d is of color %d and lives %d days, to %v", i, d.Color, d.TTLDays, d.ExpiresAt)
		}
	}
}
