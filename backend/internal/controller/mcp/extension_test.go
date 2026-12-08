// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"context"
	"slices"
	"strings"
	"testing"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/service/eventbus"
	"github.com/agentrq/agentrq/backend/internal/service/mcp"
	mock_pubsub "github.com/agentrq/agentrq/backend/internal/service/mocks/pubsub"
	"github.com/agentrq/agentrq/backend/internal/service/pubsub"
	"github.com/golang/mock/gomock"
)

type echoParams struct {
	Text string `json:"text" jsonschema:"What to say."`
}

// extensionClient connects a client to ps.
func extensionClient(t *testing.T, ps *WorkspaceServer) *mcp.ClientSession {
	t.Helper()
	ctx := context.Background()
	serverTransport, clientTransport := mcp.NewInMemoryTransports()
	ss, err := ps.MCPServer().Connect(ctx, serverTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ss.Close() })
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "probe", Version: "1"}, nil).Connect(ctx, clientTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cs.Close() })
	return cs
}

func callText(t *testing.T, cs *mcp.ClientSession, name string, args map[string]any) string {
	t.Helper()
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return res.Content[0].(*mcp.TextContent).Text
}

// A tool added from outside is listed, run, recorded and helped with like
// the server's own, a flat call to it folded into its payload; the
// workspace tool and workspace get say what the extension has them say.
func TestExtend_AddsToolsAndWorkspaceGet(t *testing.T) {
	var recorded []string
	pub := mock_pubsub.NewMockService(gomock.NewController(t))
	pub.EXPECT().Publish(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, req pubsub.PublishRequest) (*pubsub.PublishResponse, error) {
		recorded = append(recorded, req.Event.(MCPEvent).ToolName)
		return nil, nil
	}).AnyTimes()
	listTasks := func(context.Context, ListTasksFilter) ([]entity.Task, error) {
		return []entity.Task{{ID: 5, Status: "ongoing"}}, nil
	}
	getTask := func(context.Context, int64) (entity.Task, error) { return entity.Task{ID: 5}, nil }
	ps := NewWorkspaceServer(
		1, 0, "user", "http://localhost",
		nil, nil, nil, getTask, listTasks, nil, nil, nil, nil, nil,
		nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil,
		eventbus.New(), nil, nil, "icon", "name", "desc", nil, nil, nil, pub,
	)
	var agentWorkspace int64
	var hadTask bool
	ps.Extend(Extension{
		Tools: []ExtraTool{{
			Name: "echo", Summary: "Says it back.", Description: "Says what it is given back.",
			Actions: []ToolAction{NewToolAction("say", "Say text back.", func(ctx context.Context, req *mcp.CallToolRequest, p echoParams) (*mcp.CallToolResult, any, error) {
				ps.CountToolCall(ctx, req, "echoSay")
				agentWorkspace = entity.GetAgentWorkspace(ps.AsAgent(ctx, req))
				_, hadTask = ps.CallerTask(ctx, req)
				return textResult("%s", p.Text), nil, nil
			}).WithExample(`{"text": "hi"}`)},
		}},
		WorkspaceToolDescription: "This workspace, extended.",
		WorkspaceGetSummary:      "Get this workspace, extended.",
		WorkspaceGet:             func(context.Context) string { return "\n\nExtended." },
	})
	cs := extensionClient(t, ps)

	listed, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var echo, workspace *mcp.Tool
	for _, tool := range listed.Tools {
		switch tool.Name {
		case "echo":
			echo = tool
		case "workspace":
			workspace = tool
		}
	}
	if echo == nil || echo.Description != "Says what it is given back." || workspace == nil || workspace.Description != "This workspace, extended." {
		t.Fatalf("listed echo %+v, workspace %+v", echo, workspace)
	}
	if got := callText(t, cs, "echo", map[string]any{"action": "say", "text": "hi"}); got != "hi" {
		t.Errorf("a flat call answered %q", got)
	}
	if !slices.Contains(recorded, "echoSay") || agentWorkspace != ps.WorkspaceID() || !hadTask {
		t.Errorf("recorded %v, agent workspace %d, task %v", recorded, agentWorkspace, hadTask)
	}
	if got := callText(t, cs, "help", map[string]any{"action": ""}); !strings.Contains(got, "echo") {
		t.Errorf("help = %q", got)
	}
	if got := callText(t, cs, "help", map[string]any{"action": "workspace.get"}); !strings.Contains(got, "Get this workspace, extended.") {
		t.Errorf("help workspace.get = %q", got)
	}
	if got := callText(t, cs, "workspace", map[string]any{"action": "get"}); !strings.HasSuffix(got, "\n\nExtended.") {
		t.Errorf("workspace get = %q", got)
	}
}

// The host's reads: the owner, the workspace, a fork's content, and no
// task for a call on no session or a server that reads none.
func TestExtend_Host(t *testing.T) {
	ps := &WorkspaceServer{workspaceID: 7, contentWorkspaceID: 3, userID: "0ZzhYQG2qtl",
		listTasks: func(context.Context, ListTasksFilter) ([]entity.Task, error) { return nil, nil }}
	if ps.WorkspaceID() != 7 || ps.ContentID() != 3 || ps.OwnerID() != ps.ownerID() || ps.OwnerID() == 0 {
		t.Errorf("workspace %d, content %d, owner %d", ps.WorkspaceID(), ps.ContentID(), ps.OwnerID())
	}
	if _, ok := ps.CallerTask(context.Background(), nil); ok {
		t.Error("a call on no session has a task")
	}
}

// An action takes the payload it decodes, and one that takes none takes
// only an empty one.
func TestToolAction_Accepts(t *testing.T) {
	say := NewToolAction("say", "", func(context.Context, *mcp.CallToolRequest, echoParams) (*mcp.CallToolResult, any, error) {
		return nil, nil, nil
	})
	if say.Accepts(map[string]any{"text": "hi"}) != nil || say.Accepts(map[string]any{"other": 1}) == nil {
		t.Error("say's payloads")
	}
	none := ToolAction{Name: "none"}
	if none.Accepts(nil) != nil || none.Accepts(map[string]any{"x": 1}) == nil {
		t.Error("an action with no payload")
	}
}
