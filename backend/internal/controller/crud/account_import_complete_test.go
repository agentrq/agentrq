// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"context"
	"errors"
	"fmt"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	mapper "github.com/agentrq/agentrq/backend/internal/mapper/api"
)

// exported is a file a real server wrote, of testdata/account_import.
func exported(t *testing.T, name string) *entity.AccountExport {
	t.Helper()
	f, err := os.Open("testdata/account_import/" + name)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	return mapper.FromAccountImportFileToEntity(f)
}

func named[T any](t *testing.T, e *importEnv, column, name string) T {
	t.Helper()
	var row T
	if err := e.db.Where("user_id = ? AND "+column+" = ?", impUser, name).Take(&row).Error; err != nil {
		t.Fatalf("%q: %v", name, err)
	}
	return row
}

// v0.28.5.json is what that release exported, and updated.json what the same
// server did once it was updated. In between "Finished there" was finished.
func TestImportAccountData_AFileOfV0285ThenTheUpdatedServers(t *testing.T) {
	e := newCutoffEnv(t)
	ctx := context.Background()
	old, updated := exported(t, "v0.28.5.json"), exported(t, "updated.json")
	n, err := e.check(ctx, impUser, old)
	if err != nil || !n.Older || n.Tasks != 7 || len(n.CompletedTasks)+len(n.CompletedWorkspaces) != 0 {
		t.Fatalf("checked %+v, %v", n, err)
	}
	if _, err := e.bring(ctx, impUser, 1, old); err != nil {
		t.Fatal(err)
	}
	own, touched := named[model.Workspace](t, e, "name", "Own"), named[model.Task](t, e, "title", "Changed here")
	now := time.Now().UTC()
	e.db.Model(&own).Updates(map[string]any{"input_send_delay_seconds": 10, "updated_at": now})
	e.db.Model(&touched).Updates(map[string]any{"title": "Changed", "updated_at": now})

	n, err = e.check(ctx, impUser, updated)
	if err != nil || n.Older {
		t.Fatalf("checked %+v, %v", n, err)
	}
	if want := []string{`"Weekly release", in "Site", starts workflow "release" after each run (0 9 * * 1)`, `"Ship it", in "Site", publishes event "deployed" when it is done`}; !slices.Equal(n.CompletedTasks, want) {
		t.Errorf("completes the tasks\n%s", strings.Join(n.CompletedTasks, "\n"))
	}
	if len(n.CompletedTaskTexts) != 2 || !strings.HasPrefix(n.CompletedTaskTexts[0], "[On completion") || !strings.Contains(n.CompletedTaskTexts[1], "The version that went out") {
		t.Errorf("tells of them %q", n.CompletedTaskTexts)
	}
	if want := []string{`"Site": notifications (Task Created, Agent Needs You, by email), Clear context before each task off, message send delay 30 seconds`, `"supervisor": notifications (Agent Needs You, by email)`}; !slices.Equal(n.CompletedWorkspaces, want) {
		t.Errorf("completes the workspaces\n%s", strings.Join(n.CompletedWorkspaces, "\n"))
	}
	skipped(t, n, `workspace "Own" keeps what you set here, not the file's message send delay 60 seconds`, `Clear context before each task off: left out, as workspace "Quiet" is from before`,
		`what a task starts when it is done is left out, as it is finished on the old server: "Finished there"`, `what a task starts when it is done is left out, as it was changed here since you imported it: "Changed"`)
	if ship := named[model.Task](t, e, "title", "Ship it"); ship.EventID != 0 {
		t.Errorf("a check completed %+v", ship)
	}

	before := named[model.Task](t, e, "title", "Weekly release")
	if _, err := e.bring(ctx, impUser, 2, updated); err != nil {
		t.Fatal(err)
	}
	flow, event := named[model.Workflow](t, e, "name", "release"), named[model.Event](t, e, "name", "deployed")
	weekly, ship := named[model.Task](t, e, "title", "Weekly release"), named[model.Task](t, e, "title", "Ship it")
	if weekly.WorkflowID != flow.ID || weekly.EventID != event.ID || weekly.CompletionTriggerType != entity.CompletionTriggerWorkflow || !weekly.UpdatedAt.Equal(before.UpdatedAt) || weekly.CronSchedule != "0 9 * * 1" {
		t.Errorf("the schedule is %+v", weekly)
	}
	if ship.EventID != event.ID || ship.WorkflowID != 0 || ship.CompletionTriggerType != entity.CompletionTriggerEvent {
		t.Errorf("the task is %+v", ship)
	}
	for _, title := range []string{"Changed", "Finished there", "Finished before", "Plain"} {
		if task := named[model.Task](t, e, "title", title); task.EventID != 0 || task.WorkflowID != 0 {
			t.Errorf("%q starts something: %+v", title, task)
		}
	}
	site := named[model.Workspace](t, e, "name", "Site")
	if site.ClearContextDefault || site.InputSendDelaySeconds != 30 || !strings.Contains(string(site.NotificationSettings), `"AgentNeedsInput":true`) {
		t.Errorf("Site is %+v", site)
	}
	if own := named[model.Workspace](t, e, "name", "Own"); own.InputSendDelaySeconds != 10 {
		t.Errorf("Own waits %d seconds", own.InputSendDelaySeconds)
	}

	// Once: what a person clears after it stays cleared.
	e.db.Model(&ship).UpdateColumns(map[string]any{"event_id": 0, "completion_trigger_type": 0})
	e.db.Model(&site).UpdateColumn("input_send_delay_seconds", 5)
	updated = exported(t, "updated.json")
	updated.ExportedAt = updated.ExportedAt.Add(time.Hour)
	updated.Presets = append(updated.Presets, entity.AccountExportPreset{Name: "new", Body: "b", CreatedAt: updated.ExportedAt.Add(-time.Minute)})
	if n, err = e.bring(ctx, impUser, 3, updated); err != nil || n.Presets != 1 || len(n.CompletedTasks)+len(n.CompletedWorkspaces) != 0 {
		t.Errorf("a third file completed %+v, %v", n, err)
	}
}

