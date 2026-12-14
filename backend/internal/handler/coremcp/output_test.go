// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package coremcp

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"

	mcpevent "github.com/agentrq/agentrq/backend/internal/controller/mcp"
	"github.com/agentrq/agentrq/backend/internal/service/mcp"
)

// Every supervisor tool declares the workspace server's generic output
// schema: an action, its text, and any data.
func TestEveryToolDeclaresTheGenericOutputSchema(t *testing.T) {
	want, _ := json.Marshal(mcpevent.ActionOutputSchema())
	for _, tool := range listedTools(t) {
		got, _ := json.Marshal(tool.OutputSchema)
		var g, w any
		_ = json.Unmarshal(got, &g)
		_ = json.Unmarshal(want, &w)
		if !reflect.DeepEqual(g, w) {
			t.Errorf("tool %q's output schema = %s, want %s", tool.Name, got, want)
		}
	}
}

// The help tool answers with the generic structured result.
func TestHelpAnswersStructured(t *testing.T) {
	srv := NewServer(&taskCrud{}, "https://agentrq.example", nil)
	ctx := context.Background()
	serverTransport, clientTransport := mcp.NewInMemoryTransports()
	ss, err := srv.server.Connect(ctx, serverTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ss.Close() })
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "0"}, nil).Connect(ctx, clientTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cs.Close() })

	res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "help", Arguments: map[string]any{"action": "task"}})
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(res.StructuredContent)
	var got mcpevent.ActionResult
	_ = json.Unmarshal(b, &got)
	if got.Action != "help" || got.Text == "" || got.Text != res.Content[0].(*mcp.TextContent).Text || got.Data != nil {
		t.Errorf("help answered %s", b)
	}
}

// A JSON result is the action's data too.
func TestJSONResponse_IsTheResultsData(t *testing.T) {
	res := jsonResponse(map[string]any{"id": "x"})
	if string(res.StructuredContent.(json.RawMessage)) != `{"id":"x"}` || toolText(res) != `{"id":"x"}` {
		t.Errorf("answered %q with data %v", toolText(res), res.StructuredContent)
	}
}
