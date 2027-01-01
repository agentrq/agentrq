// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package notification

import (
	"context"
	"testing"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"

	"github.com/agentrq/agentrq/backend/internal/service/recovery/recoverytest"
)

// Each of these panics, having nothing to work with: without its recover the
// test binary ends.
func TestAPanicHandlingAnEventIsRecovered(t *testing.T) {
	recoverytest.Want(t, "[notification] handling an event", func() {
		(&controller{}).processEvent(context.Background(), entity.CRUDEvent{ResourceType: entity.ResourceTask})
	})
}
