// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package clusternotify

import (
	"testing"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"

	"github.com/agentrq/agentrq/backend/internal/service/recovery/recoverytest"
)

// Each of these panics, having nothing to work with: without its recover the
// test binary ends.
func TestAPanicSendingOrSweepingIsRecovered(t *testing.T) {
	c := &controller{}
	recoverytest.Want(t, "[cluster] sending a change on", func() {
		c.offerCRUD(entity.CRUDEvent{UserID: 1, ResourceType: entity.ResourceTask})
	})
	recoverytest.Want(t, "[cluster] sending a notice", func() { c.publish(entity.ClusterNotice{}) })
	recoverytest.Want(t, "[cluster] sweeping old notices", c.sweepOnce)
}
