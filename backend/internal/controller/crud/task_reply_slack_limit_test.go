// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"context"
	"testing"
	"time"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/agentrq/agentrq/backend/internal/service/ratelimit"
	"github.com/golang/mock/gomock"
)

// replies sends n replies to one task within one second, through the real
// per-person limiter, and returns how many landed.
func replies(t *testing.T, ctx context.Context, n int) int {
	t.Helper()
	e := newTestController(t)
	e.controller.(*controller).limiter = ratelimit.New()
	var id int64 = 100
	e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(1), testUserID).Return(activeWorkspace(), nil).AnyTimes()
	e.repo.EXPECT().GetTaskRow(gomock.Any(), int64(1), int64(10), testUserID).Return(model.Task{ID: 10, WorkspaceID: 1, Status: "ongoing"}, nil).AnyTimes()
	e.idgen.EXPECT().NextID().DoAndReturn(func() int64 { id++; return id }).AnyTimes()
	e.repo.EXPECT().CreateMessage(gomock.Any(), gomock.Any()).Return(nil).AnyTimes()
	e.repo.EXPECT().UpdateTask(gomock.Any(), gomock.Any(), base.ResumeIfBlocked).Return(model.Task{ID: 10, WorkspaceID: 1}, nil).AnyTimes()
	e.repo.EXPECT().GetTask(gomock.Any(), int64(1), int64(10), testUserID).Return(model.Task{ID: 10, WorkspaceID: 1}, nil).AnyTimes()

	// Start early in a second, so all n fall within it.
	if ms := time.Now().Nanosecond() / int(time.Millisecond); ms > 500 {
		time.Sleep(time.Duration(1000-ms) * time.Millisecond)
	}
	landed := 0
	for i := range n {
		_, err := e.controller.ReplyToTask(ctx, entity.ReplyToTaskRequest{WorkspaceID: 1, TaskID: 10, Text: "hi", UserID: testUserIDStr, SlackUser: "U1"})
		switch {
		case err == nil:
			landed++
		case err.Error() != "rate limit exceeded":
			t.Fatalf("reply %d: %v", i, err)
		}
	}
	return landed
}

// Slack signs and caps its own events, and a reply refused after Slack's
// event was acknowledged would be lost: a burst of replies from Slack all
// land, while the same burst from the API still stops at the per-person
// limit of five a second.
func TestRepliesFromSlackSkipThePerPersonLimit(t *testing.T) {
	if got := replies(t, entity.WithOrigin(context.Background(), entity.OriginSlack), 10); got != 10 {
		t.Errorf("%d of 10 Slack replies landed, want 10", got)
	}
	for _, origin := range []entity.Origin{entity.OriginInvalid, entity.OriginAPI, entity.OriginMCP, entity.OriginScheduler} {
		if got := replies(t, entity.WithOrigin(context.Background(), origin), 10); got != 5 {
			t.Errorf("%s: %d of 10 replies landed, want 5", origin, got)
		}
	}
}
