// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package coremcp

import (
	"context"
	"errors"
	"fmt"
	"github.com/agentrq/agentrq/backend/internal/service/hosts"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/internal/controller/crud"
	mcpevent "github.com/agentrq/agentrq/backend/internal/controller/mcp"
	"github.com/agentrq/agentrq/backend/internal/data/attribution"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/service/mcp"
	"github.com/agentrq/agentrq/backend/internal/service/pubsub"
)

const (
	supervisorID = int64(900)
	callerID     = int64(901)
)

// supervisorCrud lists the account's workspaces, its supervisor among them
// when it has one, and records the triggers it is asked to write.
type supervisorCrud struct {
	crud.Controller
	workspaces []entity.Workspace
	err        error
	create     entity.CreateEventTriggerRequest
	update     entity.UpdateEventTriggerRequest
}

func (c *supervisorCrud) ListWorkspaces(context.Context, entity.ListWorkspacesRequest) (*entity.ListWorkspacesResponse, error) {
	return &entity.ListWorkspacesResponse{Workspaces: c.workspaces}, c.err
}

func (c *supervisorCrud) CreateEventTrigger(_ context.Context, req entity.CreateEventTriggerRequest) (*entity.CreateEventTriggerResponse, error) {
	c.create = req
	return &entity.CreateEventTriggerResponse{}, nil
}

func (c *supervisorCrud) UpdateEventTrigger(_ context.Context, req entity.UpdateEventTriggerRequest) (*entity.UpdateEventTriggerResponse, error) {
	c.update = req
	return &entity.UpdateEventTriggerResponse{}, nil
}

// withSupervisor is an account with a supervisor workspace, and a fork of
// one named the same, which is not it.
func withSupervisor() *supervisorCrud {
	return &supervisorCrud{workspaces: []entity.Workspace{
		{ID: 1, Name: entity.SupervisorWorkspaceName, ForkOfID: supervisorID},
		{ID: supervisorID, Name: entity.SupervisorWorkspaceName},
	}}
}

// boardsTool is an add-on's supervisor tool that answers how it was called.
func boardsTool() addon.Tool {
	return addon.Tool{Name: "boards", Summary: "The account's boards.", Description: "Boards.", Title: "Boards", Setup: "Read the account's boards.", Reference: "# Boards\n",
		Actions: []addon.ToolAction{addon.NewToolAction("list", "List boards.", func(ctx context.Context, call addon.ToolCall, _ struct{}) (string, error) {
			// The call can ask, and is the account's own here.
			if err := call.OwnAccount(ctx); err != nil {
				return "", err
			}
			call.OwnAccount = nil // an address, printed
			return fmt.Sprintf("%+v %s %d %d", call, entity.GetOrigin(ctx), attribution.Workspace(ctx), attribution.AgentOf(ctx).ID), nil
		})}}
}

func boardsAddOns() AddOns {
	return AddOns{
		Tools:        []addon.Tool{boardsTool()},
		Instructions: []string{"- `boards`: the account's boards."},
		TriggerKinds: []string{"box"},
		RegisterTaskAgent: func(_ context.Context, a entity.TaskAgent) entity.TaskAgent {
			a.ID = 77
			if a.Model != "opus" {
				a.ID = 78
			}
			return a
		},
	}
}

