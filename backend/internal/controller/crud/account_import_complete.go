// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
	"time"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/service/idgen"
)

// olderImport starts the name an import of a file without events is kept by
// beside the sections' cutoffs, until one with events completes it: the
// file's export time follows, and its value is when it came in.
const olderImport = "core.older:"

// maxListed is how many names one line of what is left out has.
const maxListed = 20

// tooMuchCompleted is tooMuchText for the tasks an import completes.
var tooMuchCompleted = fmt.Sprintf("the texts of the tasks an import completes are up to %d MB together", entity.AccountImportMaxCompletedText>>20)

type olderFile struct{ exportedAt, importedAt time.Time }

// olderImports are those sections keeps, the first exported first.
func olderImports(sections map[string]time.Time) []olderFile {
	var out []olderFile
	for name, importedAt := range sections {
		if at, older := strings.CutPrefix(name, olderImport); older {
			exportedAt, _ := time.Parse(time.RFC3339Nano, at) // written by checkSections
			out = append(out, olderFile{exportedAt, importedAt})
		}
	}
	slices.SortFunc(out, func(a, b olderFile) int { return a.exportedAt.Compare(b.exportedAt) })
	return out
}

// completes is whether the file says what tasks start and how workspaces are
// set, and an import before it could not, or there was none. Only then is a
// gap here one that a file left: after it, what is empty or off here is so
// because a person wants it.
func (a *accountImport) completes() bool {
	return a.file.HasEvents && !a.again && (a.cutoff.IsZero() || len(a.older) > 0)
}

// broughtIn is when the older file that had the task came in, false for one
// that none had.
func (a *accountImport) broughtIn(task int64) (time.Time, bool) {
	if a.ev.known(task) {
		return time.Time{}, false
	}
	made := idgen.Time(task)
	for _, f := range a.older {
		if !made.After(f.exportedAt) {
			return f.importedAt, true
		}
	}
	return time.Time{}, false
}

// isOver is whether a task of that status is done with.
func isOver(status string) bool {
	return status == "completed" || status == "rejected"
}

// completeTask has a task that an older file brought in start what t, the same
// task in this file, starts when it is done, and answers whether it does. The
// person is shown the task as it is here, whatever the file calls it. One that
// was changed here since stays as it is, and is named.
func (a *accountImport) completeTask(t entity.AccountExportTask) bool {
	here, publishes := a.state.Starting[t.ID]
	cameIn, older := a.broughtIn(t.ID)
	if !publishes || !older || !a.completes() || here.Starts || isOver(here.Status) {
		return false
	}
	why := ""
	switch {
	case isOver(t.Status):
		why = "it is finished on the old server"
	case here.UpdatedAt.After(cameIn):
		why = "it was changed here since you imported it"
	case len(a.n.CompletedTasks) == entity.AccountImportMaxCompleted:
		why = fmt.Sprintf("an import completes up to %d tasks", entity.AccountImportMaxCompleted)
	}
	flow := a.ev.flows[t.WorkflowID]
	if why == "" {
		t.Status = here.Status
		if a.linkTask(fmt.Sprintf("task %q", here.Title), &t); t.EventID == 0 {
			// It said so, unless the file has no such event: nothing is lost.
			return false
		}
		text, ok := a.showOf(&a.completedShown, entity.AccountImportMaxCompletedText, "", t.EventID)
		if ok {
			// What follows the task's own text, which stands here alone.
			a.completedTexts = append(a.completedTexts, strings.TrimSpace(text))
			a.n.CompletedTasks = append(a.n.CompletedTasks, a.starts(here, t, flow))
			a.rows.TaskStarts = append(a.rows.TaskStarts, entity.AccountImportTaskStart{
				ID: t.ID, CompletionTriggerType: t.CompletionTriggerType, EventID: t.EventID, WorkflowID: t.WorkflowID, WorkflowDepth: t.WorkflowDepth, FromEventID: t.FromEventID,
				Status: here.Status, UpdatedAt: here.UpdatedAt,
			})
			return true
		}
		why = tooMuchCompleted
	}
	if a.unstarted == nil {
		a.unstarted = map[string][]string{}
	}
	a.unstarted[why] = append(a.unstarted[why], fmt.Sprintf("%q", here.Title))
	return false
}

// skipUnstarted names the tasks completeTask left as they are, a line for each
// reason: one for each task would push out what else is left out.
func (a *accountImport) skipUnstarted() {
	for _, why := range sortedKeys(a.unstarted) {
		a.skip("what a task starts when it is done is left out, as %s: %s", why, listed(a.unstarted[why]))
	}
}

// listed is names in a line, the first maxListed of them.
func listed(names []string) string {
	more := ""
	if n := len(names) - maxListed; n > 0 {
		names, more = names[:maxListed], fmt.Sprintf(" and %d more", n)
	}
	return strings.Join(names, ", ") + more
}

