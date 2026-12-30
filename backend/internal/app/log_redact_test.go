// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mustafaturan/monoflake"
	"github.com/rs/zerolog"
	zlog "github.com/rs/zerolog/log"

	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/service/auth"
	svclog "github.com/agentrq/agentrq/backend/internal/service/log"
)

// Through the real router, a log follows a session and a file by their marks,
// and holds no session id, unlisted header, query or file link.
func TestTheLogHoldsFewerHeadersAndAddresses(t *testing.T) {
	var log lockedLog
	old := zlog.Logger
	t.Cleanup(func() { zlog.Logger = old })
	zlog.Logger = zerolog.New(&log)
	a := newTestApp(t, func(cfg *Config) { cfg.InTest = true }, keepingAccounts(t))

	repo, ctx := testRepo(a), context.Background()
	const user, ws = int64(4_330_001), int64(4_330_002)
	if _, err := repo.CreateUser(ctx, model.User{ID: user, Email: "log@example.com", Name: "Log"}); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.CreateWorkspace(ctx, model.Workspace{ID: ws, UserID: user, Name: "Log"}); err != nil {
		t.Fatal(err)
	}
	token, err := auth.NewTokenService(auth.TokenConfig{APISecret: "acp-test-secret", MCPSecret: "acp-test-secret"}).
		CreateMCPToken(monoflake.ID(user).String(), "", monoflake.ID(ws).String(), "access")
	if err != nil {
		t.Fatal(err)
	}
	const url = "http://localhost/mcp/workspace"
	session := mcpHostOpen(t, a, url, token, true)

	unlisted := func(r *http.Request) {
		r.Header.Set("Mcp-Session-Id", session)
		r.Header.Set("X-Proxy-Assertion", "kept-out-header")
		r.Header.Set("Referer", "https://example.com/?code=kept-out-query")
	}
	asRequest(a, http.MethodPost, "/mcp/workspace?token="+token,
		`{"jsonrpc":"2.0","method":"notifications/claude/channel/permission_request","params":{"request_id":"abcde","tool_name":"Bash"}}`, unlisted)
	asRequest(a, http.MethodPost, "/mcp", `{}`, unlisted)

	const file = "w-00000000001/00000000002/00000000003"
	// It is there: a 404 is not logged.
	onDisk := filepath.Join(os.Getenv("AGENTRQ_STORAGE_DIR"), "artifacts", filepath.FromSlash(file))
	if err := os.MkdirAll(filepath.Dir(onDisk), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(onDisk, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	asRequest(a, http.MethodGet, "/storage/artifacts/"+file, "", nil)
	asRequest(a, http.MethodGet, "/api/v1/workspaces/00000000001/tasks/00000000002/attachments/00000000003", "", nil)

	out := log.String()
	for name, secret := range map[string]string{
		"the session id":     session,
		"the token":          token,
		"an unlisted header": "kept-out-header",
		"a referrer's query": "kept-out-query",
		"a file's link":      file,
		"an attachment's id": "attachments/00000000003",
	} {
		if strings.Contains(out, secret) {
			t.Errorf("the log holds %s", name)
		}
	}
	mark := svclog.Mark(session)
	for _, want := range []string{
		`"h_mcp-session-id":"` + mark + `"`,
		`"session_id":"` + mark + `"`,
		`"h_x-proxy-assertion":"[REDACTED]"`,
		`"message":"MCP call"`,
		`"message":"CoreMCP call"`,
		"/storage/artifacts/" + svclog.Mark(file),
		"/attachments/" + svclog.Mark("00000000003"),
	} {
		if !strings.Contains(out, want) {
			t.Errorf("the log lacks %s", want)
		}
	}
	// Both lines of a request, the router's and Fiber's, hold the mark.
	if n := strings.Count(out, "/storage/artifacts/"+svclog.Mark(file)); n != 2 {
		t.Errorf("the file's mark is on %d lines, want 2", n)
	}
}

// stuckFiles is a store whose files can be read and written but not removed.
type stuckFiles struct{ *memFiles }

func (stuckFiles) Delete(string) error { return errors.New("read-only store") }

// The move of a team skill file names one that is a public link by its mark.
func TestATeamSkillMoveMarksAFileLink(t *testing.T) {
	const key = "u-00000000001/skill-00000000002/00000000003"
	log := captureLog(t)
	if !moveTeamSkillFile(key, stuckFiles{newMemFiles(map[string]string{key: "A"})}, newMemFiles(nil)) {
		t.Fatal("not moved")
	}
	if out := log.String(); strings.Contains(out, key) || !strings.Contains(out, `"key":"`+svclog.Mark(key)+`"`) {
		t.Errorf("log = %s", out)
	}
}