// linked is eventsFile on Tuesday, its open tasks starting something.
func linked(tasks ...entity.AccountExportTask) *entity.AccountExport {
	f := eventsFile()
	f.ExportedAt = tue10
	f.Tasks = append(f.Tasks, tasks...)
	for i := range f.Tasks {
		f.Tasks[i].Status = "notstarted"
		f.Tasks[i].EventID, f.Tasks[i].CompletionTriggerType = evDeployed, entity.CompletionTriggerEvent
	}
	return f
}

func openTasks(n int) []entity.AccountExportTask {
	var out []entity.AccountExportTask
	for i := range n {
		task := cutoffTask(mfID(mon09, int64(1000+i)), monSite, 0, fmt.Sprintf("Task %d", i), mon09)
		task.Status = "notstarted"
		out = append(out, task)
	}
	return out
}

func TestImportAccountData_WhatIsNotCompleted(t *testing.T) {
	ctx := context.Background()
	for name, tc := range map[string]struct {
		tasks  int
		change func(e *importEnv, f *entity.AccountExport)
		tasksN int
		ends   string
		skips  []string
	}{
		"a task of a run": {change: func(_ *importEnv, f *entity.AccountExport) {
			f.Tasks[0].CompletionTriggerType, f.Tasks[0].WorkflowID = 0, evRelease
		}, tasksN: 2, ends: `publishes event "deployed" in its run of workflow "release" when it is done`},
		"one that starts something already": {change: func(e *importEnv, _ *entity.AccountExport) {
			e.db.Model(&model.Task{}).Where("id = ?", monFix).UpdateColumn("event_id", 5)
		}, tasksN: 1},
		"one that is finished here": {change: func(e *importEnv, _ *entity.AccountExport) {
			e.db.Model(&model.Task{}).Where("id = ?", monFix).UpdateColumn("status", "rejected")
		}, tasksN: 1},
		"an event the file does not have": {change: func(_ *importEnv, f *entity.AccountExport) {
			f.Tasks[0].EventID = mfID(mon09, 999)
		}, tasksN: 1},
		"more than are shown": {tasks: entity.AccountImportMaxCompleted, tasksN: entity.AccountImportMaxCompleted, skips: []string{`an import completes up to 1000 tasks: "Task 998", "Task 999"`}},
		"more text than is shown": {tasks: 60, change: func(_ *importEnv, f *entity.AccountExport) {
			f.Events[0].PayloadGuidelines = strings.Repeat("g", 60_000)
			f.Triggers, f.Workflows, f.WorkflowSteps = nil, nil, nil
		}, tasksN: 17, skips: []string{tooMuchCompleted + `: "Task 15", `}},
		"many finished there": {tasks: 60, change: func(_ *importEnv, f *entity.AccountExport) {
			for i := range f.Tasks[2:] {
				f.Tasks[i+2].Status = "completed"
			}
		}, tasksN: 2, skips: []string{`finished on the old server: "Task 0", `}},
	} {
		t.Run(name, func(t *testing.T) {
			e := newCutoffEnv(t)
			monday := mondayFile()
			monday.Tasks = append(monday.Tasks, openTasks(tc.tasks)...)
			for i := range monday.Tasks {
				monday.Tasks[i].Status = "notstarted"
			}
			if _, err := e.bring(ctx, impUser, 1, monday); err != nil {
				t.Fatal(err)
			}
			f := linked(openTasks(tc.tasks)...)
			if tc.change != nil {
				tc.change(e, f)
			}
			n, err := e.check(ctx, impUser, f)
			if err != nil || len(n.CompletedTasks) != tc.tasksN || len(n.CompletedTaskTexts) != tc.tasksN {
				t.Fatalf("completed %d, left out %q, %v", len(n.CompletedTasks), n.Skipped, err)
			}
			if !strings.HasSuffix(n.CompletedTasks[0], tc.ends) {
				t.Errorf("says %q", n.CompletedTasks[0])
			}
			skipped(t, n, tc.skips...)
		})
	}
}

