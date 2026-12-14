// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"reflect"
	"testing"

	"github.com/agentrq/agentrq/backend/internal/service/mcp"
)

// Every tool declares the one generic output schema: an action, its text,
// and any data.
func TestEveryToolDeclaresTheGenericOutputSchema(t *testing.T) {
	want, _ := json.Marshal(ActionOutputSchema())
	var wantSchema map[string]any
	_ = json.Unmarshal(want, &wantSchema)
	for _, tool := range toolsOverTheWire(t) {
		if got := tool["outputSchema"]; !reflect.DeepEqual(got, wantSchema) {
			t.Errorf("tool %q's output schema = %v, want %v", tool["name"], got, wantSchema)
		}
	}
}

// A call over the wire answers with the generic structured result beside the
// text it always gave.
func TestAToolCallAnswersStructured(t *testing.T) {
	srv := newProtocolTestServer(t)
	const version = "2025-06-18"
	_, _, hdr := mcpPost(t, srv.URL, map[string]string{"MCP-Protocol-Version": version},
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"`+version+
			`","capabilities":{},"clientInfo":{"name":"probe","version":"1"}}}`)
	status, out, _ := mcpPost(t, srv.URL,
		map[string]string{"MCP-Protocol-Version": version, "Mcp-Session-Id": hdr.Get("Mcp-Session-Id")},
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"help","arguments":{"action":"task"}}}`)
	if status != http.StatusOK {
		t.Fatalf("tools/call: %d %s", status, out)
	}
	var env struct {
		Result struct {
			Content []struct {
				Text string `json:"text"`
			} `json:"content"`
			StructuredContent ActionResult `json:"structuredContent"`
		} `json:"result"`
	}
	if err := json.Unmarshal(out, &env); err != nil {
		t.Fatalf("decode %s: %v", out, err)
	}
	got := env.Result.StructuredContent
	if got.Action != "help" || got.Text == "" || len(env.Result.Content) != 1 || got.Text != env.Result.Content[0].Text || got.Data != nil {
		t.Errorf("help answered %s", out)
	}
}

func TestActionOutput(t *testing.T) {
	res, out, err := ActionOutput("get", nil)
	if err != nil || res == nil || !reflect.DeepEqual(out, ActionResult{Action: "get"}) {
		t.Errorf("no result = %+v, %+v, %v; want an empty text", res, out, err)
	}

	failed := toolError("no such task")
	res, out, err = ActionOutput("get", failed)
	if res != failed || out != nil || err != nil {
		t.Errorf("a failure = %+v, %+v, %v; want it as it was, with no structured result", res, out, err)
	}

	res, out, _ = ActionOutput("read", DataResult(map[string]any{"id": "x", "version": 2}))
	got := out.(ActionResult)
	if got.Action != "read" || got.Text != `{"id":"x","version":2}` || string(got.Data.(json.RawMessage)) != got.Text || res.StructuredContent != nil {
		t.Errorf("a data result = %+v (structured %v)", got, res.StructuredContent)
	}

	res, out, _ = ActionOutput("list", &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "a"}, &mcp.ImageContent{MIMEType: "image/png"}, &mcp.TextContent{Text: "b"}}})
	if got := out.(ActionResult); got.Text != "ab" || got.Data != nil {
		t.Errorf("mixed content = %+v, want its text joined and no data", got)
	}
}

// A handler's error is the call's, with no structured result.
func TestRunAction_PassesOnAHandlerError(t *testing.T) {
	boom := errors.New("boom")
	actions := []ToolAction{NewToolAction("go", "Fails.", func(context.Context, *mcp.CallToolRequest, struct{}) (*mcp.CallToolResult, any, error) {
		return nil, nil, boom
	})}
	res, out, err := RunAction(context.Background(), nil, "t", actions, "go", nil)
	if res != nil || out != nil || err != boom {
		t.Errorf("RunAction = %+v, %+v, %v; want the handler's error", res, out, err)
	}
}
