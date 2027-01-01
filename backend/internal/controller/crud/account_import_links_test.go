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

	"github.com/mustafaturan/monoflake"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
)

// waitsOn is what each of the account's tasks waits on.
func waitsOn(t *testing.T, e *importEnv) map[int64][]int64 {
	t.Helper()
	var links []model.TaskBlocker
	if err := e.db.Where("user_id = ?", impUser).Order("task_id, blocker_id").Find(&links).Error; err != nil {
		t.Fatal(err)
	}
	out := map[int64][]int64{}
	for _, l := range links {
		out[l.TaskID] = append(out[l.TaskID], l.BlockerID)
	}
	return out
}

func waiting(id int64, title string) entity.AccountExportTask {
	t := cutoffTask(id, monSite, 0, title, mon09)
	t.Status = "notstarted"
	return t
}

func TestImportAccountData_TasksWaitOnWhatTheyWaitedOn(t *testing.T) {
	e, ctx := newCutoffEnv(t), context.Background()
	f := mondayFile()
	id := func(n int64) int64 { return mfID(mon09, 200+n) }
	daily := waiting(id(5), "Daily")
	daily.Status, daily.CronSchedule = "cron", "0 9 * * *"
	f.Tasks = append(f.Tasks, waiting(id(1), "Waits"), waiting(id(2), "Loop A"), waiting(id(3), "Loop B"), waiting(id(4), "Behind the loop"), daily, waiting(id(6), "On a daily"), waiting(id(7), "On many"), waiting(id(8), "On nobody"))
	link := func(task int64, on ...int64) {
		for _, b := range on {
			f.TaskBlockers = append(f.TaskBlockers, entity.AccountExportTaskBlocker{TaskID: task, BlockerID: b})
		}
	}
	link(id(1), monFix, monFix)
	link(id(2), id(3), monFix)
	link(id(3), id(2))
	link(id(4), id(2), id(1))
	link(id(5), monFix)
	link(id(6), id(5), monFix)
	link(id(8), 0, id(99))
	link(id(99), monFix)
	var many []int64
	for i := range int64(21) {
		f.Tasks = append(f.Tasks, waiting(id(300+i), "One of many"))
		many = append(many, id(300+i))
	}
	link(id(7), many...)
	n, err := e.bring(ctx, impUser, 0, f)
	if err != nil {
		t.Fatal(err)
	}
	want := map[int64][]int64{id(1): {monFix}, id(2): {monFix}, id(4): {id(1)}, id(6): {monFix}, id(7): many[:20]}
	got := waitsOn(t, e)
	if len(got) != len(want) {
		t.Errorf("%d tasks wait, want %d", len(got), len(want))
	}
	for task, on := range want {
		if slices.Sort(on); !slices.Equal(got[task], on) {
			t.Errorf("task %d waits on %v, want %v", task-id(0), got[task], on)
		}
	}
	const line = `not all that these tasks waited for is here, so they no longer wait for it: "Loop A", "Loop B", "Behind the loop", "On a daily", "On many", "On nobody"`
	if !slices.Contains(n.Skipped, line) {
		t.Errorf("left out %q", n.Skipped)
	}

	// A person takes a link away, and a later file does not bring it back; a new
	// task waits on one that is here, and none here waits on a new one.
	if err := e.db.Where("task_id = ?", id(1)).Delete(&model.TaskBlocker{}).Error; err != nil {
		t.Fatal(err)
	}
	later := tuesdayFile()
	later.Tasks = append(later.Tasks, waiting(id(1), "Waits"))
	later.TaskBlockers = []entity.AccountExportTaskBlocker{{TaskID: id(1), BlockerID: monFix}, {TaskID: id(1), BlockerID: tueNew}, {TaskID: tueNew, BlockerID: id(1)}}
	if _, err := e.bring(ctx, impUser, 1, later); err != nil {
		t.Fatal(err)
	}
	if got := waitsOn(t, e); got[id(1)] != nil || !slices.Equal(got[tueNew], []int64{id(1)}) {
		t.Errorf("after the later file %v and %v", got[id(1)], got[tueNew])
	}
}

func TestImportAccountData_DocsKeepTheirTasks(t *testing.T) {
	e, ctx := newCutoffEnv(t), context.Background()
	links := func() []model.PanoDocTask {
		t.Helper()
		var out []model.PanoDocTask
		if err := e.db.Order("doc_id, task_id").Find(&out).Error; err != nil {
			t.Fatal(err)
		}
		return out
	}
	f := mondayFile()
	f.PanoDocTasks = []entity.AccountExportPanoDocTask{{DocID: monDoc, TaskID: monFix, Unticked: true}, {DocID: monDoc, TaskID: monFix}, {DocID: monDoc, TaskID: 5}, {DocID: 6, TaskID: monFix}}
	if _, err := e.bring(ctx, impUser, 0, f); err != nil {
		t.Fatal(err)
	}
	var fix model.Task
	if err := e.db.Take(&fix, monFix).Error; err != nil {
		t.Fatal(err)
	}
	if got := links(); len(got) != 1 || got[0].ID == 0 || got[0].DocID != monDoc || got[0].TaskID != monFix || got[0].WorkspaceID != fix.WorkspaceID || got[0].UserID != impUser || !got[0].Unticked {
		t.Fatalf("linked %+v", got)
	}

	// Taken away here, it stays so; a doc and a task that come in later are
	// linked to what is here.
	if err := e.db.Where("1 = 1").Delete(&model.PanoDocTask{}).Error; err != nil {
		t.Fatal(err)
	}
	later := tuesdayFile()
	later.PanoDocTasks = []entity.AccountExportPanoDocTask{{DocID: monDoc, TaskID: monFix}, {DocID: monDoc, TaskID: tueNew}, {DocID: tueDoc, TaskID: monFix}}
	if _, err := e.bring(ctx, impUser, 1, later); err != nil {
		t.Fatal(err)
	}
	var got [][2]int64
	for _, l := range links() {
		got = append(got, [2]int64{l.DocID, l.TaskID})
	}
	if !slices.Equal(got, [][2]int64{{monDoc, tueNew}, {tueDoc, monFix}}) {
		t.Errorf("linked %v", got)
	}
}