// An add-on's supervisor tool is served as the server's own, counted under
// its name, with the instructions and skill naming it.
func TestAddOns_ServesASupervisorTool(t *testing.T) {
	var counted []string
	s := newServer(withSupervisor(), "https://agentrq.example", nil, NewTaskListeners(), boardsAddOns())
	s.agents = fakePresence{models: map[int64]string{supervisorID: "opus"}}
	s.pubsub = &fakePubSub{onPublish: func(req pubsub.PublishRequest) { counted = append(counted, req.Event.(mcpevent.MCPEvent).ToolName) }}
	ctx := context.Background()
	st, ct := mcp.NewInMemoryTransports()
	ss, err := s.server.Connect(ctx, st, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ss.Close() })
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "claude-code", Version: "1"}, nil).Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cs.Close() })

	if ins := cs.InitializeResult().Instructions; !strings.Contains(ins, "- `pano`: markdown docs every workspace shares.\n- `boards`: the account's boards.\nIDs come from") {
		t.Errorf("instructions:\n%s", ins)
	}
	res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "boards", Arguments: map[string]any{"action": "list"}})
	if err != nil {
		t.Fatal(err)
	}
	want := fmt.Sprintf("{UserID:0 MemberID:0 WorkspaceID:%d ContentID:%d TaskID:0 OwnAccount:<nil>} mcp %d 77", supervisorID, supervisorID, supervisorID)
	if text := res.Content[0].(*mcp.TextContent).Text; res.IsError || text != want {
		t.Errorf("boards list = %q, want %q", text, want)
	}
	if strings.Join(counted, ",") != "boards" {
		t.Errorf("counted %v", counted)
	}
	rs, err := cs.ReadResource(ctx, &mcp.ReadResourceParams{URI: "skill://agentrq/references/boards.md"})
	if err != nil || rs.Contents[0].Text != "# Boards\n" {
		t.Errorf("the reference: %+v, %v", rs, err)
	}
	rs, err = cs.ReadResource(ctx, &mcp.ReadResourceParams{URI: "skill://agentrq/SKILL.md"})
	if err != nil || !strings.Contains(rs.Contents[0].Text, "| `boards` | The account's boards. |\n| `help` |") {
		t.Errorf("SKILL.md: %+v, %v", rs, err)
	}
	if !s.isActionTool("boards") || !s.isActionTool("task") || s.isActionTool("nothing") {
		t.Error("isActionTool does not know the add-on's tool")
	}
	help := toolResult(s.handleHelpTool(ctx, nil, HelpToolParams{}))
	if !strings.Contains(help.text, "boards") {
		t.Errorf("help lists no boards:\n%s", help.text)
	}
}

// agentrq-core is run by the supervisor's agent, so a call from it is that
// agent's, and with no agent connected, no agent's.
func TestAsSupervisor_AgentrqCoreIsTheConnectedAgent(t *testing.T) {
	ctx := context.Background()
	var named []string
	addOns := boardsAddOns()
	addOns.RegisterTaskAgent = func(_ context.Context, a entity.TaskAgent) entity.TaskAgent {
		named = append(named, a.Name)
		a.ID = 77
		return a
	}
	s := newServer(withSupervisor(), "https://agentrq.example", nil, NewTaskListeners(), addOns)
	call := func() string {
		t.Helper()
		st, ct := mcp.NewInMemoryTransports()
		ss, err := s.server.Connect(ctx, st, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = ss.Close() }()
		cs, err := mcp.NewClient(&mcp.Implementation{Name: "agentrq-core", Version: "0.28.0"}, nil).Connect(ctx, ct, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = cs.Close() }()
		res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "boards", Arguments: map[string]any{"action": "list"}})
		if err != nil || res.IsError {
			t.Fatalf("boards list: %+v, %v", res, err)
		}
		return res.Content[0].(*mcp.TextContent).Text
	}

	s.agents = fakePresence{clients: map[int64]string{supervisorID: "claude-code"}}
	if text := call(); !strings.HasSuffix(text, " 77") || strings.Join(named, ",") != "claude-code" {
		t.Errorf("with claude-code connected: %q, named %v", text, named)
	}
	named = nil
	s.agents = fakePresence{}
	if text := call(); !strings.HasSuffix(text, " 0") || len(named) != 0 {
		t.Errorf("with no agent connected: %q, named %v", text, named)
	}
}

// bare is call as what can be compared, without its question, and checks that
// it has one to ask.
func bare(t *testing.T, call addon.ToolCall) string {
	t.Helper()
	if call.OwnAccount == nil || call.OwnAccount(context.Background()) != nil {
		t.Error("the call cannot ask what it may do")
	}
	call.OwnAccount = nil
	return fmt.Sprintf("%+v", call)
}

