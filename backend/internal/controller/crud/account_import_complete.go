// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"fmt"
	"reflect"
	"strings"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
)

// completes is whether the file is the account's first to say what tasks start
// and how workspaces are set. Only then is a gap here one that an older file
// left: after it, what is empty or off here is so because a person wants it.
func (a *accountImport) completes() bool {
	return a.file.HasEvents && a.ev.cutoff.IsZero()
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
	if !publishes || !a.completes() || a.cutoff.IsZero() || here.Starts || isOver(here.Status) {
		return false
	}
	what := fmt.Sprintf("task %q", here.Title)
	why := ""
	switch {
	case isOver(t.Status):
		why = "it is finished on the old server"
	case here.UpdatedAt.After(a.state.Last.ImportedAt):
		why = "it was changed here since you imported it"
	case len(a.n.CompletedTasks) == entity.AccountImportMaxCompleted:
		why = fmt.Sprintf("an import completes up to %d tasks", entity.AccountImportMaxCompleted)
	}
	flow := a.ev.flows[t.WorkflowID]
	if why == "" {
		t.Status = here.Status
		if a.linkTask(what, &t); t.EventID == 0 {
			// It said so, unless the file has no such event: nothing is lost.
			return false
		}
		text, ok := a.show("", t.EventID)
		if ok {
			// What follows the task's own text, which stands here alone.
			a.completedTexts = append(a.completedTexts, strings.TrimSpace(text))
			a.n.CompletedTasks = append(a.n.CompletedTasks, a.starts(here, t, flow))
			a.rows.TaskStarts = append(a.rows.TaskStarts, entity.AccountImportTaskStart{
				ID: t.ID, CompletionTriggerType: t.CompletionTriggerType, EventID: t.EventID, WorkflowID: t.WorkflowID, WorkflowDepth: t.WorkflowDepth, FromEventID: t.FromEventID,
			})
			return true
		}
		why = tooMuchText
	}
	a.skip("what %s starts when it is done is left out: %s", what, why)
	return false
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
// workspace that cannot be told.
func (a *accountImport) completeWorkspaces(workspaces []entity.AccountExportWorkspace) {
	if !a.completes() {
		return
	}
	done := map[int64]bool{}
	for _, w := range workspaces {
		id := a.dest[w.ID]
		here := a.accountWorkspaces[id]
		unknown, gone := a.unplaced[w.ID]
		gone = gone && a.old(w.CreatedAt)
		// A new one came in with its settings, and a fork has its parent's.
		if w.ForkOfID != 0 || here.ForkOfID != 0 || done[id] || !gone && !a.existing[w.ID] {
			continue
		}
		done[id] = !gone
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
