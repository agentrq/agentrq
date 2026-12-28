// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/golang/mock/gomock"
	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/internal/data/attribution"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/service/auth"
	"github.com/agentrq/agentrq/backend/internal/service/eventbus"
	"github.com/agentrq/agentrq/backend/internal/service/mcp"
	mock_pubsub "github.com/agentrq/agentrq/backend/internal/service/mocks/pubsub"
	"github.com/agentrq/agentrq/backend/internal/service/pubsub"
)

type noteParams struct {
	Text string `json:"text" jsonschema:"The note"`
}

// notesTool is an add-on's tool that answers who called it, and from where.
func notesTool() addon.Tool {
	return addon.Tool{Name: "notes", Summary: "The workspace's notes | all of them.", Description: "Notes.", Title: "Notes", Reference: "# Notes\n",
		Actions: []addon.ToolAction{
			addon.NewToolAction("add", "Add a note.", func(ctx context.Context, call addon.ToolCall, p noteParams) (string, error) {
				if p.Text == "" {
					return "", errors.New("a note has text")
				}
				// The call can ask, and is the account's own here.
				if err := call.OwnAccount(ctx); err != nil {
					return "", err
				}
				call.OwnAccount = nil // an address, printed
				return fmt.Sprintf("%s: %+v, %s in %d", p.Text, call, entity.GetOrigin(ctx), attribution.Workspace(ctx)), nil
			}),
		}}
}

// extended is a workspace server, 100 a fork of 50, with the notes tool and
// a part of workspace get, and a client connected to it.
func extended(t *testing.T, gets ...addon.WorkspaceGet) (*WorkspaceServer, *mcp.ClientSession, *[]string) {
	t.Helper()
	ctrl := gomock.NewController(t)
	pub := mock_pubsub.NewMockService(ctrl)
	var counted []string
	pub.EXPECT().Publish(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, req pubsub.PublishRequest) (*pubsub.PublishResponse, error) {
		if ev, ok := req.Event.(MCPEvent); ok && ev.Action == ActionMCPToolCall {
			counted = append(counted, ev.ToolName)
		}
		return nil, nil
	}).AnyTimes()
	ps := NewWorkspaceServer(
		100, 50, monoflake.ID(7).String(), "http://localhost",
		nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil,
		eventbus.New(), nil, nil, "icon", "name", "desc", nil, nil, nil, nil,
	)
	ps.pubsub = pub
	// The task the calling session works on.
	ps.listTasks = func(context.Context, ListTasksFilter) ([]entity.Task, error) { return []entity.Task{{ID: 42}}, nil }
	ps.Extend([]addon.Tool{notesTool(), {Name: "plain", Summary: "No reference.", Actions: []addon.ToolAction{
		addon.NewToolAction("get", "Get.", func(context.Context, addon.ToolCall, struct{}) (string, error) { return "plain", nil }),
	}}}, gets)
	return ps, connectTestServer(t, ps.MCPServer()), &counted
}

func callText(t *testing.T, cs *mcp.ClientSession, name string, args map[string]any) (string, bool) {
	t.Helper()
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatal(err)
	}
	return res.Content[0].(*mcp.TextContent).Text, res.IsError
}

// An add-on's tool is served as the server's own: counted under its name,
// run as the agent calling, and its error is the tool's.
func TestExtend_ServesAnAddOnsTool(t *testing.T) {
	ps, cs, counted := extended(t)
	text, isErr := callText(t, cs, "notes", map[string]any{"action": "add", "payload": map[string]any{"text": "hi"}})
	if want := "hi: {UserID:7 MemberID:0 WorkspaceID:100 ContentID:50 TaskID:42 OwnAccount:<nil>}, mcp in 100"; isErr || text != want {
		t.Errorf("notes add = %q (error: %v), want %q", text, isErr, want)
	}
	if text, isErr := callText(t, cs, "notes", map[string]any{"action": "add", "payload": map[string]any{"text": ""}}); !isErr || !strings.Contains(text, "a note has text") {
		t.Errorf("a refused note = %q (error: %v)", text, isErr)
	}
	// A flat call is folded into a payload, as for the server's own.
	if text, isErr := callText(t, cs, "notes", map[string]any{"action": "add", "text": "flat"}); isErr || !strings.HasPrefix(text, "flat:") {
		t.Errorf("a flat call = %q (error: %v)", text, isErr)
	}
	if strings.Join(*counted, ",") != "notes,notes,notes" {
		t.Errorf("counted %v", *counted)
	}
	if text, _ := callText(t, cs, "help", map[string]any{"action": "notes"}); !strings.Contains(text, "add") {
		t.Errorf("help notes = %q", text)
	}
	if !ps.isActionTool("notes") || !ps.isActionTool("task") || ps.isActionTool("nothing") {
		t.Error("isActionTool does not know the add-on's tool")
	}
	tools, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range tools.Tools {
		if tool.Name == "notes" && (tool.Annotations == nil || tool.Annotations.Title != "Notes" || tool.Annotations.ReadOnlyHint) {
			t.Errorf("notes is listed %+v", tool.Annotations)
		}
	}
}

