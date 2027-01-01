// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import "github.com/agentrq/agentrq/backend/internal/controller/mcp"

// agentTurns is the MCP manager as crud.Turns: the CRUD controller is made
// before it, and set on it before anything is served.
type agentTurns struct{ *mcp.Manager }