func TestImportAccountData_CompletesOnlyAsItWasShown(t *testing.T) {
	e := newCutoffEnv(t)
	ctx := context.Background()
	monday := mondayFile()
	monday.Tasks[0].Status = "notstarted"
	if _, err := e.bring(ctx, impUser, 1, monday); err != nil {
		t.Fatal(err)
	}
	// Nothing else is new, and nothing else runs.
	f := linked()
	f.Triggers, f.Workflows, f.WorkflowSteps = nil, nil, nil
	n, err := e.check(ctx, impUser, f)
	if err != nil || n.Approval == "" || len(n.CompletedTasks) != 1 {
		t.Fatalf("checked %+v, %v", n, err)
	}
	e.db.Model(&model.Task{}).Where("id = ?", monFix).UpdateColumn("title", "Fix it now")
	_, err = e.c.ImportAccountData(ctx, entity.AccountImportRequest{UserID: impUser, PersonID: impUser, JobID: 2, File: f, Approved: n.Approval})
	var refused *entity.AccountImportRefused
	if !errors.As(err, &refused) {
		t.Errorf("an import of what was not shown: %v", err)
	}
	if n, err := e.bring(ctx, impUser, 3, f); err != nil || !strings.HasPrefix(n.CompletedTasks[0], `"Fix it now"`) {
		t.Errorf("imported %+v, %v", n, err)
	}
}