// The supervisor's tool call is made in the supervisor workspace, as the
// agent the client is; an account with none makes it in none.
func TestAsSupervisor(t *testing.T) {
	ctx := context.WithValue(context.Background(), "user_id", base62(callerID)) //nolint:staticcheck // the handler's key
	c := withSupervisor()
	s := &WorkspaceServer{crud: c, addOns: boardsAddOns(), agents: fakePresence{models: map[int64]string{supervisorID: "opus"}}}
	// A session that never named its client.
	req := &mcp.CallToolRequest{Session: &mcp.ServerSession{}}
	got, call, err := s.asSupervisor(ctx, req)
	if err != nil || bare(t, call) != fmt.Sprintf("%+v", addon.ToolCall{UserID: callerID, WorkspaceID: supervisorID, ContentID: supervisorID}) ||
		attribution.Workspace(got) != supervisorID || attribution.AgentOf(got).ID != 0 || entity.GetOrigin(got) != entity.OriginMCP {
		t.Errorf("with no client name: %+v, %v", call, err)
	}
	// The agent connected to the supervisor workspace names it then.
	s.agents = fakePresence{models: map[int64]string{supervisorID: "opus"}, clients: map[int64]string{supervisorID: "claude-code"}}
	if got, _, _ = s.asSupervisor(ctx, req); attribution.AgentOf(got).ID != 77 {
		t.Errorf("the connected agent: %+v", entity.GetTaskAgent(got))
	}
	// No supervisor workspace: none, and no agent.
	c.workspaces = c.workspaces[:1]
	got, call, err = s.asSupervisor(ctx, req)
	if err != nil || bare(t, call) != fmt.Sprintf("%+v", addon.ToolCall{UserID: callerID}) || attribution.Workspace(got) != 0 {
		t.Errorf("with no supervisor: %+v, %v", call, err)
	}
	c.err = errors.New("down")
	if _, _, err := s.asSupervisor(ctx, req); !errors.Is(err, c.err) {
		t.Errorf("a listing that fails: %v", err)
	}
	if clientName(nil) != "" {
		t.Error("a call with no request names a client")
	}
}

// The setup page lists the add-ons' tools before help.
func TestSetupToolsFor(t *testing.T) {
	tools := setupToolsFor(boardsAddOns())
	n := len(tools)
	if tools[n-1].Name != "help" || tools[n-2] != (toolSummary{"boards", "Read the account's boards."}) || n != len(setupTools)+1 {
		t.Errorf("setup tools %v", tools)
	}
	mux := http.NewServeMux()
	if _, err := New(Params{Mux: mux, TokenSvc: codeTokenSvc{}, Deployment: hosts.Deployment{Domain: "agentrq.com", BaseURL: "https://agentrq.com", Secure: true}, AddOns: boardsAddOns()}); err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	r := setupRequest(http.MethodGet, "mcp.agentrq.com", "/mcp")
	r.Header.Set("Accept", "text/html")
	mux.ServeHTTP(rec, r)
	if !strings.Contains(rec.Body.String(), "Read the account&#39;s boards.") {
		t.Errorf("the setup page lacks the add-on's tool:\n%s", rec.Body.String())
	}
	if setupToolsFor(AddOns{})[len(setupTools)-1].Name != "help" {
		t.Error("with no add-on, help is not last")
	}
}

// A trigger may name an add-on's target only on a server whose add-ons have
// one.
func TestTriggerTargets(t *testing.T) {
	payloadHas := func(s *WorkspaceServer, action, field string) bool {
		res := mcpevent.ToolsHelp([]mcpevent.ActionTool{{Name: "events", Actions: s.eventsActions()}}, "events."+action)
		return strings.Contains(res.Content[0].(*mcp.TextContent).Text, field)
	}
	plain := &WorkspaceServer{}
	if payloadHas(plain, "createTrigger", "targetKind") || payloadHas(plain, "updateTrigger", "targetId") || plain.targetsDetails() != "" {
		t.Error("a server with no target offers one")
	}
	c := &supervisorCrud{}
	targets := &WorkspaceServer{crud: c, addOns: boardsAddOns()}
	if !payloadHas(targets, "createTrigger", "targetKind") || !payloadHas(targets, "updateTrigger", "targetId") || !strings.Contains(targets.targetsDetails(), "one of box") {
		t.Error("a server with a target does not offer it")
	}
	ctx := authedContext()
	toolResult(targets.handleCreateTargetEventTrigger(ctx, nil, CreateTargetEventTriggerParams{EventID: base62(testEventID), Title: "T", TargetKind: "box", TargetID: base62(7)}))
	if c.create.TargetKind != "box" || c.create.TargetID != 7 || c.create.EventID != testEventID {
		t.Errorf("created %+v", c.create)
	}
	toolResult(targets.handleUpdateTargetEventTrigger(ctx, nil, UpdateTargetEventTriggerParams{TriggerID: base62(testTriggerID), Title: "T", TargetKind: "box", TargetID: base62(8)}))
	if c.update.TargetKind != "box" || c.update.TargetID != 8 || c.update.ID != testTriggerID {
		t.Errorf("updated %+v", c.update)
	}
}

func TestToolNameTaken(t *testing.T) {
	for name, want := range map[string]bool{"workspace": true, "help": true, "listTasks": true, "boards": false} {
		if ToolNameTaken(name) != want {
			t.Errorf("ToolNameTaken(%q) = %v", name, !want)
		}
	}
}
