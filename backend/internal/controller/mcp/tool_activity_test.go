// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/agentrq/agentrq/backend/internal/controller/agentlink"
	"github.com/mustafaturan/monoflake"
)

// A call's activity goes on the workspace's stream as one toolCall.activity,
// in base62 ids and camelCase, the way every event names them.
func TestStreamToolCall(t *testing.T) {
	ps, events := newLinkServer(t)
	line := 7
	ps.StreamToolCall(context.Background(), 42, 900, agentlink.ToolActivity{
		Kind: "edit", Status: "running", Locations: []agentlink.Location{{Path: "a.go", Line: &line}, {Path: "b.go"}},
		Output: "done", Diff: "--- a.go\n", Added: 2, Removed: 1,
	})

	raw := strings.TrimSpace(strings.TrimPrefix(string(<-events), "data: "))
	var got map[string]any
	if err := json.Unmarshal([]byte(raw), &got); err != nil {
		t.Fatalf("the event %q did not parse: %v", raw, err)
	}
	payload, _ := json.Marshal(got["payload"])
	want := `{"added":2,"diff":"--- a.go\n","kind":"edit","locations":[{"line":7,"path":"a.go"},{"path":"b.go"}],"output":"done","removed":1,"status":"running",` +
		`"taskId":"` + monoflake.ID(42).String() + `","toolCallId":"` + monoflake.ID(900).String() + `","workspaceId":"` + monoflake.ID(100).String() + `"}`
	if got["type"] != "toolCall.activity" || string(payload) != want {
		t.Fatalf("streamed %s %s, want toolCall.activity %s", got["type"], payload, want)
	}
}