// The add-on's tool reference is served beside the built-in skill, whose
// table of tools names it.
func TestExtend_ServesTheReferences(t *testing.T) {
	_, cs, _ := extended(t)
	ctx := context.Background()
	rs, err := cs.ReadResource(ctx, &mcp.ReadResourceParams{URI: "skill://agentrq/references/notes.md"})
	if err != nil || rs.Contents[0].Text != "# Notes\n" {
		t.Fatalf("the reference: %+v, %v", rs, err)
	}
	rs, err = cs.ReadResource(ctx, &mcp.ReadResourceParams{URI: workspaceSkillURI})
	if err != nil {
		t.Fatal(err)
	}
	md := rs.Contents[0].Text
	row := "| `notes` | The workspace's notes \\| all of them. | [notes.md](references/notes.md) |\n| `help` |"
	if !strings.Contains(md, row) || strings.Contains(md, "`plain`") {
		t.Errorf("SKILL.md does not list notes before help:\n%s", md)
	}
}

// Workspace get says and answers the add-ons' parts.
func TestExtend_WorkspaceGet(t *testing.T) {
	failing := errors.New("no notes")
	var fail bool
	ps, _, _ := extended(t, addon.WorkspaceGet{Summary: "And its notes."}, addon.WorkspaceGet{Text: func(ctx context.Context, call addon.ToolCall) (string, error) {
		if fail {
			return "", failing
		}
		return fmt.Sprintf("\nNotes of %d, %s", call.WorkspaceID, entity.GetOrigin(ctx)), nil
	}})
	if s := ps.workspaceGetSummary(); s != "Get this workspace's title and mission description. And its notes." {
		t.Errorf("summary %q", s)
	}
	ps.SetTaskCounter(func(context.Context, ListTasksFilter) (int64, error) { return 0, nil })
	res, _, _ := ps.handleGetWorkspace(context.Background(), nil, nil)
	if text := res.Content[0].(*mcp.TextContent).Text; res.IsError || !strings.HasSuffix(text, "\nNotes of 100, mcp") {
		t.Errorf("get = %q", text)
	}
	fail = true
	res, _, _ = ps.handleGetWorkspace(context.Background(), nil, nil)
	if text := res.Content[0].(*mcp.TextContent).Text; !res.IsError || !strings.Contains(text, "no notes") {
		t.Errorf("a part that fails: %q", text)
	}
}

// With no add-on part, the server is as it was.
func TestExtend_Nothing(t *testing.T) {
	ps := &WorkspaceServer{}
	ps.Extend(nil, nil)
	if ps.addOnTools != nil || ps.addOnGets != nil {
		t.Error("extended with nothing")
	}
	if text, err := ps.addOnGetText(context.Background(), nil); text != "" || err != nil {
		t.Errorf("no part answered %q, %v", text, err)
	}
}

func TestAddOnToolAnnotations(t *testing.T) {
	read := addon.NewToolAction("get", "Get.", func(context.Context, addon.ToolCall, struct{}) (string, error) { return "", nil })
	read.Reads = true
	write := addon.NewToolAction("set", "Set.", func(context.Context, addon.ToolCall, struct{}) (string, error) { return "", nil })
	if a := AddOnToolAnnotations(addon.Tool{Title: "R", Actions: []addon.ToolAction{read}, Overwrites: true}); !a.ReadOnlyHint || a.Title != "R" {
		t.Errorf("reads only: %+v", a)
	}
	if a := AddOnToolAnnotations(addon.Tool{Actions: []addon.ToolAction{read, write}, Overwrites: true}); a.ReadOnlyHint || a.DestructiveHint == nil || !*a.DestructiveHint {
		t.Errorf("overwrites: %+v", a)
	}
	if a := AddOnToolAnnotations(addon.Tool{Actions: []addon.ToolAction{write}}); a.ReadOnlyHint || a.DestructiveHint == nil || *a.DestructiveHint {
		t.Errorf("writes: %+v", a)
	}
}