// starts says what the task here starts from now on, t naming the event and
// the workflow here, and flow the workflow.
func (a *accountImport) starts(here entity.AccountImportStarting, t entity.AccountExportTask, flow string) string {
	does := fmt.Sprintf("publishes event %q", a.ev.told[t.EventID].Name)
	switch {
	case t.CompletionTriggerType == entity.CompletionTriggerWorkflow:
		does = fmt.Sprintf("starts workflow %q", flow)
	case t.WorkflowID != 0:
		does += fmt.Sprintf(" in its run of workflow %q", flow)
	}
	when := "when it is done"
	if here.Status == "cron" {
		when = fmt.Sprintf("after each run (%s)", here.CronSchedule)
	}
	return fmt.Sprintf("%q, in %.*q, %s %s", here.Title, workspaceNameMaxChars, a.accountWorkspaces[here.WorkspaceID].Name, does, when)
}

// completeWorkspaces gives each workspace of the file that is one of the
// account's the settings no older file has, where it still has a new
// workspace's here; one a person set otherwise stays, and is named, as is a
// workspace that cannot be told, or that two of the file's are now.
func (a *accountImport) completeWorkspaces(workspaces []entity.AccountExportWorkspace) {
	if !a.completes() {
		return
	}
	from := map[int64]int{}
	for _, w := range workspaces {
		if w.ForkOfID == 0 && a.existing[w.ID] {
			from[a.dest[w.ID]]++
		}
	}
	for _, w := range workspaces {
		id := a.dest[w.ID]
		here := a.accountWorkspaces[id]
		unknown, gone := a.unplaced[w.ID]
		gone = gone && a.old(w.CreatedAt)
		if !gone && from[id] > 1 {
			unknown, gone = fmt.Sprintf("workspace %q of the file is one of several whose tasks are now in %q here", w.Name, here.Name), true
		}
		// A new one came in with its settings, as did one of the last file with
		// events, and a fork has its parent's.
		if w.ForkOfID != 0 || here.ForkOfID != 0 || !gone && !a.existing[w.ID] || !a.ev.cutoff.IsZero() && !w.CreatedAt.After(a.ev.cutoff) {
			continue
		}
		set := entity.AccountImportWorkspaceSettings{ID: id, UpdatedAt: here.UpdatedAt}
		var comes, stays []string
		setting := func(says string, same, untouched bool, take func()) {
			switch {
			case gone || !same && !untouched:
				stays = append(stays, says)
			case !same:
				take()
				comes = append(comes, says)
			}
		}
		if n := importedNotifications(w.Notifications); len(notified(n)) > 0 {
			mine := notified(here.Notifications)
			setting("notifications ("+strings.Join(notified(n), ", ")+")", reflect.DeepEqual(mine, notified(n)), len(mine) == 0, func() { set.Notifications = n })
		}
		if c := w.ClearContextDefault; c != nil && !*c {
			setting("Clear context before each task off", !here.ClearContextDefault, true, func() { set.ClearContextDefault = c })
		}
		if s := w.InputSendDelaySeconds; s != nil && validInputSendDelaySeconds[*s] && *s != defaultInputSendDelaySeconds {
			setting(fmt.Sprintf("message send delay %d seconds", *s), here.InputSendDelaySeconds == *s, here.InputSendDelaySeconds == defaultInputSendDelaySeconds, func() { set.InputSendDelaySeconds = s })
		}
		switch {
		case gone && len(stays) > 0:
			a.skip("%s: left out, as %s", strings.Join(stays, ", "), unknown)
		case len(stays) > 0:
			a.skip("workspace %q keeps what you set here, not the file's %s", here.Name, strings.Join(stays, ", "))
		}
		if len(comes) == 0 {
			continue
		}
		if !isSupervisor(w) {
			// It was counted as left as it is.
			a.n.Unchanged--
		}
		a.n.CompletedWorkspaces = append(a.n.CompletedWorkspaces, fmt.Sprintf("%q: %s", here.Name, strings.Join(comes, ", ")))
		a.rows.WorkspaceSettings = append(a.rows.WorkspaceSettings, set)
	}
}

// importedNotifications are s as a workspace keeps them, nil for none.
func importedNotifications(s *entity.AccountExportNotifications) *entity.NotificationSettings {
	if s == nil {
		return nil
	}
	out := &entity.NotificationSettings{
		TaskCreated: s.TaskCreated, TaskStatusUpdated: s.TaskStatusUpdated, TaskReceivedMessage: s.TaskReceivedMessage,
		WorkspaceArchived: s.WorkspaceArchived, WorkspaceUnarchived: s.WorkspaceUnarchived, AgentNeedsInput: s.AgentNeedsInput, Channels: []string{},
	}
	if s.Email {
		out.Channels = []string{entity.NotificationEmail}
	}
	return out
}

// notified are what s notifies of, named as the settings page does, and by
// what; none when it notifies of nothing, as a new workspace.
func notified(s *entity.NotificationSettings) []string {
	if s == nil {
		return nil
	}
	var out []string
	for _, e := range []struct {
		on   bool
		says string
	}{
		{s.TaskCreated, "Task Created"}, {s.TaskStatusUpdated, "Status Update"}, {s.TaskReceivedMessage, "New Message"},
		{s.WorkspaceArchived, "Workspace Archived"}, {s.WorkspaceUnarchived, "Workspace Unarchived"}, {s.AgentNeedsInput, "Agent Needs You"},
	} {
		if e.on {
			out = append(out, e.says)
		}
	}
	if len(out) == 0 {
		return nil
	}
	for _, channel := range s.Channels {
		if channel == entity.NotificationEmail {
			return append(out, "by email")
		}
	}
	return append(out, "by no email")
}
