// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package slack

import (
	"context"
	"testing"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"

	"github.com/agentrq/agentrq/backend/internal/service/recovery/recoverytest"
	"github.com/golang/mock/gomock"
)

// Each of these panics, having nothing to work with: without its recover the
// test binary ends.
func TestAPanicHandlingAnEventIsRecovered(t *testing.T) {
	recoverytest.Want(t, "[slack] handling an event", func() {
		(&controller{}).processEvent(context.Background(), entity.CRUDEvent{ResourceType: entity.ResourceTask, Action: entity.ActionTaskCreate})
	})
	recoverytest.Want(t, "[slack] learning a link's team", func() {
		c := &controller{tokenKey: "0123456789abcdef0123456789abcdef"}
		token, nonce, err := c.keys().Encrypt("token")
		if err != nil {
			t.Fatal(err)
		}
		links := make([]model.SlackChannelLink, 1)
		links[0].AccessToken, links[0].TokenNonce = token, nonce
		if c.learnTeams(context.Background(), links, func(model.SlackChannelLink) bool { return true }) {
			t.Error("a team that could not be learnt was kept")
		}
	})
}

// A message of a task just created waits for its thread: a panic in posting
// that must not hold it for good.
func TestAPanicPostingATasksThreadHoldsNoMessage(t *testing.T) {
	f := newFlowFixture(t)
	f.repo.EXPECT().SystemGetTask(gomock.Any(), int64(9)).Return(model.Task{ID: 9, WorkspaceID: 42}, nil)
	f.repo.EXPECT().GetSlackWorkspaceLink(gomock.Any(), int64(42)).DoAndReturn(
		func(context.Context, int64) (model.SlackWorkspaceLink, error) { panic("boom") })
	c := f.controller()
	recoverytest.Want(t, "[slack] telling of a task created", func() {
		c.processEvent(context.Background(), entity.CRUDEvent{Action: entity.ActionTaskCreate, ResourceType: entity.ResourceTask, ResourceID: 9})
	})
	if _, waiting := c.threads.Load(int64(9)); waiting {
		t.Error("the thread is still waited for")
	}
}
