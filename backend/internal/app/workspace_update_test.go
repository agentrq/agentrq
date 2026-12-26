// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"encoding/json"
	"net/http"
	"testing"

	view "github.com/agentrq/agentrq/backend/internal/data/view/api"
)

// A change to a workspace names what it changes: the web app's WebMCP tool
// sends only what it was given, and a rename must not empty the mission.
func TestAWorkspaceChangeKeepsWhatItLeavesOut(t *testing.T) {
	c := newContractChecker(t)
	id := field(t, c.Expect(http.StatusCreated, http.MethodPost, "/workspaces", map[string]any{
		"workspace": map[string]any{"name": "before", "description": "the mission"},
	}), "workspace.id")

	change := func(fields map[string]any) view.Workspace {
		t.Helper()
		c.Expect(http.StatusOK, http.MethodPatch, "/workspaces/"+id, map[string]any{"workspace": fields})
		var got view.GetWorkspaceResponse
		if err := json.Unmarshal(c.Expect(http.StatusOK, http.MethodGet, "/workspaces/"+id, nil), &got); err != nil {
			t.Fatal(err)
		}
		return got.Workspace
	}
	type settings struct {
		name, mission, note, directory string
		allowAll, clearContext         bool
		sendDelay                      int
		tools                          int
		taskCreated, hasNotifications  bool
	}
	read := func(w view.Workspace) settings {
		s := settings{
			name: w.Name, mission: w.Description, note: w.SelfLearningLoopNote, directory: w.WorkingDirectory,
			allowAll: w.AllowAllCommands, clearContext: w.ClearContextDefault,
			sendDelay: w.InputSendDelaySeconds, tools: len(w.AutoAllowedTools),
		}
		if n := w.NotificationSettings; n != nil {
			s.hasNotifications, s.taskCreated = true, n.TaskCreated
		}
		return s
	}

	all := settings{
		name: "before", mission: "the mission", note: "the note", directory: "/srv/project",
		allowAll: true, clearContext: true, sendDelay: 5, tools: 1, taskCreated: true, hasNotifications: true,
	}
	if got := read(change(map[string]any{
		"name": "before", "description": "the mission", "selfLearningLoopNote": "the note",
		"workingDirectory": "/srv/project", "allowAllCommands": true, "clearContextDefault": true,
		"inputSendDelaySeconds": 5, "autoAllowedTools": []string{"Read"},
		"notificationSettings": map[string]any{"taskCreated": true, "channels": []string{"email"}},
	})); got != all {
		t.Fatalf("after setting everything: %+v, want %+v", got, all)
	}

	renamed := all
	renamed.name = "after"
	if got := read(change(map[string]any{"name": "after"})); got != renamed {
		t.Fatalf("after a rename: %+v, want %+v", got, renamed)
	}
	if got := read(change(map[string]any{})); got != renamed {
		t.Fatalf("after an empty change: %+v, want %+v", got, renamed)
	}

	// Sent empty is still how a setting is emptied.
	emptied := settings{name: "after", hasNotifications: true}
	if got := read(change(map[string]any{
		"description": "", "selfLearningLoopNote": "", "workingDirectory": "",
		"allowAllCommands": false, "clearContextDefault": false, "inputSendDelaySeconds": 0,
		"autoAllowedTools": []string{}, "notificationSettings": map[string]any{"channels": []string{}},
	})); got != emptied {
		t.Fatalf("after emptying: %+v, want %+v", got, emptied)
	}
}