func TestAddOnSkillFiles(t *testing.T) {
	tools := []addon.Tool{{Name: "notes", Summary: "Notes.", Reference: "# Notes"}}
	if AddOnSkillFiles([]byte("x"), []addon.Tool{{Name: "plain"}}) != nil {
		t.Error("a tool with no reference added files")
	}
	// A table of two columns gets a row of two.
	got := AddOnSkillFiles([]byte("| Tool | Use |\n|--|--|\n| `help` | Help |\n"), tools)
	if string(got["SKILL.md"]) != "| Tool | Use |\n|--|--|\n| `notes` | Notes. |\n| `help` | Help |\n" || string(got["references/notes.md"]) != "# Notes" {
		t.Errorf("two columns: %q", got)
	}
	// With no help row, the rows go at the end.
	if got := AddOnSkillFiles([]byte("# Skill\n"), tools); string(got["SKILL.md"]) != "# Skill\n| `notes` | Notes. |\n" {
		t.Errorf("no help row: %q", got["SKILL.md"])
	}
}

func TestToolNameTaken(t *testing.T) {
	for name, want := range map[string]bool{"task": true, "help": true, "siteTools": true, "reply": true, "notes": false} {
		if ToolNameTaken(name) != want {
			t.Errorf("ToolNameTaken(%q) = %v", name, !want)
		}
	}
}

// NewTypedToolAction decodes a payload into the type it is given.
func TestNewTypedToolAction(t *testing.T) {
	var got any
	a := NewTypedToolAction("add", "Add.", addon.NewToolAction("add", "", func(context.Context, addon.ToolCall, noteParams) (string, error) { return "", nil }).Payload(),
		func(_ context.Context, _ *mcp.CallToolRequest, p any) (*mcp.CallToolResult, any, error) {
			got = p
			return textResult("ok"), nil, nil
		})
	if res, _, _ := RunAction(context.Background(), nil, nil, "notes", []ToolAction{a}, "add", map[string]any{"text": "hi"}); res.IsError || got != (noteParams{Text: "hi"}) {
		t.Errorf("ran with %#v: %+v", got, res)
	}
}

// A call the server cannot make, such as one whose workspace cannot be
// read, is the tool's error, and its action does not run.
func TestAddOnActions_ACallThatFails(t *testing.T) {
	var counted int
	actions := AddOnActions(notesTool(), func(context.Context, *mcp.CallToolRequest) { counted++ },
		func(ctx context.Context, _ *mcp.CallToolRequest) (context.Context, addon.ToolCall, error) {
			return ctx, addon.ToolCall{}, errors.New("no workspace")
		})
	res, _, _ := RunAction(context.Background(), nil, nil, "notes", actions, "add", map[string]any{"text": "hi"})
	if text := res.Content[0].(*mcp.TextContent).Text; !res.IsError || text != "no workspace" || counted != 1 {
		t.Errorf("answered %q (error: %v), counted %d", text, res.IsError, counted)
	}
}

// An add-on's action of the own person alone is refused as the server's own
// are, before it runs.
func TestAnAddOnsOwnAccountActionIsAskedAbout(t *testing.T) {
	ran := false
	a := addon.NewToolAction("keep", "Keep.", func(context.Context, addon.ToolCall, struct{}) (string, error) {
		ran = true
		return "kept", nil
	})
	a.OwnAccountOnly = true
	actions := AddOnActions(addon.Tool{Name: "vault", Actions: []addon.ToolAction{a}},
		func(context.Context, *mcp.CallToolRequest) {},
		func(ctx context.Context, _ *mcp.CallToolRequest) (context.Context, addon.ToolCall, error) {
			return ctx, addon.ToolCall{}, nil
		})
	if res, _, _ := RunAction(context.Background(), nil, nil, "vault", actions, "keep", nil); !res.IsError || ran {
		t.Errorf("with nobody to ask: %+v, ran %v", res, ran)
	}
	refuse := func(context.Context) error { return auth.ErrAgentNotOwner }
	res, _, _ := RunAction(context.Background(), nil, refuse, "vault", actions, "keep", nil)
	if text := res.Content[0].(*mcp.TextContent).Text; !res.IsError || ran || text != "vault.keep: "+auth.ErrAgentNotOwner.Error() {
		t.Errorf("refused: %q, ran %v", text, ran)
	}
	allow := func(context.Context) error { return nil }
	if res, _, _ := RunAction(context.Background(), nil, allow, "vault", actions, "keep", nil); res.IsError || !ran {
		t.Errorf("allowed: %+v, ran %v", res, ran)
	}
}
