// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package livestream

import (
	"context"
	"errors"
	"testing"

	"github.com/golang/mock/gomock"

	"github.com/agentrq/agentrq/backend/internal/data/model"
	mock_repository "github.com/agentrq/agentrq/backend/internal/service/mocks/repository"
)

// The SSE payload carries the task's messages but never its tool calls: those
// arrive one at a time, and reloading them all on every event grew as N² (#921).
// The strict mock fails if the tool calls are read.
func TestTaskEventPayloadCarriesMessagesNotToolCalls(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	repo := mock_repository.NewMockRepository(ctrl)
	ctx := context.Background()

	repo.EXPECT().SystemGetTask(ctx, int64(7)).Return(model.Task{ID: 7, Title: "Ship it"}, nil)
	repo.EXPECT().ListMessages(ctx, int64(7)).Return([]model.Message{{ID: 1}, {ID: 2}}, nil)

	task, err := taskEventPayload(ctx, repo, 7)
	if err != nil {
		t.Fatalf("taskEventPayload: %v", err)
	}
	if len(task.Messages) != 2 {
		t.Errorf("expected 2 messages, got %d", len(task.Messages))
	}
	if task.ToolCalls != nil {
		t.Errorf("expected no tool calls, got %d", len(task.ToolCalls))
	}
}

// A relation that cannot be loaded is worth less than the event itself: the
// status change still reaches the client.
func TestTaskEventPayloadStillPublishesWhenARelationFails(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	repo := mock_repository.NewMockRepository(ctrl)
	ctx := context.Background()

	repo.EXPECT().SystemGetTask(ctx, int64(7)).Return(model.Task{ID: 7, Status: "completed"}, nil)
	repo.EXPECT().ListMessages(ctx, int64(7)).Return(nil, errors.New("messages unavailable"))

	task, err := taskEventPayload(ctx, repo, 7)
	if err != nil {
		t.Fatalf("taskEventPayload: %v", err)
	}
	if task.Status != "completed" {
		t.Errorf("expected the task itself, got status %q", task.Status)
	}
	if task.Messages != nil {
		t.Errorf("expected the failed messages to be left empty")
	}
}

// No task, no event: a payload for a task that cannot be read would be worse
// than silence, since the client would replace what it has with it.
func TestTaskEventPayloadFailsWhenTheTaskCannotBeRead(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	repo := mock_repository.NewMockRepository(ctrl)
	ctx := context.Background()

	repo.EXPECT().SystemGetTask(ctx, int64(7)).Return(model.Task{}, errors.New("task not found"))

	if _, err := taskEventPayload(ctx, repo, 7); err == nil {
		t.Fatal("expected an error when the task cannot be read")
	}
}