func TestImportAccountData_CompletesWorkspaces(t *testing.T) {
	ctx := context.Background()
	off, on, soon, odd := false, true, 30, 7
	mail := &entity.AccountExportNotifications{TaskCreated: true, Email: true}
	for name, tc := range map[string]struct {
		here         map[string]any
		file         entity.AccountExportWorkspace
		comes, stays string
	}{
		"nothing to say":             {file: entity.AccountExportWorkspace{Notifications: &entity.AccountExportNotifications{Email: true}, ClearContextDefault: &on, InputSendDelaySeconds: &odd}},
		"the same here":              {here: map[string]any{"clear_context_default": false, "input_send_delay_seconds": 30}, file: entity.AccountExportWorkspace{ClearContextDefault: &off, InputSendDelaySeconds: &soon}},
		"some of one's own":          {here: map[string]any{"input_send_delay_seconds": 60}, file: entity.AccountExportWorkspace{ClearContextDefault: &off, InputSendDelaySeconds: &soon}, comes: `"Site": Clear context before each task off`, stays: `workspace "Site" keeps what you set here, not the file's message send delay 30 seconds`},
		"notifications of one's own": {here: map[string]any{"notification_settings": []byte(`{"taskStatusUpdated":true,"channels":[]}`)}, file: entity.AccountExportWorkspace{Notifications: mail}, stays: `not the file's notifications (Task Created, by email)`},
		"notifications all off":      {here: map[string]any{"notification_settings": []byte(`{"channels":["email"]}`)}, file: entity.AccountExportWorkspace{Notifications: mail}, comes: `"Site": notifications (Task Created, by email)`},
	} {
		t.Run(name, func(t *testing.T) {
			e := newCutoffEnv(t)
			if _, err := e.bring(ctx, impUser, 1, mondayFile()); err != nil {
				t.Fatal(err)
			}
			site := named[model.Workspace](t, e, "name", "Site")
			if tc.here != nil {
				e.db.Model(&site).Updates(tc.here)
			}
			f := eventsFile()
			f.ExportedAt = tue10
			w := &f.Workspaces[1]
			w.Notifications, w.ClearContextDefault, w.InputSendDelaySeconds = tc.file.Notifications, tc.file.ClearContextDefault, tc.file.InputSendDelaySeconds
			// A fork has its parent's.
			fork := *w
			fork.ID, fork.ForkOfID, fork.Name, fork.CreatedAt = tueFork, monSite, "fork", mon12
			f.Workspaces = append(f.Workspaces, fork)
			n, err := e.bring(ctx, impUser, 2, f)
			if err != nil || strings.Join(n.CompletedWorkspaces, "\n") != tc.comes {
				t.Fatalf("completed %q, %v; want %q", n.CompletedWorkspaces, err, tc.comes)
			}
			if tc.stays == "" {
				skipped(t, n)
			} else {
				skipped(t, n, tc.stays)
			}
			if tc.comes != "" {
				if after := named[model.Workspace](t, e, "name", "Site"); !after.UpdatedAt.After(site.UpdatedAt) {
					t.Errorf("Site was not changed: %+v", after)
				}
			}
		})
	}
}

func TestNotifiedNamesEverySwitch(t *testing.T) {
	all := &entity.NotificationSettings{TaskCreated: true, TaskStatusUpdated: true, TaskReceivedMessage: true, WorkspaceArchived: true, WorkspaceUnarchived: true, AgentNeedsInput: true}
	if got, want := notified(all), []string{"Task Created", "Status Update", "New Message", "Workspace Archived", "Workspace Unarchived", "Agent Needs You", "by no email"}; !reflect.DeepEqual(got, want) {
		t.Errorf("named %q", got)
	}
	if got := notified(&entity.NotificationSettings{Channels: []string{entity.NotificationEmail}}); got != nil {
		t.Errorf("nothing is named %q", got)
	}
}

