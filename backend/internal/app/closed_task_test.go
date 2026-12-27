// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	mock_repo "github.com/agentrq/agentrq/backend/internal/service/mocks/repository"
	"github.com/golang/mock/gomock"
)

// refusals records what the servers were told to refuse, holding one card.
type refusals struct{ told []string }

func (r *refusals) HoldsCard(cardID int64) bool { return cardID == testCRUDMessage || cardID == 52 }

func (r *refusals) RefuseCardRequest(_ context.Context, cardID int64, metadata []byte) {
	r.told = append(r.told, fmt.Sprintf("card %d %s", cardID, metadata))
}

func (r *refusals) RefuseTaskRequests(_ context.Context, taskID int64) {
	r.told = append(r.told, fmt.Sprintf("task %d", taskID))
}

// A deleted task's requests are refused, and so is the one of a card that
// changed, as its card says; only a card waited on is read.
func TestRefuseWhenTaskClosed(t *testing.T) {
	repo := mock_repo.NewMockRepository(gomock.NewController(t))
	repo.EXPECT().SystemGetMessage(gomock.Any(), testCRUDMessage).Return(model.Message{Metadata: []byte(`{"taskClosed":"rejected"}`)}, nil)
	repo.EXPECT().SystemGetMessage(gomock.Any(), int64(52)).Return(model.Message{}, errors.New("down"))
	servers := &refusals{}
	for _, event := range []entity.CRUDEvent{
		{Action: entity.ActionMessageUpdate, ResourceID: testCRUDMessage},
		{Action: entity.ActionMessageUpdate, ResourceID: 52},
		{Action: entity.ActionMessageUpdate, ResourceID: 53},
		{Action: entity.ActionMessageCreate, ResourceID: testCRUDMessage},
		{Action: entity.ActionTaskUpdate, ResourceID: testCRUDTask},
		{Action: entity.ActionTaskDelete, ResourceID: testCRUDTask},
	} {
		refuseWhenTaskClosed(context.Background(), repo, servers, event)
	}
	want := []string{`card 51 {"taskClosed":"rejected"}`, "task 41"}
	if !slices.Equal(servers.told, want) {
		t.Errorf("told %q, want %q", servers.told, want)
	}
}
