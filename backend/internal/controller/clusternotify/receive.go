// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package clusternotify

import (
	"context"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	mapper "github.com/agentrq/agentrq/backend/internal/mapper/api"
	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/internal/service/recovery"
)

// receive applies revocations on every instance and other notices on the owner.
// Each id is applied once. One made here already ran here. The listener
// calls it, one notification at a time.
func (c *controller) receive(payload string) {
	n := mapper.FromJSONToClusterNoticeEntity([]byte(payload))
	switch {
	case n == nil:
		c.metrics.Notice(KindUnknown, DroppedFailed)
		return
	case n.Kind == entity.ClusterNoticeFence:
		c.fenced(*n)
		return
	case n.Origin == c.origin:
		c.metrics.Notice(n.Kind, DroppedSelf)
		return
	case !RevokesMachine(n.CRUD) && !c.owned.Owns(n.Account):
		c.metrics.Notice(n.Kind, IgnoredNotOwner)
		return
	case !RevokesMachine(n.CRUD) && !c.admit(n.Account):
		c.metrics.Notice(n.Kind, DroppedFenced)
		return
	case !c.recent.add(n.ID):
		c.metrics.Notice(n.Kind, DroppedDuplicate)
		return
	}
	if n.Row != 0 {
		if n = c.take(*n); n == nil {
			return
		}
	}
	switch n.Kind {
	case entity.ClusterNoticeEvent:
		c.deliver(n.WorkspaceID, monoflake.ID(n.Account).String(), n.Event)
	default:
		recovery.Go("[cluster] applying an event sent here", func() { c.apply(context.Background(), n.CRUD) })
	}
	c.metrics.Notice(n.Kind, Applied)
}