// A task is as it came in when nobody changed it after the import that had
// it, however many came later; and an older file after a newer one is
// completed too, but what the newer one had is not.
func TestImportAccountData_CompletesByTheImportThatHadTheTask(t *testing.T) {
	ctx := context.Background()
	e := newCutoffEnv(t)
	step := func(job int64, f *entity.AccountExport) entity.AccountImported {
		t.Helper()
		n, err := e.bring(ctx, impUser, job, f)
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	open := func(id int64, title string, at time.Time) entity.AccountExportTask {
		task := cutoffTask(id, monSite, 0, title, at)
		task.Status = "notstarted"
		return task
	}
	monday := mondayFile()
	monday.Tasks[0].Status = "notstarted"
	step(1, monday)
	e.db.Model(&model.Task{}).Where("id = ?", monFix).Update("title", "Fix it now")
	wednesday, thursday := tue10.Add(24*time.Hour), tue10.Add(48*time.Hour)
	second := mondayFile()
	second.ExportedAt = wednesday
	second.Tasks = append(second.Tasks, open(mfID(tue10, 1), "Late", tue10))
	step(2, second)
	f := linked(open(mfID(tue10, 1), "Late", tue10))
	f.ExportedAt = thursday
	n := step(3, f)
	if len(n.CompletedTasks) != 1 || !strings.HasPrefix(n.CompletedTasks[0], `"Late"`) {
		t.Errorf("completed %q", n.CompletedTasks)
	}
	skipped(t, n, `it was changed here since you imported it: "Fix it now"`)

	// Another older file, and one with events after it.
	e.db.Model(&model.Task{}).Where("1 = 1").UpdateColumns(map[string]any{"event_id": 0, "completion_trigger_type": 0})
	at := thursday.Add(time.Hour)
	third := mondayFile()
	third.ExportedAt = at.Add(time.Hour)
	third.Tasks = append(third.Tasks, open(mfID(at, 1), "Newest", at))
	if n := step(4, third); n.Tasks != 1 {
		t.Fatalf("imported %+v", n)
	}
	f = linked(open(mfID(tue10, 1), "Late", tue10), open(mfID(at, 1), "Newest", at))
	f.ExportedAt = at.Add(2 * time.Hour)
	off := false
	f.Workspaces[1].ClearContextDefault = &off
	if n := step(5, f); len(n.CompletedTasks) != 1 || !strings.HasPrefix(n.CompletedTasks[0], `"Newest"`) || len(n.CompletedWorkspaces) != 0 {
		t.Errorf("completed %q and %q", n.CompletedTasks, n.CompletedWorkspaces)
	}
}

func TestBroughtInIsOfNoTaskMadeAfterTheOlderFiles(t *testing.T) {
	a := &accountImport{older: []olderFile{{exportedAt: mon10, importedAt: mon12}}}
	if _, older := a.broughtIn(tueNew); older {
		t.Error("an older file had a task made after it")
	}
	if at, older := a.broughtIn(monFix); !older || !at.Equal(mon12) {
		t.Errorf("the task came in at %v, %v", at, older)
	}
}

// Whose tasks were all moved into another workspace here gives it nothing.
func TestImportAccountData_TwoWorkspacesThatAreOneHere(t *testing.T) {
	ctx := context.Background()
	e := newCutoffEnv(t)
	files := []*entity.AccountExport{mondayFile(), eventsFile()}
	for _, f := range files {
		task := cutoffTask(monAtTen, monPart, 0, "Other", mon09)
		f.Workspaces = append(f.Workspaces, entity.AccountExportWorkspace{ID: monPart, Name: "Second", CreatedAt: mon09})
		f.Tasks = append(f.Tasks[:1:1], task)
	}
	if _, err := e.bring(ctx, impUser, 1, files[0]); err != nil {
		t.Fatal(err)
	}
	site := named[model.Workspace](t, e, "name", "Site")
	e.db.Model(&model.Task{}).Where("id = ?", monAtTen).UpdateColumn("workspace_id", site.ID)
	files[1].ExportedAt = tue10
	soon := 30
	files[1].Workspaces[2].InputSendDelaySeconds = &soon
	n, err := e.bring(ctx, impUser, 2, files[1])
	if err != nil || len(n.CompletedWorkspaces) != 0 {
		t.Fatalf("completed %q, %v", n.CompletedWorkspaces, err)
	}
	skipped(t, n, `message send delay 30 seconds: left out, as workspace "Second" of the file is one of several whose tasks are now in "Site" here`)
}
