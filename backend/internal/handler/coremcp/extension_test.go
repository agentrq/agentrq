// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package coremcp

import (
	"context"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strings"
	"testing"

	mcpevent "github.com/agentrq/agentrq/backend/internal/controller/mcp"
	"github.com/agentrq/agentrq/backend/internal/service/mcp"
)

// fakeProjects is an extension with the project and issue tools the
// commercial edition adds, each with one action.
func fakeProjects(h Host) Extension {
	tool := func(name string) Tool {
		return Tool{ExtraTool: mcpevent.ExtraTool{Name: name, Summary: "The " + name + " tool.", Description: "The " + name + " tool.",
			Actions: []mcpevent.ToolAction{mcpevent.NewToolAction("list", "List them.", func(ctx context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, any, error) {
				h.CountToolCall(ctx, name+"List", 0)
				return TextResponse(name + "s"), nil, nil
			})}}, Setup: "Use " + name + "s."}
	}
	return Extension{Tools: []Tool{tool("project"), tool("issue")}, Instructions: "- `project`, `issue`: the person's teams' projects and issues.\n"}
}

// projectTerms are the words only the project and issue tools bring to a
// skill; an issue or a project in general ("any issues found") is not one.
var projectTerms = regexp.MustCompile("(?i)`(project|issue)`|project_?id|issue_?id|issue key|team projects?|milestone_?id|addMilestone|their milestones|sub-issue|commercial edition")

// supervisorSession connects a client to the supervisor New builds, with
// the fake extension or none, and returns it with the page the setup
// endpoint serves.
func supervisorSession(t *testing.T, extended bool) (*mcp.ClientSession, string) {
	t.Helper()
	mux := http.NewServeMux()
	var extend func(Host) Extension
	if extended {
		extend = fakeProjects
	}
	h, err := New(Params{Mux: mux, TokenSvc: codeTokenSvc{}, BaseURL: "https://agentrq.com", Domain: "agentrq.com", MCPURL: setupEndpoint, Extension: extend})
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

// Without an extension, as in the open-source edition, the supervisor has
// no project or issue tool, and names neither in anything it says about
// itself; an extension's tools are listed, run, helped with and set up like
// its own, and the skill keeps the rows and references of the tools it has.
func TestExtension_ProjectTools(t *testing.T) {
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
		for _, tool := range setupToolsFor(map[bool]Extension{true: fakeProjects(nil)}[enabled]) {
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
		if !enabled && instructions != instructionsFor(Extension{}) {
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
		if answered := err == nil && !res.IsError; answered != enabled {
			t.Errorf("enabled=%v: the project tool answers = %v", enabled, answered)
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
		// Off, no file the server serves names what only those tools bring.
		served, err := cs.ListResources(ctx, nil)
		if err != nil || len(served.Resources) < 2 {
			t.Fatalf("resources = %v, %v", served, err)
		}
		named := false
		for _, r := range served.Resources {
			rs, err := cs.ReadResource(ctx, &mcp.ReadResourceParams{URI: r.URI})
			if err != nil {
				t.Fatal(err)
			}
			if m := projectTerms.FindString(rs.Contents[0].Text); m != "" {
				named = true
				if !enabled {
					t.Errorf("Projects off, %s names %q", r.URI, m)
				}
			}
		}
		if named != enabled {
			t.Errorf("enabled=%v: a skill file names the tools' terms = %v", enabled, named)
		}

		// A trigger may name a project only beside the project tool: the
		// events tool, its help and its reference say so there alone.
		for _, tool := range listed.Tools {
			if tool.Name == "events" {
				if got := strings.Contains(tool.Description, "projectId"); got != enabled {
					t.Errorf("enabled=%v: the events tool's description names projectId = %v", enabled, got)
				}
				if strings.Contains(tool.Description, "edition") {
					t.Errorf("enabled=%v: the events tool's description names an edition: %s", enabled, tool.Description)
				}
			}
		}
		for _, topic := range []string{"events.createTrigger", "events.updateTrigger"} {
			res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "help", Arguments: map[string]any{"action": topic}})
			if err != nil {
				t.Fatal(err)
			}
			if got := strings.Contains(res.Content[0].(*mcp.TextContent).Text, "projectId"); got != enabled {
				t.Errorf("enabled=%v: help %s names projectId = %v", enabled, topic, got)
			}
		}
		events, err := cs.ReadResource(ctx, &mcp.ReadResourceParams{URI: "skill://agentrq/references/events.md"})
		if err != nil {
			t.Fatal(err)
		}
		if got := strings.Contains(events.Contents[0].Text, "projectId"); got != enabled {
			t.Errorf("enabled=%v: the events reference names projectId = %v", enabled, got)
		}
		if !strings.Contains(events.Contents[0].Text, "`listTriggers`") {
			t.Errorf("enabled=%v: the events reference lost its other actions:\n%s", enabled, events.Contents[0].Text)
		}
	}
}
