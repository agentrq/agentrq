// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package servertest

import (
	"net/http"
	"strings"
	"testing"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/internal/data/model"
)

const archivedRefusal = "workspace is archived and read-only"

// Every change to an archived workspace's settings or tasks is refused with
// the reason, on the REST API and on CoreMCP, and changes nothing.
func TestAnArchivedWorkspaceRefusesChangesWithTheReason(t *testing.T) {
	const archived, active, open, scheduled, elsewhereTask = 100, 101, 200, 201, 202
	const me = addon.RootAccountID
	s := Start(t, Options{})
	s.AddUser(me, "root")
	s.AddWorkspace(archived, me, "old")
	s.AddWorkspace(active, me, "new")
	for _, k := range []model.Task{
		{ID: open, WorkspaceID: archived, Status: "notstarted", Assignee: "human"},
		{ID: scheduled, WorkspaceID: archived, Status: "cron", Assignee: "agent", CronSchedule: "0 9 * * *"},
		{ID: elsewhereTask, WorkspaceID: active, Status: "notstarted", Assignee: "human"},
	} {
		k.UserID, k.CreatedBy, k.Title = me, "human", "task"
		s.must(s.DB().Create(&k).Error)
	}
	w := "/workspaces/" + b62(archived)
	task := w + "/tasks/" + b62(open)
	if code, got := s.Call(me, http.MethodPost, w+"/archive", ""); code != http.StatusOK {
		t.Fatalf("archive: %d %s", code, got)
	}

	for _, c := range []struct{ method, path, body string }{
		{http.MethodPatch, w, `{"workspace":{"name":"renamed"}}`},
		{http.MethodPatch, w, `{"workspace":{"description":"d"}}`},
		{http.MethodPatch, w, `{"workspace":{"allowAllCommands":true}}`},
		{http.MethodPatch, w, `{"workspace":{"notificationSettings":{"taskCreated":true}}}`},
		{http.MethodPost, w + "/tasks", `{"task":{"title":"n","body":"n","assignee":"human","createdBy":"human"}}`},
		{http.MethodPost, task + "/respond", `{"response":{"action":"text","text":"x"}}`},
		{http.MethodPost, task + "/fork", `{"messageId":"` + b62(1) + `"}`},
		{http.MethodPost, task + "/reply", `{"reply":{"text":"x"}}`},
		{http.MethodPatch, task + "/status", `{"status":{"value":"ongoing"}}`},
		{http.MethodPatch, task + "/order", `{"order":{"value":3}}`},
		{http.MethodPatch, task + "/assignee", `{"assignee":{"value":"agent"}}`},
		{http.MethodPatch, task + "/title", `{"title":{"value":"z"}}`},
		{http.MethodPatch, task + "/blockers", `{"addTaskIds":["` + b62(elsewhereTask) + `"]}`},
		{http.MethodPatch, task + "/workspace", `{"workspace":{"value":"` + b62(active) + `"}}`},
		{http.MethodPatch, "/workspaces/" + b62(active) + "/tasks/" + b62(elsewhereTask) + "/workspace", `{"workspace":{"value":"` + b62(archived) + `"}}`},
		{http.MethodPatch, task + "/allow_all", `{"allowAllCommands":true}`},
		{http.MethodPut, w + "/tasks/" + b62(scheduled) + "/scheduled", `{"task":{"title":"a","body":"b","assignee":"agent","cronSchedule":"0 8 * * *"}}`},
		{http.MethodPost, task + "/a2ui/actions", `{"messageId":"` + b62(1) + `","surfaceId":"s","sourceComponentId":"c","name":"a"}`},
		{http.MethodPost, task + "/messages/" + b62(1) + "/send", `{}`},
		{http.MethodPost, task + "/handoff", `{"agent":"claude"}`},
		{http.MethodDelete, task, ""},
	} {
		if code, got := s.Call(me, c.method, c.path, c.body); code != http.StatusConflict || !strings.Contains(got, archivedRefusal) {
			t.Errorf("%s %s %s = %d %s, want 409 with the reason", c.method, c.path, c.body, code, got)
		}
	}

	supervisor := s.coreAgent(me)
	for _, c := range []struct {
		tool, action string
		payload      map[string]any
	}{
		{"workspace", "update", map[string]any{"id": b62(archived), "name": "renamed"}},
		{"task", "create", map[string]any{"workspaceId": b62(archived), "title": "n", "body": "n", "assignee": "human"}},
	} {
		got := supervisor.send("tools/call", map[string]any{"name": c.tool, "arguments": map[string]any{"action": c.action, "payload": c.payload}})
		if !strings.Contains(got, `"isError":true`) || !strings.Contains(got, archivedRefusal) {
			t.Errorf("%s %s = %s, want the reason", c.tool, c.action, got)
		}
	}

	var ws model.Workspace
	s.must(s.DB().First(&ws, archived).Error)
	var tasks int64
	s.must(s.DB().Model(&model.Task{}).Where("workspace_id = ?", archived).Count(&tasks).Error)
	if ws.Name != "old" || ws.Description != "" || ws.AllowAllCommands || tasks != 2 {
		t.Errorf("the workspace changed: %q %q %v, %d tasks", ws.Name, ws.Description, ws.AllowAllCommands, tasks)
	}
	// Out of the archive the same rename works.
	if code, got := s.Call(me, http.MethodPost, w+"/unarchive", ""); code != http.StatusOK {
		t.Fatalf("unarchive: %d %s", code, got)
	}
	if code, got := s.Call(me, http.MethodPatch, w, `{"workspace":{"name":"renamed"}}`); code != http.StatusOK || !strings.Contains(got, `"renamed"`) {
		t.Errorf("rename after unarchive = %d %s", code, got)
	}
}
