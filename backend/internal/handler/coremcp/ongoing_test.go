// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package coremcp

import (
	"fmt"
	"strings"
	"testing"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/service/mcp"
	"github.com/mustafaturan/monoflake"
)

func TestARefusedStartNamesTheTaskToASupervisor(t *testing.T) {
	rs := errorResponse(fmt.Errorf("start: %w", &entity.OngoingTaskError{WorkspaceID: 1, TaskID: 11, Title: "Fix the login"}))
	text := rs.Content[0].(*mcp.TextContent).Text
	if !rs.IsError || !strings.Contains(text, "«Fix the login» (taskId "+monoflake.ID(11).String()) {
		t.Errorf("%v %q", rs.IsError, text)
	}
}
