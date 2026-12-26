// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/service/mcp"
	mock_idgen "github.com/agentrq/agentrq/backend/internal/service/mocks/idgen"
	"github.com/golang/mock/gomock"
	"github.com/mustafaturan/monoflake"
)

// askingServer is a manager's server whose questions are told on posted, and
// the statuses they are closed with on closed.
func askingServer(t *testing.T) (m *Manager, ps *WorkspaceServer, posted chan struct{}, closed chan any) {
	t.Helper()
	ids := mock_idgen.NewMockService(gomock.NewController(t))
	ids.EXPECT().NextID().Return(int64(700)).AnyTimes()
	posted, closed = make(chan struct{}, 4), make(chan any, 4)
	m = NewManager(func(int64, string) *WorkspaceServer {
		return &WorkspaceServer{
			idgen: ids,
			getTask: func(_ context.Context, id int64) (entity.Task, error) {
				return entity.Task{ID: id, Status: "ongoing", Assignee: "agent"}, nil
			},
			reply: func(context.Context, string, string, []entity.Attachment, any) (int64, error) {
				posted <- struct{}{}
				return 335, nil
			},
			updateMessageMetadata: func(_ context.Context, _, _ int64, metadata any) error {
				closed <- metadata.(map[string]any)["status"]
				return nil
			},
		}
	})
	return m, m.Get(1, "u"), posted, closed
}

func question() ElicitParams {
	return ElicitParams{TaskID: monoflake.ID(1).String(), Message: "q?", Mode: "url", URL: "https://example.com", TimeoutSeconds: 60}
}

func within[T any](t *testing.T, what string, ch <-chan T) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-time.After(5 * time.Second):
		t.Fatalf("timed out waiting for %s", what)
		panic("unreachable")
	}
}

// The agent's client drops its connection mid-question: its answer could
// reach nobody, so the question closes rather than wait out its timeout.
func TestAQuestionClosesWhenItsCallerDisconnects(t *testing.T) {
	_, ps, posted, closed := askingServer(t)
	srv := mcp.NewServer(&mcp.Implementation{Name: "t", Version: "1"}, nil)
	mcp.AddTool(srv, &mcp.Tool{Name: "ask"}, func(ctx context.Context, req *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, any, error) {
		return ps.handleElicit(ctx, req, question())
	})
	hs := httptest.NewServer(mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return srv }, nil))
	t.Cleanup(hs.Close)

	post := func(ctx context.Context, session, body string) (*http.Response, error) {
		req, _ := http.NewRequestWithContext(ctx, http.MethodPost, hs.URL, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		if session != "" {
			req.Header.Set("Mcp-Session-Id", session)
		}
		return http.DefaultClient.Do(req)
	}
	init, err := post(context.Background(), "", `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25","capabilities":{},"clientInfo":{"name":"c","version":"1"}}}`)
	if err != nil {
		t.Fatal(err)
	}
	init.Body.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		if res, err := post(ctx, init.Header.Get("Mcp-Session-Id"), `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"ask","arguments":{}}}`); err == nil {
			res.Body.Close()
		}
	}()
	within(t, "the question", posted)
	cancel()
	if got := within(t, "the question to close", closed); got != "cancel" {
		t.Errorf("the question closed as %v, want cancel", got)
	}
}

// A shutdown closes the open questions and tells their agents, and asks no
// new ones.
func TestQuestionsCloseAsTheServerStops(t *testing.T) {
	m, ps, posted, closed := askingServer(t)
	answer := make(chan *mcp.CallToolResult, 1)
	ask := func() {
		res, _, _ := ps.handleElicit(context.Background(), nil, question())
		answer <- res
	}
	told := func() {
		t.Helper()
		res := within(t, "the agent's answer", answer)
		if text, _ := json.Marshal(res.Content); !res.IsError || !strings.Contains(string(text), "the server is restarting") {
			t.Errorf("the agent was told %s (error %v)", text, res.IsError)
		}
	}
	go ask()
	within(t, "the question", posted)
	m.CloseQuestions()
	m.CloseQuestions() // a second call is harmless
	if got := within(t, "the question to close", closed); got != "cancel" {
		t.Errorf("the question closed as %v, want cancel", got)
	}
	told()

	go ask()
	told()
	if len(posted) != 0 {
		t.Error("a question was asked while the server stops")
	}
}
