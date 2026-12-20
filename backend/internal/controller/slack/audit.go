// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package slack

import (
	"context"

	"github.com/agentrq/agentrq/backend/audit"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
)

// fromSlack is ctx for a write a person makes in Slack, as the account its
// workspace is linked to, ownerID: the write's origin and its audit client.
func fromSlack(ctx context.Context, ownerID string) context.Context {
	ctx = entity.WithOrigin(ctx, entity.OriginSlack)
	return audit.ContextWithClient(ctx, audit.Client{Actor: audit.ActorUser, RequestSource: audit.RequestSourceSlack, UserID: ownerID})
}
