// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/addon/apitest"
	view "github.com/agentrq/agentrq/backend/internal/data/view/api"
	"github.com/agentrq/agentrq/backend/internal/service/auth"
	"github.com/mustafaturan/monoflake"
)

// onSQLiteAndPostgres runs fn against the app on SQLite, and on Postgres when
// AGENTRQ_TEST_POSTGRES_DSN names one.
func onSQLiteAndPostgres(t *testing.T, fn func(t *testing.T, c *apitest.Checker)) {
	appOnSQLiteAndPostgres(t, func(t *testing.T, a *App, signIn func(*http.Request)) {
		fn(t, apitest.New(t, a.server.(http.Handler), signIn, "../../openapi.yaml"))
	})
}

// appOnSQLiteAndPostgres is onSQLiteAndPostgres for a test that needs the app
// itself: its database, or requests sent at the same moment.
func appOnSQLiteAndPostgres(t *testing.T, fn func(t *testing.T, a *App, signIn func(*http.Request))) {
	for name, use := range configDatabases(t) {
		t.Run(name, func(t *testing.T) {
			use(t)
			a := newTestApp(t, keepingAccounts(t), signingIn(t))
			if err := testAccounts().Create(a.db.Conn(t.Context()), addon.Account{ID: contractUser, Email: "contract@example.com", Name: "Contract"}); err != nil {
				t.Fatal(err)
			}
			token, err := auth.NewTokenService(auth.TokenConfig{APISecret: "acp-test-secret", MCPSecret: "acp-test-secret"}).
				CreateToken(monoflake.ID(contractUser).String(), monoflake.ID(contractUser).String(), "contract@example.com", "Contract", "")
			if err != nil {
				t.Fatal(err)
			}
			fn(t, a, func(r *http.Request) { r.AddCookie(&http.Cookie{Name: "at", Value: token}) })
		})
	}
}

// A change to a workspace names what it changes: a settings page and the web
// app's WebMCP tool send only what was given, and a rename must not empty the
// mission.
func TestAWorkspaceChangeKeepsWhatItLeavesOut(t *testing.T) {
	onSQLiteAndPostgres(t, checkAWorkspaceChangeKeepsWhatItLeavesOut)
}

func checkAWorkspaceChangeKeepsWhatItLeavesOut(t *testing.T, c *apitest.Checker) {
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
		// The settings page sends an older server the whole form, and
		// tells one from another by this.
		if !got.UpdatesKeepOmitted {
			t.Fatal("the read does not say that an update keeps what it leaves out")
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
		"autoAllowedTools": []string{}, "notificationSettings": map[string]any{"taskCreated": false, "channels": []string{}},
	})); got != emptied {
		t.Fatalf("after emptying: %+v, want %+v", got, emptied)
	}
}

// Each notification switch is a setting of its own on the page: one left out
// stays as stored.
func TestANotificationSwitchLeftOutStays(t *testing.T) {
	onSQLiteAndPostgres(t, func(t *testing.T, c *apitest.Checker) {
		id := field(t, c.Expect(http.StatusCreated, http.MethodPost, "/workspaces", map[string]any{
			"workspace": map[string]any{"name": "switches"},
		}), "workspace.id")
		change := func(fields map[string]any) view.NotificationSettings {
			t.Helper()
			c.Expect(http.StatusOK, http.MethodPatch, "/workspaces/"+id, map[string]any{
				"workspace": map[string]any{"notificationSettings": fields},
			})
			var got view.GetWorkspaceResponse
			if err := json.Unmarshal(c.Expect(http.StatusOK, http.MethodGet, "/workspaces/"+id, nil), &got); err != nil {
				t.Fatal(err)
			}
			if got.Workspace.NotificationSettings == nil {
				t.Fatal("no notification settings")
			}
			return *got.Workspace.NotificationSettings
		}
		check := func(got, want view.NotificationSettings) {
			t.Helper()
			if !jsonEqual(t, got, want) {
				t.Fatalf("notification settings = %+v, want %+v", got, want)
			}
		}

		all := view.NotificationSettings{
			TaskCreated: true, TaskStatusUpdated: true, TaskReceivedMessage: true,
			WorkspaceArchived: true, WorkspaceUnarchived: true, AgentNeedsInput: true, Channels: []string{"email"},
		}
		check(change(map[string]any{
			"taskCreated": true, "taskStatusUpdated": true, "taskReceivedMessage": true,
			"workspaceArchived": true, "workspaceUnarchived": true, "agentNeedsInput": true, "channels": []string{"email"},
		}), all)

		want := all
		want.TaskReceivedMessage = false
		check(change(map[string]any{"taskReceivedMessage": false}), want)
		check(change(map[string]any{}), want)

		want.Channels = []string{}
		check(change(map[string]any{"channels": []string{}}), want)

		want.TaskCreated, want.TaskStatusUpdated, want.WorkspaceArchived = false, false, false
		want.WorkspaceUnarchived, want.AgentNeedsInput = false, false
		check(change(map[string]any{
			"taskCreated": false, "taskStatusUpdated": false, "workspaceArchived": false,
			"workspaceUnarchived": false, "agentNeedsInput": false,
		}), want)
	})
}

func jsonEqual(t *testing.T, a, b any) bool {
	t.Helper()
	x, err := json.Marshal(a)
	if err != nil {
		t.Fatal(err)
	}
	y, err := json.Marshal(b)
	if err != nil {
		t.Fatal(err)
	}
	return string(x) == string(y)
}
