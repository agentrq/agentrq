// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/internal/controller/agentlink"
	"github.com/agentrq/agentrq/backend/internal/controller/crud"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/service/signedin"
)

type mockCrudGetTask struct {
	crud.Controller
	got entity.GetTaskRequest
}

func (m *mockCrudGetTask) GetTask(_ context.Context, req entity.GetTaskRequest) (*entity.GetTaskResponse, error) {
	m.got = req
	return &entity.GetTaskResponse{Task: entity.Task{ID: req.TaskID, WorkspaceID: req.WorkspaceID}}, nil
}

// getTaskBody reads a task through the handler, with the agent's draft as the
// manager has it.
func getTaskBody(t *testing.T, draft *agentlink.DraftSnapshot) map[string]any {
	t.Helper()
	app := fiber.New()
	h := &handler{crud: &mockCrudGetTask{}, mcpManager: &fakeMCPManager{draft: draft}}
	app.Get("/api/v1"+_routePathTask, func(c fiber.Ctx) error {
		signedin.Set(c, monoflake.ID(100).String(), monoflake.ID(100).String())
		return h.getTask()(c)
	})
	resp, err := app.Test(httptest.NewRequest(http.MethodGet,
		"/api/v1/workspaces/"+monoflake.ID(1).String()+"/tasks/"+monoflake.ID(2).String(), nil))
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("GET task answered %v, %v", resp, err)
	}
	raw, _ := io.ReadAll(resp.Body)
	var body map[string]any
	if err := json.Unmarshal(raw, &body); err != nil {
		t.Fatalf("body %s: %v", raw, err)
	}
	return body
}

func TestGetTask_AgentDraft(t *testing.T) {
	t.Run("a task the agent is answering comes with the answer so far", func(t *testing.T) {
		body := getTaskBody(t, &agentlink.DraftSnapshot{Turn: 7, Text: "Hello", Thought: "Reading."})
		draft, _ := body["agentDraft"].(map[string]any)
		if draft["turn"] != float64(7) || draft["text"] != "Hello" || draft["thought"] != "Reading." {
			t.Fatalf("agentDraft = %+v", body["agentDraft"])
		}
	})

	t.Run("between turns there is none", func(t *testing.T) {
		if body := getTaskBody(t, nil); body["agentDraft"] != nil {
			t.Fatalf("agentDraft = %+v, want it absent", body["agentDraft"])
		}
	})
}
