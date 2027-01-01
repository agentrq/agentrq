// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

// A panic is what a refused id makes, while this instance's node lease is
// lapsed: none may leave a gone agent shown as connected.

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/service/eventbus"
	mock_pubsub "github.com/agentrq/agentrq/backend/internal/service/mocks/pubsub"
	"github.com/agentrq/agentrq/backend/internal/service/pubsub"
	"github.com/golang/mock/gomock"
)

func TestAPanicEndingASessionStillShowsItGone(t *testing.T) {
	ps, events := newLinkServer(t)
	ps.updateMessageMetadata = func(context.Context, int64, int64, any) error { panic("refused") }
	attachLink(ps, "acp1:a")
	ps.agentUsageMessages = map[string]map[string]usageMessageRef{"acp1:a": {"k": {taskID: 1, msgID: 2}}}
	connectedEvents(t, events)

	func() {
		defer func() {
			if recover() == nil {
				t.Error("no panic")
			}
		}()
		ps.DetachAgentLink(context.Background(), "acp1:a")
	}()
	if got := connectedEvents(t, events); len(got) != 1 || got[0] {
		t.Errorf("agent.connected events were %v, want [false]", got)
	}
}

func TestAPanicOnConnectStillCountsTheStreamGone(t *testing.T) {
	pub := mock_pubsub.NewMockService(gomock.NewController(t))
	panicked := make(chan struct{})
	pub.EXPECT().Publish(gomock.Any(), gomock.Any()).DoAndReturn(func(context.Context, pubsub.PublishRequest) (*pubsub.PublishResponse, error) {
		close(panicked)
		panic("refused")
	})
	listTasks := func(context.Context, ListTasksFilter) ([]entity.Task, error) { return nil, nil }
	ps := NewWorkspaceServer(
		1, 0, "user", "http://localhost",
		nil, nil, nil, nil, listTasks, nil, nil, nil, nil, nil,
		nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil,
		eventbus.New(), nil, nil, "icon", "name", "desc", nil, nil, nil, pub,
	)
	srv := httptest.NewServer(ps.Handler())
	t.Cleanup(srv.Close)
	req, _ := http.NewRequest(http.MethodGet, srv.URL, nil)
	req.Header.Set("Accept", "text/event-stream")
	req.Header.Set("Mcp-Session-Id", "gw")
	if resp, err := http.DefaultClient.Do(req); err == nil {
		_ = resp.Body.Close()
	}

	<-panicked
	deadline := time.Now().Add(5 * time.Second)
	for ps.isStreaming("gw") || ps.agentConnections.Load() != 0 {
		if time.Now().After(deadline) {
			t.Fatalf("still streaming %v with %d connections", ps.isStreaming("gw"), ps.agentConnections.Load())
		}
		time.Sleep(10 * time.Millisecond)
	}
}
