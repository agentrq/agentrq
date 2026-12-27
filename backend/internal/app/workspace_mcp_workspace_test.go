// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/internal/data/model"
)

func TestWorkspaceMCP_Workspace(t *testing.T) {
	env := newPinEnv(t, "claude-code")
	// One task in each status the statistics count, but two completed, and
	// one in a status they leave out.
	for status, n := range map[string]int{"notstarted": 1, "ongoing": 1, "completed": 2, "rejected": 1, "blocked": 1, "cron": 1} {
		for range n {
			task := map[string]any{"title": status, "body": "Counted"}
			// A task is scheduled when it is made, never by its status.
			if status == "cron" {
				task["cronSchedule"] = "0 9 * * *"
			}
			id := monoflake.ID(env.create(t, task)).String()
			if status != "notstarted" && status != "cron" {
				if text, refused := env.agent.tool("task", "updateStatus", map[string]any{"taskId": id, "status": status}); refused {
					t.Fatal(text)
				}
			}
		}
	}
	want := "Workspace: Pins\nDescription: The pinned workspace\n\nTask Statistics:\n- Not Started: 1\n- Ongoing: 1\n- Completed: 2\n- Rejected: 1\n- Blocked: 1"
	if text, refused := env.agent.tool("workspace", "get", nil); text != want || refused {
		t.Errorf("get answered\n%s\n(refused: %v), want\n%s", text, refused, want)
	}

	if text, refused := env.agent.tool("workspace", "publishEvent", map[string]any{"name": "nope", "payload": "x"}); text != `failed to publish event: event "nope" not found` || !refused {
		t.Errorf("publishEvent of no event answered %q (refused: %v)", text, refused)
	}
}

