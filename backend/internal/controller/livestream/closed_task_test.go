// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package livestream

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"
	"testing/synctest"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	mock_repo "github.com/agentrq/agentrq/backend/internal/service/mocks/repository"
	"github.com/golang/mock/gomock"
)

// refusals records what the servers were told to refuse, holding one card.
type refusals struct{ told []string }

func (r *refusals) HoldsCard(cardID int64) bool { return cardID == 51 || cardID == 52 }

func (r *refusals) RefuseCardRequest(_ context.Context, cardID int64, metadata []byte) {
	r.told = append(r.told, fmt.Sprintf("card %d %s", cardID, metadata))
}

func (r *refusals) RefuseTaskRequests(_ context.Context, taskID int64) {
	r.told = append(r.told, fmt.Sprintf("task %d", taskID))
}

func (r *refusals) Delete(workspaceID int64) {
	r.told = append(r.told, fmt.Sprintf("workspace %d", workspaceID))
}

// A deleted task's requests are refused, a deleted workspace's too, and so is the one of a card that
// changed, as its card says; only a card waited on is read.
func TestRefuseClosedTaskRequests(t *testing.T) {
	repo := mock_repo.NewMockRepository(gomock.NewController(t))
	repo.EXPECT().SystemGetMessage(gomock.Any(), int64(51)).Return(model.Message{Metadata: []byte(`{"taskClosed":"rejected"}`)}, nil)
	repo.EXPECT().SystemGetMessage(gomock.Any(), int64(52)).Return(model.Message{}, base.ErrNotFound) // gone: not read again
	servers := &refusals{}
	for _, event := range []entity.CRUDEvent{
		{Action: entity.ActionMessageUpdate, ResourceID: 51},
		{Action: entity.ActionMessageUpdate, ResourceID: 52},
		{Action: entity.ActionMessageUpdate, ResourceID: 53},
		{Action: entity.ActionMessageCreate, ResourceID: 51},
		{Action: entity.ActionTaskUpdate, ResourceID: 41},
		{Action: entity.ActionTaskDelete, ResourceID: 41},
		{Action: entity.ActionWorkspaceUpdate, WorkspaceID: 31},
		{Action: entity.ActionWorkspaceDelete, WorkspaceID: 32},
		{Action: entity.ActionWorkspaceMove, WorkspaceID: 33},
	} {
		RefuseClosedTaskRequests(context.Background(), repo, servers, event)
	}
	want := []string{`card 51 {"taskClosed":"rejected"}`, "task 41", "workspace 32", "workspace 33"}
	if !slices.Equal(servers.told, want) {
		t.Errorf("told %q, want %q", servers.told, want)
	}
}

// Nobody can answer a closed card by hand, so a read that fails is tried again.
func TestRefuseClosedTaskRequests_ReadsAgain(t *testing.T) {
	for name, tc := range map[string]struct {
		failures int
		want     []string
	}{
		"back at the last try": {readTries - 1, []string{`card 51 {"taskClosed":"rejected"}`}},
		"down for good":        {readTries, nil},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				repo := mock_repo.NewMockRepository(gomock.NewController(t))
				repo.EXPECT().SystemGetMessage(gomock.Any(), int64(51)).Return(model.Message{}, errors.New("down")).Times(tc.failures)
				if tc.failures < readTries {
					repo.EXPECT().SystemGetMessage(gomock.Any(), int64(51)).Return(model.Message{Metadata: []byte(`{"taskClosed":"rejected"}`)}, nil)
				}
				servers := &refusals{}
				RefuseClosedTaskRequests(t.Context(), repo, servers, entity.CRUDEvent{Action: entity.ActionMessageUpdate, ResourceID: 51})
				if !slices.Equal(servers.told, tc.want) {
					t.Errorf("told %q, want %q", servers.told, tc.want)
				}
			})
		})
	}
}
