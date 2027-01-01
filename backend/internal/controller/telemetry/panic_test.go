// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package telemetry

import (
	"testing"

	"github.com/agentrq/agentrq/backend/internal/controller/mcp"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"

	"github.com/agentrq/agentrq/backend/internal/service/recovery/recoverytest"
)

// Each of these panics, having nothing to work with: without its recover the
// test binary ends.
func TestAPanicCountingOrWritingIsRecovered(t *testing.T) {
	full := make(chan model.Telemetry)
	close(full)
	c := &controller{queue: full}
	recoverytest.Want(t, "[telemetry] counting an event", func() {
		c.recordCRUD(entity.CRUDEvent{Action: entity.ActionTaskCreate})
	})
	recoverytest.Want(t, "[telemetry] counting an MCP call", func() {
		c.recordMCP(mcp.MCPEvent{Action: mcp.ActionMCPConnect, ClientID: 1})
	})
	recoverytest.Want(t, "[telemetry] writing a batch", func() { c.write([]model.Telemetry{{}}) })
}
