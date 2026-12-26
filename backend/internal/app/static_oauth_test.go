// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/handler/oauthconsent/oauthconsenttest"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/agentrq/agentrq/backend/internal/service/auth"
	"github.com/mustafaturan/monoflake"
)

// On the mcp. host, where CoreMCP answers every other path, a person signs an
// app into one of their workspaces: the consent page lists them from the
// database, and the token is for the one chosen.
func TestStaticURLSignsInToTheChosenWorkspace(t *testing.T) {
	var keys auth.TokenConfig
	a := newTestApp(t, func(cfg *Config) {
		cfg.App.Domain = "agentrq.test"
		keys = auth.TokenConfig{APISecret: cfg.Auth.APIJWTSecret, MCPSecret: cfg.Auth.MCPJWTSecret}
	}, signingIn(t))
	repo := base.New(a.db)
	ctx := context.Background()
	const owner, other = int64(4_300_001), int64(4_300_002)
	const mine, second, archived, theirs = int64(4_300_010), int64(4_300_011), int64(4_300_012), int64(4_300_013)
	for id, email := range map[int64]string{owner: "owner@example.com", other: "other@example.com"} {
		if _, err := repo.CreateUser(ctx, model.User{ID: id, Email: email}); err != nil {
			t.Fatal(err)
		}
	}
	gone := time.Now()
	for _, ws := range []model.Workspace{
		{ID: mine, UserID: owner, Name: "Mine"}, {ID: second, UserID: owner, Name: "Second"},
		{ID: archived, UserID: owner, Name: "Archived", ArchivedAt: &gone}, {ID: theirs, UserID: other, Name: "Theirs"},
	} {
		if _, err := repo.CreateWorkspace(ctx, ws); err != nil {
			t.Fatal(err)
		}
	}
	tokens := auth.NewTokenService(keys)
	session, err := tokens.CreateToken(monoflake.ID(owner).String(), "owner@example.com", "", "")
	if err != nil {
		t.Fatal(err)
	}
	h := a.server.(http.Handler)
	get := httptest.NewRequest(http.MethodGet, "/mcp/workspace/oauth2/authorize?redirect_uri=cursor://callback", nil)
	get.Host = "mcp.agentrq.test"
	get.AddCookie(&http.Cookie{Name: "at", Value: session})

	page := httptest.NewRecorder()
	h.ServeHTTP(page, get)
	for name, want := range map[string]bool{"Mine": true, "Second": true, "Archived": false, "Theirs": false} {
		if got := strings.Contains(page.Body.String(), "<strong>"+name+"</strong>"); got != want {
			t.Errorf("the page offers %s: %v, want %v", name, got, want)
		}
	}
	for _, id := range []int64{archived, theirs} {
		if w := oauthconsenttest.AllowWorkspace(h, get, monoflake.ID(id).String()); w.Code != http.StatusBadRequest {
			t.Errorf("choosing %d answered %d, want 400", id, w.Code)
		}
	}

	w := oauthconsenttest.AllowWorkspace(h, get, monoflake.ID(second).String())
	loc, err := url.Parse(w.Header().Get("Location"))
	if err != nil || loc.Query().Get("code") == "" {
		t.Fatalf("Allow answered %d to %q", w.Code, w.Header().Get("Location"))
	}
	form := url.Values{"grant_type": {"authorization_code"}, "code": {loc.Query().Get("code")}}
	post := httptest.NewRequest(http.MethodPost, "/mcp/workspace/oauth2/token", strings.NewReader(form.Encode()))
	post.Host = get.Host
	post.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	replay := post.Clone(ctx)
	replay.Body = io.NopCloser(strings.NewReader(form.Encode()))
	w = httptest.NewRecorder()
	h.ServeHTTP(w, post)
	again := httptest.NewRecorder()
	if h.ServeHTTP(again, replay); again.Code != http.StatusUnauthorized {
		t.Errorf("the code worked twice: %d", again.Code)
	}
	var got struct {
		AccessToken string `json:"access_token"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatalf("token answered %d %q", w.Code, w.Body.String())
	}
	claims, err := tokens.ValidateToken(got.AccessToken)
	if err != nil || claims.WorkspaceID != monoflake.ID(second).String() || claims.Subject != monoflake.ID(owner).String() {
		t.Errorf("the token is for %+v (%v)", claims, err)
	}
}
