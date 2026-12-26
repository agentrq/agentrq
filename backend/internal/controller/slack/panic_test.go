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