// An item of a doc is its task's only by the whole path, so the paths follow
// the tasks to their workspaces here; a file from before links has them made
// from the items.
func TestImportAccountData_ADocsItemsFollowTheirTasks(t *testing.T) {
	for _, linked := range []bool{true, false} {
		e, ctx := newCutoffEnv(t), context.Background()
		item := func(ws, task int64, status string) string {
			return "- [ ] Ship → [@Site](" + panoTaskPath(ws, task) + ` "` + status + `")`
		}
		f := mondayFile()
		var done, open int64 = monFix, mfID(mon09, 201)
		f.Tasks = append(f.Tasks, waiting(open, "Open"))
		gone := item(monSite, mfID(mon09, 202), "ongoing")
		f.PanoDocs[0].Markdown = strings.Join([]string{item(monSite, done, "ongoing"), item(monSite, open, "ongoing"), gone, "See [it](" + panoTaskPath(monSite, done) + ")"}, "\n")
		if f.HasLinks = linked; linked {
			f.PanoDocTasks = []entity.AccountExportPanoDocTask{{DocID: monDoc, TaskID: done}, {DocID: monDoc, TaskID: open}}
		}
		if _, err := e.bring(ctx, impUser, 0, f); err != nil {
			t.Fatal(err)
		}
		var task model.Task
		var doc model.PanoDoc
		if err := errors.Join(e.db.Take(&task, done).Error, e.db.Take(&doc, monDoc).Error); err != nil {
			t.Fatal(err)
		}
		want := strings.Join([]string{item(task.WorkspaceID, done, "ongoing"), item(task.WorkspaceID, open, "ongoing"), gone, "See [it](" + panoTaskPath(task.WorkspaceID, done) + ")"}, "\n")
		if task.WorkspaceID == monSite || doc.Markdown != want || doc.ChecklistDone != 1 || doc.ChecklistTotal != 3 || doc.Excerpt != panoExcerpt(want) {
			t.Errorf("linked %v: the doc is %q, %d of %d done", linked, doc.Markdown, doc.ChecklistDone, doc.ChecklistTotal)
		}
		if n := count(t, e, &model.PanoDocTask{}, "doc_id = ?", monDoc); n != 2 {
			t.Errorf("linked %v: %d links", linked, n)
		}
	}
}

// Paths of a forged file may be shorter than those here: a doc never outgrows
// its limit by them.
func TestImportAccountData_ADocStaysWithinItsLimit(t *testing.T) {
	e := newCutoffEnv(t)
	f := mondayFile()
	short := "[a](/workspaces/1/tasks/" + monoflake.ID(monFix).String() + ")"
	f.PanoDocs[0].Markdown = short + strings.Repeat("x", PanoMaxMarkdownBytes-len(short))
	if _, err := e.bring(context.Background(), impUser, 0, f); err != nil {
		t.Fatal(err)
	}
	if n := count(t, e, &model.PanoDoc{}, "markdown = ?", f.PanoDocs[0].Markdown); n != 1 {
		t.Error("the doc did not stay as it was")
	}
}

// What repeats here never completes, whatever the file says of it.
func TestImportAccountData_NoTaskWaitsOnOneThatRepeatsHere(t *testing.T) {
	e, ctx := newCutoffEnv(t), context.Background()
	if _, err := e.bring(ctx, impUser, 0, mondayFile()); err != nil {
		t.Fatal(err)
	}
	if err := e.db.Model(&model.Task{}).Where("id = ?", monFix).Updates(map[string]any{"status": "cron", "cron_schedule": "0 9 * * *"}).Error; err != nil {
		t.Fatal(err)
	}
	later := tuesdayFile()
	later.Tasks = append(later.Tasks, waiting(tueOnly, "Late"))
	later.TaskBlockers = []entity.AccountExportTaskBlocker{{TaskID: tueOnly, BlockerID: monFix}}
	later.LinksDropped = 3
	n, err := e.bring(ctx, impUser, 1, later)
	if err != nil || len(waitsOn(t, e)) != 0 {
		t.Fatalf("%v wait, %v", waitsOn(t, e), err)
	}
	for _, want := range []string{`so they no longer wait for it: "Late"`, "3 links of tasks to each other and to Pano docs are left out"} {
		if !slices.ContainsFunc(n.Skipped, func(s string) bool { return strings.Contains(s, want) }) {
			t.Errorf("left out %q, want %q", n.Skipped, want)
		}
	}
}

func TestExportAccountData_ALinkThatCannotBeReadFailsIt(t *testing.T) {
	noExportCap(t)
	for _, table := range []any{&model.TaskBlocker{}, &model.PanoDocTask{}} {
		e := newCutoffEnv(t)
		if err := e.db.Migrator().DropTable(table); err != nil {
			t.Fatal(err)
		}
		x := &accountExport{c: e.c, uid: impUser, write: func(*entity.AccountExport) error { return errors.New("written") }}
		if err := x.links(context.Background()); err == nil || strings.Contains(err.Error(), "written") {
			t.Errorf("%T away: %v", table, err)
		}
	}
}
