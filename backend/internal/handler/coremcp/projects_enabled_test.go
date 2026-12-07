// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package coremcp

import (
	"context"
	"errors"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/agentrq/agentrq/backend/internal/service/mcp"
)

// supervisorSession connects a client to the supervisor New builds, with
// Projects on or off, and returns it with the page the setup endpoint serves.
func supervisorSession(t *testing.T, projectsEnabled bool) (*mcp.ClientSession, string) {
	t.Helper()
	mux := http.NewServeMux()
	h, err := New(Params{Mux: mux, TokenSvc: codeTokenSvc{}, BaseURL: "https://agentrq.com", Domain: "agentrq.com", MCPURL: setupEndpoint, ProjectsEnabled: projectsEnabled})
	if err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, setupRequest(http.MethodGet, "mcp.agentrq.com", "/mcp"))
	if w.Code != http.StatusOK {
		t.Fatalf("setup page status = %d", w.Code)
	}

	ctx := context.Background()
	serverTransport, clientTransport := mcp.NewInMemoryTransports()
	ss, err := h.(*handler).coremcpServer.server.Connect(ctx, serverTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ss.Close() })
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "0"}, nil).Connect(ctx, clientTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cs.Close() })
	return cs, w.Body.String()
}

// TestProjectsEnabled_ProjectTools keeps the project and issue tools off the
// supervisor, and out of everything it says about itself, while
// projects.enabled is off, and on it while it is on.
func TestProjectsEnabled_ProjectTools(t *testing.T) {
	for _, enabled := range []bool{false, true} {
		cs, page := supervisorSession(t, enabled)
		ctx := context.Background()

		listed, err := cs.ListTools(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		var names []string
		for _, tool := range listed.Tools {
			names = append(names, tool.Name)
		}
		for _, name := range []string{"project", "issue"} {
			if got := slices.Contains(names, name); got != enabled {
				t.Errorf("enabled=%v: tools/list has %s = %v (%v)", enabled, name, got, names)
			}
			if got := strings.Contains(page, "<code>"+name+"</code>:"); got != enabled {
				t.Errorf("enabled=%v: the setup page lists %s = %v", enabled, name, got)
			}
		}
		var shown []string
		for _, tool := range setupToolsFor(enabled) {
			shown = append(shown, tool.Name)
		}
		slices.Sort(names)
		slices.Sort(shown)
		if !slices.Equal(names, shown) {
			t.Errorf("enabled=%v: the setup page lists %v, the server registers %v", enabled, shown, names)
		}

		instructions := cs.InitializeResult().Instructions
		if got := strings.Contains(instructions, "`project`"); got != enabled {
			t.Errorf("enabled=%v: the instructions name the project tool = %v", enabled, got)
		}
		if !enabled && instructions != strings.Replace(serverInstructions, projectsInstructions, "", 1) {
			t.Errorf("instructions with Projects off = %q", instructions)
		}

		res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "help", Arguments: map[string]any{}})
		if err != nil {
			t.Fatal(err)
		}
		help := res.Content[0].(*mcp.TextContent).Text
		if got := strings.Contains(help, "issue"); got != enabled {
			t.Errorf("enabled=%v: help names the issue tool = %v", enabled, got)
		}

		res, err = cs.CallTool(ctx, &mcp.CallToolParams{Name: "project", Arguments: map[string]any{"action": "list"}})
		if !enabled && err == nil && !res.IsError {
			t.Error("the project tool answers with Projects off")
		}

		// The supervisor skill the instructions point to: its tool table and
		// the two tools' references.
		skill, err := cs.ReadResource(ctx, &mcp.ReadResourceParams{URI: supervisorSkillURI})
		if err != nil {
			t.Fatal(err)
		}
		text := skill.Contents[0].Text
		for _, name := range []string{"project", "issue"} {
			if got := strings.Contains(text, "| `"+name+"` |"); got != enabled {
				t.Errorf("enabled=%v: the supervisor skill lists %s = %v", enabled, name, got)
			}
			_, err := cs.ReadResource(ctx, &mcp.ReadResourceParams{URI: "skill://agentrq/references/" + name + ".md"})
			if got := err == nil; got != enabled {
				t.Errorf("enabled=%v: the %s reference is served = %v (%v)", enabled, name, got, err)
			}
		}
		if !strings.Contains(text, "| `pano` |") || !strings.Contains(text, "| `help` |") {
			t.Errorf("enabled=%v: the supervisor skill lost other tools:\n%s", enabled, text)
		}
	}
}

// brokenFS fails every read.
type brokenFS struct{}

func (brokenFS) Open(string) (fs.File, error) { return nil, fs.ErrPermission }

func TestWithoutProjectsPassesOnAReadError(t *testing.T) {
	if _, err := withoutProjects(brokenFS{}); !errors.Is(err, fs.ErrPermission) {
		t.Fatalf("withoutProjects = %v, want the read's error", err)
	}
	defer func() {
		if recover() == nil {
			t.Error("must did not panic on an error")
		}
	}()
	must(withoutProjects(brokenFS{}))
}
