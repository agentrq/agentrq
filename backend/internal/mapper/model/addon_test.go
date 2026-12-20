// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package model

import (
	"context"
	"reflect"
	"testing"

	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/internal/data/attribution"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
)

// A message is put down, as the repository puts it down, to the agent and
// workspace ctx names when it names none itself.
func TestFromMessageModelToAddOnMessage(t *testing.T) {
	ctx := attribution.WithAgent(attribution.WithWorkspace(context.Background(), 5), attribution.Agent{ID: 6})
	task := model.Task{ID: 2, UserID: 3, WorkspaceID: 4}
	card := []byte(`{"type":"a2ui"}`)
	got := FromMessageModelToAddOnMessage(ctx, task, model.Message{ID: 1, Sender: "agent", Text: "t", Metadata: card})
	want := addon.Message{ID: 1, TaskID: 2, UserID: 3, WorkspaceID: 4, Sender: "agent", Text: "t", Card: card, ByWorkspaceID: 5, AgentID: 6}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}
	// Its own names stay; a person's message names no agent.
	got = FromMessageModelToAddOnMessage(ctx, task, model.Message{ID: 1, Sender: "agent", ByWorkspaceID: 8, AgentID: 9})
	if got.ByWorkspaceID != 8 || got.AgentID != 9 || got.Card != nil {
		t.Errorf("its own names: %+v", got)
	}
	if got = FromMessageModelToAddOnMessage(ctx, task, model.Message{Sender: "human"}); got.AgentID != 0 || got.ByWorkspaceID != 5 {
		t.Errorf("a person's: %+v", got)
	}
}

func TestAddOnCard(t *testing.T) {
	for in, want := range map[string]bool{`{"type":"a2ui"}`: true, `{"type":"plan"}`: false, `nope`: false, ``: false} {
		if got := AddOnCard([]byte(in)) != nil; got != want {
			t.Errorf("AddOnCard(%q) = %v", in, got)
		}
	}
}

func TestFromTaskModelToAddOnTask(t *testing.T) {
	got := FromTaskModelToAddOnTask(model.Task{ID: 1, UserID: 2, WorkspaceID: 3, Title: "t", Status: "ongoing", CreatedAt: at, UpdatedAt: at.Add(1), Body: "b"})
	if want := (addon.Task{ID: 1, UserID: 2, WorkspaceID: 3, Title: "t", Status: "ongoing", CreatedAt: at, UpdatedAt: at.Add(1)}); got != want {
		t.Errorf("got %+v, want %+v", got, want)
	}
}

func TestAddOnCaller(t *testing.T) {
	ctx := attribution.WithAgent(entity.WithAgentWorkspace(entity.WithOrigin(context.Background(), entity.OriginMCP), 5), attribution.Agent{ID: 6})
	if got := AddOnCaller(ctx); got != (addon.Caller{Origin: "mcp", WorkspaceID: 5, AgentID: 6}) {
		t.Errorf("got %+v", got)
	}
	if got := AddOnCaller(context.Background()); got != (addon.Caller{Origin: "invalid"}) {
		t.Errorf("no one: %+v", got)
	}
}

// An add-on's task is the server's create request: not started, for an
// agent unless it says otherwise, by an agent when the supervisor or an MCP
// call makes it, its files typed as ones a browser cannot run.
func TestFromAddOnNewTaskToCreateTaskRequest(t *testing.T) {
	ctx := context.Background()
	rq := FromAddOnNewTaskToCreateTaskRequest(ctx, addon.NewTask{UserID: 2, WorkspaceID: 201, Title: "t", Body: "b", ChosenModel: "m",
		Attachments: []addon.File{{Filename: "s.svg", MimeType: "image/svg+xml", Data: []byte("x")}}})
	want := entity.Task{WorkspaceID: 201, CreatedBy: "human", Assignee: "agent", Title: "t", Body: "b", Status: "notstarted", ChosenModel: "m",
		Attachments: []entity.Attachment{{Filename: "s.svg", MimeType: "application/octet-stream", Data: "eA=="}}}
	if rq.UserID != monoflake.ID(2).String() || rq.BySupervisor || !reflect.DeepEqual(rq.Task, want) {
		t.Errorf("request %+v", rq)
	}
	if rq := FromAddOnNewTaskToCreateTaskRequest(ctx, addon.NewTask{}); rq.Task.Attachments != nil {
		t.Errorf("no files: %+v", rq.Task.Attachments)
	}
	if rq := FromAddOnNewTaskToCreateTaskRequest(ctx, addon.NewTask{BySupervisor: true}); rq.Task.CreatedBy != "agent" || !rq.BySupervisor {
		t.Errorf("by the supervisor: %+v", rq)
	}
	if rq := FromAddOnNewTaskToCreateTaskRequest(entity.WithOrigin(ctx, entity.OriginMCP), addon.NewTask{Assignee: "human"}); rq.Task.CreatedBy != "agent" || rq.Task.Assignee != "human" {
		t.Errorf("over MCP: %+v", rq)
	}
}
