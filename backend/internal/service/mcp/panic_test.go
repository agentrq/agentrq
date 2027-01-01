// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/agentrq/agentrq/backend/internal/service/mcp/jsonrpc"
)

// panicking is a server with a tool that panics, one that answers, a resource
// that panics and a roots notification that does too.
func panicking() *Server {
	s := newTestServer(nil)
	AddTool(s, &Tool{Name: "boom"}, func(context.Context, *CallToolRequest, any) (*CallToolResult, any, error) {
		panic("boom")
	})
	AddTool(s, &Tool{Name: "fine"}, func(context.Context, *CallToolRequest, any) (*CallToolResult, any, error) {
		return &CallToolResult{}, nil, nil
	})
	s.AddReceivingMiddleware(func(next MethodHandler) MethodHandler {
		return func(ctx context.Context, method string, req Request) (Result, error) {
			if method == notificationRootsListChanged {
				panic("boom")
			}
			return next(ctx, method, req)
		}
	})
	return s
}

func wantPanicked(t *testing.T, resp *jsonrpc.Response) {
	t.Helper()
	e := errorOf(t, resp)
	if e.Code != jsonrpc.CodeInternalError || e.Message != errPanicked.Message {
		t.Fatalf("error = %d %q", e.Code, e.Message)
	}
}

func TestAPanicFailsItsCallAlone(t *testing.T) {
	s := panicking()
	p, other := connectPeer(t, s), connectPeer(t, s)
	p.handshake(ProtocolVersion20250618)
	other.handshake(ProtocolVersion20250618)

	wantPanicked(t, p.call(1, methodCallTool, map[string]any{"name": "boom"}))
	// A notification has no answer: the session goes on to the next message.
	p.notify(notificationRootsListChanged, nil)
	// The id is free again, the session goes on, and so does the other one.
	for _, peer := range []*peer{p, other} {
		if resp := peer.call(1, methodCallTool, map[string]any{"name": "fine"}); resp.Error != nil {
			t.Fatal(resp.Error)
		}
	}
}

func TestAPanicFailsItsCallOverHTTP(t *testing.T) {
	s := panicking()
	h := shHandler(s, nil)
	init := shDo(h, shReq(http.MethodPost, `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"c","version":"1"}}}`))
	id := init.Header().Get("Mcp-Session-Id")
	call := func(tool string) string {
		return shDo(h, shReq(http.MethodPost, `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"`+tool+`"}}`, "Mcp-Session-Id", id, "Mcp-Protocol-Version", "2025-06-18")).Body.String()
	}
	if got := call("boom"); !strings.Contains(got, errPanicked.Message) || strings.Contains(got, `"boom"`) {
		t.Fatalf("answer = %s", got)
	}
	if got := call("fine"); !strings.Contains(got, `"result"`) {
		t.Fatalf("answer = %s", got)
	}
}
