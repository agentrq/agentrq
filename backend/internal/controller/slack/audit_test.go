// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package slack

import (
	"context"
	"testing"

	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/audit"
)

// expectSlackClient fails t unless ctx's writes are a person's in Slack, as
// the account owner: a reply, a /t task and an approval each check it.
func expectSlackClient(t *testing.T, ctx context.Context, owner int64) {
	t.Helper()
	got, ok := audit.ClientFromContext(ctx)
	want := audit.Client{Actor: audit.ActorUser, RequestSource: audit.RequestSourceSlack, UserID: monoflake.ID(owner).String()}
	if !ok || got != want {
		t.Errorf("audit client %+v (set %v), want %+v", got, ok, want)
	}
}
