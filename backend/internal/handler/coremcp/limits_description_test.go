// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package coremcp

import (
	"encoding/json"
	"strings"
	"testing"

	mcpevent "github.com/agentrq/agentrq/backend/internal/controller/mcp"
	"github.com/agentrq/agentrq/backend/internal/service/mcp"
)

// An agent learns a name or value limit from a tool's description or a field's
// help, never first from a refusal.
func TestLimitsAreStatedBeforeTheyRefuse(t *testing.T) {
	server := NewServer(&mockEventCrud{}, "https://agentrq.example", nil)
	help := func(actions []mcpevent.ToolAction, action string) string {
		b, err := json.Marshal(mcpevent.ActionHelp("tool", actions, action).Content[0].(*mcp.TextContent).Text)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	descriptions := map[string]string{}
	for _, tool := range listedTools(t) {
		descriptions[tool.Name] = tool.Description
	}

	const resourceName = "^[a-z][a-z0-9_]{0,128}$"
	for where, c := range map[string]struct {
		text, want string
	}{
		"events description":         {descriptions["events"], "at most 129 characters"},
		"workflows description":      {descriptions["workflows"], "name, formed as an event's"},
		"events.create help":         {help(server.eventsActions(), "create"), resourceName},
		"workflows.create help":      {help(server.workflowsActions(), "create"), resourceName},
		"workflows.update help":      {help(server.workflowsActions(), "update"), resourceName},
		"workspace.create help":      {help(server.workspaceActions(), "create"), "at most 128 characters"},
		"workspace.update help":      {help(server.workspaceActions(), "update"), "at most 128 characters"},
		"task.create help":           {help(server.taskActions(), "create"), "at most 255 characters"},
		"events.createTrigger title": {help(server.eventsActions(), "createTrigger"), "Task title, at most 255 characters"},
		"events.updateTrigger title": {help(server.eventsActions(), "updateTrigger"), "Task title, at most 255 characters"},
		"workflows.createStep title": {help(server.workflowsActions(), "createStep"), "Task title, at most 255 characters"},
		"task.create files":          {help(server.taskActions(), "create"), "A file may be 4 MB unless"},
		"skills.search help":         {help(server.skillsActions(), "search"), "3 to 256 characters"},
	} {
		if !strings.Contains(c.text, c.want) {
			t.Errorf("%s does not say %q:\n%s", where, c.want, c.text)
		}
	}
}
