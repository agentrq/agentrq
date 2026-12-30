// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/service/auth"
)

// A workspace archived or unarchived where this server did not hear of it, as
// by another server of one database, is judged as it is now by every tool that
// writes.
func TestAnAgentGoesByTheWorkspaceAsItIsNow(t *testing.T) {
	const refusal = "workspace is archived and read-only"
	archived := func(t *testing.T, env *pinEnv, at *time.Time) {
		env.setWorkspace(t, func(w *model.Workspace) { w.ArchivedAt = at })
	}
	writes := func(id string) map[string]map[string]any {
		return map[string]map[string]any{
			"create":               {"title": "t", "body": "b"},
			"updateBody":           {"taskId": id, "body": "new"},
			"updateBlockerTaskIds": {"taskId": id, "removeTaskIds": []string{id}},
			"reply":                {"taskId": id, "text": "hi"},
			"updateStatus":         {"taskId": id, "status": "blocked"},
		}
	}
	now := time.Now()

	t.Run("archived elsewhere", func(t *testing.T) {
		env := newPinEnv(t, "claude-code")
		id := monoflake.ID(env.create(t, map[string]any{"title": "Before", "body": "b"})).String()
		archived(t, env, &now)
		for action, payload := range writes(id) {
			if text, refused := env.agent.tool("task", action, payload); !refused || text != refusal {
				t.Errorf("%s answered %q (refused: %v), want %q", action, text, refused, refusal)
			}
		}
	})

	t.Run("unarchived elsewhere, on a server built while archived", func(t *testing.T) {
		env := newPinEnv(t, "claude-code", func(w *model.Workspace) { w.ArchivedAt = &now })
		archived(t, env, nil)
		id := monoflake.ID(env.create(t, map[string]any{"title": "After", "body": "b"})).String()
		for _, action := range []string{"updateBody", "reply", "updateStatus"} {
			if text, refused := env.agent.tool("task", action, writes(id)[action]); refused {
				t.Errorf("%s was refused: %s", action, text)
			}
		}
	})
}

// Two servers of one Postgres: the workspace is archived, then unarchived, by
// the person on one, while the agent is connected to the other.
func TestAWorkspaceArchivedOnOneServerIsArchivedOnTheOther(t *testing.T) {
	usePostgres := configDatabases(t)["postgres"]
	if usePostgres == nil {
		t.Skip("AGENTRQ_TEST_POSTGRES_DSN is not set")
	}
	usePostgres(t)
	accounts, signIn := keepingAccounts(t), signingIn(t)
	agents, people := newTestApp(t, accounts, signIn), newTestApp(t, accounts, signIn)
	env := newPinEnvOn(t, agents, "claude-code")
	tokens := auth.NewTokenService(auth.TokenConfig{APISecret: "acp-test-secret", MCPSecret: "acp-test-secret"})
	token, err := tokens.CreateToken(monoflake.ID(pinUserID).String(), monoflake.ID(pinUserID).String(), "pins@example.com", "Pins", "")
	if err != nil {
		t.Fatal(err)
	}
	person := func(what string) {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, "http://localhost/api/v1/workspaces/"+monoflake.ID(pinWorkspaceID).String()+"/"+what, nil)
		req.AddCookie(&http.Cookie{Name: "at", Value: token})
		res := httptest.NewRecorder()
		people.Handler().ServeHTTP(res, req)
		if res.Code != http.StatusOK {
			t.Fatalf("%s answered %d %s", what, res.Code, res.Body)
		}
	}
	id := monoflake.ID(env.create(t, map[string]any{"title": "Before", "body": "b"})).String()
	writes := []struct {
		action  string
		payload map[string]any
	}{
		{"create", map[string]any{"title": "t", "body": "b"}},
		{"updateBody", map[string]any{"taskId": id, "body": "new"}},
		{"reply", map[string]any{"taskId": id, "text": "hi"}},
		{"updateStatus", map[string]any{"taskId": id, "status": "blocked"}},
	}

	person("archive")
	for _, w := range writes {
		if text, refused := env.agent.tool("task", w.action, w.payload); !refused || text != "workspace is archived and read-only" {
			t.Errorf("archived: %s answered %q (refused: %v)", w.action, text, refused)
		}
	}
	person("unarchive")
	for _, w := range writes {
		if text, refused := env.agent.tool("task", w.action, w.payload); refused {
			t.Errorf("unarchived: %s was refused: %s", w.action, text)
		}
	}
}
