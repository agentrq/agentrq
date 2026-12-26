// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/internal/controller/mcp"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/agentrq/agentrq/backend/internal/service/auth"
)

// A supervisor's fork works across the account as itself, with a token that
// ends at its merge, when what it delegated becomes its parent's.
func TestASupervisorsForkWorksAsItselfUntilItIsMerged(t *testing.T) {
	a := newTestApp(t, signingIn(t))
	repo := base.New(a.db)
	ctx := context.Background()
	const user, sup, fork, api = int64(4_320_001), int64(4_320_002), int64(4_320_003), int64(4_320_004)
	if _, err := repo.CreateUser(ctx, model.User{ID: user, Email: "fork@example.com", Name: "Fork"}); err != nil {
		t.Fatal(err)
	}
	for _, w := range []model.Workspace{
		{ID: sup, UserID: user, Name: "supervisor"},
		{ID: fork, UserID: user, Name: "night-shift", ForkOfID: sup},
		{ID: api, UserID: user, Name: "api"},
	} {
		if _, err := repo.CreateWorkspace(ctx, w); err != nil {
			t.Fatal(err)
		}
	}
	tokens := auth.NewTokenService(auth.TokenConfig{APISecret: "acp-test-secret", MCPSecret: "acp-test-secret"})
	userID := monoflake.ID(user).String()
	launch := func(ws int64) string {
		t.Helper()
		token, err := tokens.CreateSupervisorLaunchToken(userID, monoflake.ID(ws).String())
		if err != nil {
			t.Fatal(err)
		}
		return token
	}
	const core = "http://localhost/mcp"
	status := func(token string) int {
		t.Helper()
		code, _, _ := staticMCPPost(a, core, token, "", `{"jsonrpc":"2.0","id":1,"method":"ping"}`)
		return code
	}
	for ws, want := range map[int64]int{sup: http.StatusOK, fork: http.StatusOK, api: http.StatusUnauthorized} {
		if got := status(launch(ws)); got != want {
			t.Errorf("a launch token of workspace %d = %d, want %d", ws, got, want)
		}
	}

	// The one task there is, and which workspace it is put down to.
	putDownTo := func() int64 {
		t.Helper()
		var task model.Task
		if err := a.db.Conn(ctx).Where("workspace_id = ?", api).Take(&task).Error; err != nil {
			t.Fatal(err)
		}
		return task.CreatedByWorkspaceID
	}
	if _, _, body := staticMCPPost(a, core, launch(fork), "", fmt.Sprintf(
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"task","arguments":{"action":"create","payload":{"workspaceId":%q,"title":"T","body":"go","assignee":"agent"}}}}`,
		monoflake.ID(api).String())); strings.Contains(body, `"isError":true`) {
		t.Fatalf("task create = %s", body)
	}
	if by := putDownTo(); by != fork {
		t.Errorf("the fork's task is put down to %d, want the fork %d", by, fork)
	}

	// Its agent runs the account-wide server's tools without asking.
	servers := a.questions.(*mcp.Manager)
	for ws, want := range map[int64]bool{sup: true, fork: true, api: false} {
		if got := servers.Get(ws, userID).Supervisor(ctx); got != want {
			t.Errorf("workspace %d is a supervisor: %v, want %v", ws, got, want)
		}
	}

	req := httptest.NewRequest(http.MethodPost, "http://localhost/api/v1/workspaces/"+monoflake.ID(fork).String()+"/merge", strings.NewReader("{}"))
	req.Header.Set("Content-Type", "application/json")
	req.AddCookie(&http.Cookie{Name: "at", Value: newTestToken(t, tokens, userID)})
	rec := httptest.NewRecorder()
	a.server.(http.Handler).ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("merge = %d %s", rec.Code, rec.Body)
	}
	if got := status(launch(fork)); got != http.StatusUnauthorized {
		t.Errorf("the merged fork's token = %d, want 401 at once", got)
	}
	if by := putDownTo(); by != sup {
		t.Errorf("the merged fork's task is put down to %d, want its parent %d", by, sup)
	}
}
