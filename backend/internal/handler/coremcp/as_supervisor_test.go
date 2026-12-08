// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package coremcp

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/internal/controller/agentlink"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/service/mcp"
)

const asSupervisorWorkspace = int64(5)

// supervisorAgents is a supervisor's agent running a model, and attached as
// client when it is set.
type supervisorAgents struct {
	models *agentlink.ModelsSnapshot
	client *agentlink.ClientInfo
}

func (a supervisorAgents) IsAgentConnected(int64) bool                 { return true }
func (a supervisorAgents) AgentClient(int64) *agentlink.ClientInfo     { return a.client }
func (a supervisorAgents) AgentModels(int64) *agentlink.ModelsSnapshot { return a.models }

// asSupervisorServer is a server whose account has a supervisor workspace,
// registering each agent as 77.
func asSupervisorServer() (*WorkspaceServer, *mockPanoCrud) {
	crud := &mockPanoCrud{workspaces: []entity.Workspace{{ID: 4, Name: "backend"}, {ID: asSupervisorWorkspace, Name: "supervisor"}}}
	s := &WorkspaceServer{crud: crud,
		registerAgent: func(_ context.Context, a entity.TaskAgent) entity.TaskAgent { a.ID = 77; return a },
		agents:        supervisorAgents{models: &agentlink.ModelsSnapshot{CurrentModel: "opus"}},
	}
	return s, crud
}

// Who a write is recorded as: the supervisor workspace, the first not a
// fork, and its agent when the client named itself, with the model it
// runs. A write whose workspaces cannot be read is refused.
func TestAsSupervisor_WritesAsTheSupervisor(t *testing.T) {
	s, crud := asSupervisorServer()
	ctx := context.WithValue(context.Background(), "user_id", monoflake.ID(1).String()) //nolint:staticcheck // the handler uses this key
	named := &mcp.CallToolRequest{Session: &mcp.ServerSession{}}
	got := func(req *mcp.CallToolRequest) (int64, entity.TaskAgent) {
		c, err := s.AsSupervisor(ctx, req)
		if err != nil {
			t.Fatal(err)
		}
		if entity.GetOrigin(c) != entity.OriginMCP {
			t.Errorf("not an agent's write")
		}
		return entity.GetAgentWorkspace(c), entity.GetTaskAgent(c)
	}
	s.agents = nil
	if ws, agent := got(nil); ws != asSupervisorWorkspace || agent.Name != "" {
		t.Errorf("no client: %d %+v", ws, agent)
	}
	if ws, agent := got(named); ws != asSupervisorWorkspace || agent.Name != "" {
		t.Errorf("a client that named nothing: %d %+v", ws, agent)
	}
	if clientName(&mcp.CallToolRequest{}) != "" {
		t.Errorf("a request without a session has a client")
	}
	if crud.listed.IncludeArchived || crud.listed.UserID != monoflake.ID(1).String() {
		t.Errorf("listed %+v", crud.listed)
	}
	crud.workspaces = []entity.Workspace{{ID: asSupervisorWorkspace, Name: "supervisor"}, {ID: 8, Name: "supervisor"}}
	if ws, _ := got(nil); ws != asSupervisorWorkspace {
		t.Errorf("two named supervisor: %d, want the first", ws)
	}
	crud.listErr = errors.New("down")
	if _, err := s.AsSupervisor(ctx, nil); err == nil || err.Error() != "down" {
		t.Errorf("workspaces unreadable: %v", err)
	}
	crud.listErr = nil
	crud.workspaces = []entity.Workspace{{ID: 4, Name: "backend"}, {ID: 9, Name: "supervisor", ForkOfID: 4}}
	if ws, _ := got(nil); ws != 0 {
		t.Errorf("no supervisor workspace: %d", ws)
	}
}

// The agent a write names comes from the client's own name, else the
// agent attached to the supervisor workspace, with the model it runs when
// the server knows it; nothing names none, and without a way to register
// one no agent is named.
func TestAsSupervisor_TheSupervisorsAgent(t *testing.T) {
	s, _ := asSupervisorServer()
	var seen []entity.TaskAgent
	s.server = mcp.NewServer(&mcp.Implementation{Name: "agentrq", Version: "test"}, nil)
	s.server.AddReceivingMiddleware(func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			if call, ok := req.(*mcp.CallToolRequest); ok {
				sctx, _ := s.AsSupervisor(authedContext(), call)
				seen = append(seen, entity.GetTaskAgent(sctx))
			}
			return next(ctx, method, req)
		}
	})
	s.skills = builtinSkills
	s.registerTools()
	ctx := context.Background()
	serverTransport, clientTransport := mcp.NewInMemoryTransports()
	ss, err := s.server.Connect(ctx, serverTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ss.Close() })
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "gemini-cli", Version: "1"}, nil).Connect(ctx, clientTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cs.Close() })
	help := &mcp.CallToolParams{Name: "help", Arguments: map[string]any{}}
	_, _ = cs.CallTool(ctx, help)
	// The client's own name wins over the agent attached to the supervisor.
	s.agents = supervisorAgents{client: &agentlink.ClientInfo{Name: "claude-code"}}
	_, _ = cs.CallTool(ctx, help)
	s.agents = supervisorAgents{}
	_, _ = cs.CallTool(ctx, help)
	s.agents = nil
	_, _ = cs.CallTool(ctx, help)
	s.registerAgent = nil
	_, _ = cs.CallTool(ctx, help)
	want := []entity.TaskAgent{{Name: "gemini-cli", Model: "opus", ID: 77}, {Name: "gemini-cli", ID: 77}, {Name: "gemini-cli", ID: 77},
		{Name: "gemini-cli", ID: 77}, {}}
	if fmt.Sprint(seen) != fmt.Sprint(want) {
		t.Errorf("agents %+v\nwant %+v", seen, want)
	}
}

// A call that carries no client name, as a tool call over the stateless
// server from a client older than protocol 2026-07-28 does, names the agent
// attached to the supervisor workspace, with the model it runs.
func TestAsSupervisor_AnUnnamedClientIsTheSupervisorsAgent(t *testing.T) {
	s, _ := asSupervisorServer()
	s.agents = supervisorAgents{models: &agentlink.ModelsSnapshot{CurrentModel: "opus"}, client: &agentlink.ClientInfo{Name: "claude-code"}}
	c, err := s.AsSupervisor(authedContext(), &mcp.CallToolRequest{Session: &mcp.ServerSession{}})
	if err != nil {
		t.Fatal(err)
	}
	if got := entity.GetTaskAgent(c); got.Name != "claude-code" || got.Model != "opus" || got.ID != 77 {
		t.Errorf("the agent: %+v", got)
	}
}

// CallerID is the account a call is made for, and the extension's helpers
// answer as the server's own do.
func TestExtensionHelpers(t *testing.T) {
	if CallerID(authedContext()) != parseID(testUserID) || CallerID(context.Background()) != 0 {
		t.Error("CallerID")
	}
	if res := TextResponse("hi"); res.IsError || res.Content[0].(*mcp.TextContent).Text != "hi" {
		t.Errorf("TextResponse = %+v", res)
	}
	if res := ErrorResponse(errors.New("no")); !res.IsError {
		t.Errorf("ErrorResponse = %+v", res)
	}
	if TwoInputs == "" {
		t.Error("TwoInputs")
	}
}
