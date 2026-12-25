// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package coremcp

import (
	"cmp"
	"context"

	"github.com/agentrq/agentrq/backend/internal/service/mcp"

	mcpevent "github.com/agentrq/agentrq/backend/internal/controller/mcp"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/service/mcphint"
)

const errNoSupervisorWorkspace err = "this account has no supervisor workspace to write the Pano as"

func (s *WorkspaceServer) registerPanoTools() {
	mcp.AddTool(s.server, &mcp.Tool{Name: "pano", Description: mcpevent.PanoToolDescription, Annotations: mcphint.Overwrite("Read and write Pano docs"), InputSchema: mcpevent.ActionInputSchema[mcpevent.PanoParams](mcpevent.PanoActions(nil, "", 0))}, s.handlePano)
}

// handlePano runs the workspace server's pano tool for the supervisor, which
// writes as the account's supervisor workspace. For a fork of it, as on the
// workspace server, the parent is the author, and a doc is linked to the
// fork's own task.
func (s *WorkspaceServer) handlePano(ctx context.Context, req *mcp.CallToolRequest, args mcpevent.PanoParams) (*mcp.CallToolResult, any, error) {
	s.emitTelemetry(ctx, mcpevent.ActionMCPToolCall, "pano", 0)
	userID := getUserID(ctx)
	if userID == "" {
		return errorResponse(context.Canceled), nil, nil
	}
	w, err := s.supervisor(ctx, userID, true)
	if err != nil {
		return errorResponse(err), nil, nil
	}
	if w.ID == 0 {
		return errorResponse(errNoSupervisorWorkspace), nil, nil
	}
	return mcpevent.RunPano(entity.WithAgentWorkspace(ctx, w.ID), s.pano, userID, cmp.Or(w.ForkOfID, w.ID), args), nil, nil
}