// Once publishEvent answers, every task the event sets off is stored, its
// triggers' and its workflow's: nothing is left for a stop of the server to
// lose. One that cannot be published makes nothing, and says so.
func TestWorkspaceMCP_PublishEventStoresItsTasks(t *testing.T) {
	env := newPinEnv(t, "claude-code")
	ctx := context.Background()
	const eventID, workflowID, runID int64 = 4_300_001, 4_300_002, 4_300_003
	if _, err := env.repo.CreateEvent(ctx, model.Event{ID: eventID, UserID: pinUserID, Name: "built"}); err != nil {
		t.Fatal(err)
	}
	for id := range int64(3) {
		if _, err := env.repo.CreateEventTrigger(ctx, model.EventTrigger{ID: 4_300_010 + id, EventID: eventID, UserID: pinUserID, WorkspaceID: pinWorkspaceID, Title: "triggered", Assignee: "human"}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := env.repo.CreateWorkflow(ctx, model.Workflow{ID: workflowID, UserID: pinUserID, Name: "flow", StartEventID: eventID}); err != nil {
		t.Fatal(err)
	}
	if _, err := env.repo.CreateWorkflowStep(ctx, model.WorkflowStep{ID: 4_300_020, WorkflowID: workflowID, EventID: eventID, UserID: pinUserID, WorkspaceID: pinWorkspaceID, Title: "step", Body: "{{EVENT_PAYLOAD}}", Assignee: "human"}, func([]model.WorkflowStep) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if _, err := env.repo.CreateTask(ctx, model.Task{ID: runID, WorkspaceID: pinWorkspaceID, UserID: pinUserID, Status: "ongoing", Assignee: "agent", Title: "run", WorkflowID: workflowID, WorkflowDepth: 1}); err != nil {
		t.Fatal(err)
	}
	made := func(title string) (tasks []model.Task) {
		if err := env.app.db.Conn(ctx).Where("title = ?", title).Find(&tasks).Error; err != nil {
			t.Fatal(err)
		}
		return tasks
	}
	publish := map[string]any{"name": "built", "payload": "green", "taskId": monoflake.ID(runID).String()}

	if text, refused := env.agent.tool("workspace", "publishEvent", publish); refused {
		t.Fatal(text)
	}
	steps := made("step")
	if len(made("triggered")) != 3 || len(steps) != 1 || steps[0].Body != "green" || steps[0].WorkflowID != workflowID || steps[0].WorkflowDepth != 2 {
		t.Errorf("made %d triggered tasks and the steps %+v", len(made("triggered")), steps)
	}

	if err := env.app.db.Conn(ctx).Migrator().DropTable(&model.EventTrigger{}); err != nil {
		t.Fatal(err)
	}
	want := `failed to publish event: event "built" could not be published and nothing was made of it; publish it again`
	if text, refused := env.agent.tool("workspace", "publishEvent", publish); text != want || !refused {
		t.Errorf("answered %q (refused: %v)", text, refused)
	}
	if n := len(made("step")); n != 1 {
		t.Errorf("a refused publish made %d steps", n-1)
	}
}

func TestWorkspaceMCP_Memory(t *testing.T) {
	env := newPinEnv(t, "claude-code")
	for _, c := range []struct {
		action  string
		payload map[string]any
		want    string
		refused bool
	}{
		{"load", nil, `No memory saved under "memory.md" yet. Use memory save to write one.`, false},
		{"save", map[string]any{"name": "deploys.md", "content": "Deploy on Fridays.\n"}, `Saved "deploys.md" (19 bytes), now at version 1.`, false},
		{"save", map[string]any{"name": "deploys.md", "content": "Deploy on Mondays.\n"}, `memory "deploys.md" already exists. Load it, merge your change into what is there, and save with the version load shows.`, true},
		{"load", map[string]any{"name": "deploys.md"}, "Deploy on Fridays.\n\nVersion 1: send \"version\": 1 with memory save.", false},
		{"save", map[string]any{"name": "deploys.md", "content": "Deploy on Mondays.\n", "version": 1}, `Saved "deploys.md" (19 bytes), now at version 2.`, false},
		{"save", map[string]any{"name": "deploys.md", "content": "Deploy on Sundays.\n", "version": 1}, `memory "deploys.md" has changed since version 1, probably saved by another agent. Load it again, merge your change into what is there now, and save with the new version.`, true},
		{"delete", map[string]any{"name": "deploys.md"}, `Deleted "deploys.md".`, false},
		{"delete", map[string]any{"name": "deploys.md"}, `No memory was stored under "deploys.md"; nothing to delete.`, false},
	} {
		if text, refused := env.agent.tool("memory", c.action, c.payload); text != c.want || refused != c.refused {
			t.Errorf("memory %s %v answered %q (refused: %v), want %q (refused: %v)", c.action, c.payload, text, refused, c.want, c.refused)
		}
	}
}

// An archived workspace's agent reads its tasks and memory, and changes
// neither.
func TestWorkspaceMCP_ArchivedWorkspace(t *testing.T) {
	archived := time.Now()
	env := newPinEnv(t, "claude-code", func(w *model.Workspace) { w.ArchivedAt = &archived })
	const taskID int64 = 4_200_020
	if _, err := env.repo.CreateTask(context.Background(), model.Task{ID: taskID, WorkspaceID: pinWorkspaceID, UserID: pinUserID, CreatedBy: "human", Assignee: "agent", Status: "notstarted", Title: "Archived", Body: "Left as it was"}); err != nil {
		t.Fatal(err)
	}
	id := monoflake.ID(taskID).String()

	for _, c := range []struct {
		action  string
		payload map[string]any
	}{
		{"create", map[string]any{"title": "New", "body": "Not here"}},
		{"updateStatus", map[string]any{"taskId": id, "status": "ongoing"}},
		{"reply", map[string]any{"taskId": id, "text": "Hello"}},
	} {
		if text, refused := env.agent.tool("task", c.action, c.payload); text != "workspace is archived and read-only" || !refused {
			t.Errorf("%s answered %q (refused: %v)", c.action, text, refused)
		}
	}
	if got := env.row(t, taskID).Status; got != "notstarted" {
		t.Errorf("status %q, want notstarted", got)
	}
	if ms, err := env.repo.ListMessages(context.Background(), taskID); err != nil || len(ms) != 0 {
		t.Errorf("%d messages (%v), want none", len(ms), err)
	}

	if text, refused := env.agent.tool("task", "get", map[string]any{"taskId": id}); text != "Task details:\nID: "+id+"\nStatus: notstarted\nDetails: Left as it was" || refused {
		t.Errorf("get answered %q (refused: %v)", text, refused)
	}
	if text, refused := env.agent.tool("memory", "save", map[string]any{"name": "notes.md", "content": "Kept"}); text != `failed to save memory "notes.md": workspace is archived and read-only` || !refused {
		t.Errorf("memory save answered %q (refused: %v)", text, refused)
	}
	if text, refused := env.agent.tool("memory", "load", map[string]any{"name": "notes.md"}); refused {
		t.Errorf("memory load answered %q (refused)", text)
	}
}

// The statistics count every task, not only the newest 100.
func TestWorkspaceMCP_WorkspaceCountsEveryTask(t *testing.T) {
	env := newPinEnv(t, "claude-code")
	old := time.Now().Add(-time.Hour)
	for i := range int64(102) {
		status, at := "notstarted", time.Now()
		if i == 0 {
			status, at = "ongoing", old
		}
		if _, err := env.repo.CreateTask(context.Background(), model.Task{ID: 4_300_000 + i, CreatedAt: at, WorkspaceID: pinWorkspaceID, UserID: pinUserID, CreatedBy: "human", Assignee: "agent", Status: status, Title: "Counted", Body: "Counted"}); err != nil {
			t.Fatal(err)
		}
	}
	want := "Task Statistics:\n- Not Started: 101\n- Ongoing: 1\n"
	if text, refused := env.agent.tool("workspace", "get", nil); !strings.Contains(text, want) || refused {
		t.Errorf("get answered\n%s\n(refused: %v), want it to hold\n%s", text, refused, want)
	}
}
