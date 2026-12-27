// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	mcpctrl "github.com/agentrq/agentrq/backend/internal/controller/mcp"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/gofiber/fiber/v3"
	"github.com/mustafaturan/monoflake"
)

// An answer an archived workspace does not take is neither held for the agent
// nor closes the question: the person is told why.
func TestRespondToElicitation_AnArchivedWorkspaceSaysSo(t *testing.T) {
	userID := monoflake.ID(100).String()
	crudCtrl := &mockCrudElicitation{closeFunc: func(context.Context, entity.CloseExpiredElicitationRequest) (*entity.CloseExpiredElicitationResponse, error) {
		t.Error("the question was closed")
		return &entity.CloseExpiredElicitationResponse{}, nil
	}}
	crudCtrl.checkWorkspaceAccessFunc = func(context.Context, int64, string) (bool, error) { return true, nil }
	server := &fakeWorkspaceServer{elicitHeld: true, elicitErr: mcpctrl.ErrArchivedAnswer}
	h := &handler{crud: crudCtrl, mcpManager: &fakeMCPManager{server: server}}
	app := fiber.New()
	app.Post("/api/v1/workspaces/:id/tasks/:taskID/elicitation", func(c fiber.Ctx) error {
		c.Locals("user_id", userID)
		return h.respondToElicitation()(c)
	})
	req := httptest.NewRequest(http.MethodPost,
		"/api/v1/workspaces/"+monoflake.ID(1).String()+"/tasks/"+monoflake.ID(2).String()+"/elicitation",
		bytes.NewBufferString(`{"requestId":"req-1","action":"accept"}`))
	req.Header.Set("Content-Type", "application/json")
	resp, err := app.Test(req)
	if err != nil {
		t.Fatal(err)
	}
	// The web app shows error as it is: a string, as this route's others.
	var body struct {
		Error string `json:"error"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&body)
	if resp.StatusCode != http.StatusConflict || body.Error != mcpctrl.ErrArchivedAnswer.Error() {
		t.Errorf("got %d %q", resp.StatusCode, body.Error)
	}
}
