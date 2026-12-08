// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/mustafaturan/monoflake"
	zlog "github.com/rs/zerolog/log"

	mcpctl "github.com/agentrq/agentrq/backend/internal/controller/mcp"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/extension"
	"github.com/agentrq/agentrq/backend/internal/handler/api"
	"github.com/agentrq/agentrq/backend/internal/service/auth"
	"github.com/agentrq/agentrq/backend/internal/service/config"
)

// Every block of the built-in config is read by core, by the service it
// configures, or by an edition: in the open-source edition the projects
// block alone is read by nothing, and the commercial edition reads it.
func TestUnreadBlocks(t *testing.T) {
	t.Setenv("ENV", "development")
	t.Chdir("../../cmd/server")
	svc, err := config.New()
	if err != nil {
		t.Fatal(err)
	}
	if got := unreadBlocks(svc, nil); !slices.Equal(got, []string{"projects"}) {
		t.Errorf("unread in the open-source edition: %v, want projects alone", got)
	}
	if got := unreadBlocks(svc, []string{"projects"}); len(got) != 0 {
		t.Errorf("unread by an edition reading projects: %v", got)
	}
	if got := unreadBlocks(nil, nil); got != nil {
		t.Errorf("unread without a config: %v", got)
	}
}

// The open-source server, whose registry is empty, starts with the
// built-in config's projects block, logs that it ignores it in one line,
// migrates no project table, and answers the projects routes 404.
func TestTheOpenSourceEditionStartsWithAProjectsBlock(t *testing.T) {
	if extension.Default().Edition() != extension.OpenSource {
		t.Skip("an edition is registered")
	}
	// New sets the server's logger up on stderr.
	logged, err := os.CreateTemp(t.TempDir(), "log")
	if err != nil {
		t.Fatal(err)
	}
	oldStderr, oldLogger := os.Stderr, zlog.Logger
	os.Stderr = logged
	a := newTestApp(t)
	os.Stderr = oldStderr
	t.Cleanup(func() { zlog.Logger = oldLogger })
	raw, err := os.ReadFile(logged.Name())
	if err != nil {
		t.Fatal(err)
	}

	var lines []string
	for _, l := range strings.Split(string(raw), "\n") {
		if strings.Contains(l, "ignored a config block nothing in this edition reads") {
			lines = append(lines, l)
		}
	}
	if len(lines) != 1 || !strings.Contains(lines[0], `"block":"projects"`) || !strings.Contains(lines[0], `"edition":"open-source"`) {
		t.Errorf("logged %q, want one line for the projects block", lines)
	}
	for _, m := range migratedModels() {
		if name := fmt.Sprintf("%T", m); strings.Contains(strings.ToLower(name), "project") || strings.Contains(strings.ToLower(name), "issue") {
			t.Errorf("migrates %s", name)
		}
	}
	for _, path := range []string{"/api/v1/teams/0nDSeWQZewW/projects", "/api/v1/teams/0nDSeWQZewW/issues/ENG-1"} {
		if code, body := signedInGet(t, a, path); code != http.StatusNotFound {
			t.Errorf("GET %s answered %d %s; want 404", path, code, body)
		}
	}
}

// The admin page lists the config blocks the running edition reads: the
// open-source edition's has no projects block, though the built-in config
// has one, and an edition that reads the block lists it.
func TestTheAdminConfigListsTheEditionsBlocks(t *testing.T) {
	listed := func(t *testing.T) []string {
		t.Helper()
		setConfigEnv(t)
		t.Setenv("AGENTRQ_SQLITE_DSN", filepath.Join(t.TempDir(), "agentrq.db"))
		cfg, err := Load(bundledConfig(t))
		if err != nil {
			t.Fatal(err)
		}
		defer cfg.DB.Close(context.Background())
		blocks, err := cfg.AppConfig.List(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		var keys []string
		for _, b := range blocks {
			keys = append(keys, b.Key)
		}
		return keys
	}
	if keys := listed(t); slices.Contains(keys, "projects") || !slices.Contains(keys, "teams") {
		t.Errorf("the open-source edition lists %v", keys)
	}
	withEdition(t, extension.Edition{Name: "probe", Blocks: []string{"projects"}})
	if keys := listed(t); !slices.Contains(keys, "projects") {
		t.Errorf("an edition reading projects lists %v", keys)
	}
}

// signedInGet is a signed-in GET of path on a's server.
func signedInGet(t *testing.T, a *App, path string) (int, string) {
	t.Helper()
	token, err := auth.NewTokenService(auth.TokenConfig{APISecret: "acp-test-secret", MCPSecret: "acp-test-secret"}).
		CreateToken(monoflake.ID(482467435371298817).String(), "oss@example.com", "OSS", "")
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodGet, "http://localhost"+path, nil)
	req.AddCookie(&http.Cookie{Name: "at", Value: token})
	rec := httptest.NewRecorder()
	a.server.(http.Handler).ServeHTTP(rec, req)
	body, _ := io.ReadAll(rec.Body)
	return rec.Code, string(body)
}

// withEdition registers e for the test; the registry is empty again after.
func withEdition(t *testing.T, e extension.Edition) {
	t.Helper()
	extension.Default().Register(e)
	t.Cleanup(func() { extension.Default().Register(extension.Edition{}) })
}

// quietLive is a live publisher that publishes nothing.
type quietLive struct{}

func (quietLive) Publish(context.Context, entity.CRUDEvent) bool { return false }
func (quietLive) TaskPublished(context.Context, model.Task)      {}

// A registered edition's routes are served on the signed-in router, and a
// workspace's server is handed to it when an agent connects.
func TestARegisteredEditionIsServed(t *testing.T) {
	var extended atomic.Int32
	withEdition(t, extension.Edition{Name: "probe", Build: func(extension.Core) (extension.Parts, error) {
		return extension.Parts{Serve: func(extension.Services) extension.Served {
			return extension.Served{
				Live:      quietLive{},
				Workspace: func(*mcpctl.WorkspaceServer) { extended.Add(1) },
				API: api.Extension{Routes: func(r fiber.Router) {
					r.Get("/edition-probe", func(c fiber.Ctx) error { return c.SendString("probe") })
				}},
			}
		}}, nil
	}})
	env := newPinEnv(t, "probe")
	if code, body := signedInGet(t, env.app, "/api/v1/edition-probe"); code != http.StatusOK || body != "probe" {
		t.Errorf("the edition's route answered %d %q", code, body)
	}
	if extended.Load() == 0 {
		t.Error("the workspace's server was not handed to the edition")
	}
}

// An edition that refuses the config, or fails to build, stops the start.
func TestARegisteredEditionCanStopTheStart(t *testing.T) {
	refused := errors.New("refused")
	withEdition(t, extension.Edition{Name: "probe", Check: func(config.Service) error { return refused }})
	setConfigEnv(t)
	if err := checkConfig(bundledConfig(t)); !errors.Is(err, refused) {
		t.Errorf("checkConfig = %v", err)
	}
	withEdition(t, extension.Edition{Name: "probe", Build: func(extension.Core) (extension.Parts, error) { return extension.Parts{}, refused }})
	if _, err := New(testConfig(t)); !errors.Is(err, refused) {
		t.Errorf("New = %v", err)
	}
}
