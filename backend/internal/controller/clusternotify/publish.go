// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package clusternotify

import (
	"context"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	mapper "github.com/agentrq/agentrq/backend/internal/mapper/api"
	zlog "github.com/rs/zerolog/log"

	"github.com/agentrq/agentrq/backend/internal/service/recovery"
)

// work sends queue's notifications one at a time, in order. A failed one is
// dropped, not retried.
func (c *controller) work(queue chan entity.ClusterNotice) {
	defer c.done.Done()
	for {
		select {
		case <-c.ctx.Done():
			return
		case n := <-queue:
			c.publish(n)
		}
	}
}

// publish notifies every instance of n, on the pool and in no transaction
// of a caller's: inline, or, too large, as the row its body is written to.
func (c *controller) publish(n entity.ClusterNotice) {
	defer recovery.Log("[cluster] sending a notice")
	if n.Kind == entity.ClusterNoticeFence && !c.awaits(n) {
		return
	}
	ctx, cancel := context.WithTimeout(c.ctx, c.t.CallTimeout)
	defer cancel()
	payload := mapper.FromClusterNoticeEntityToJSON(n)
	if len(payload) > inlineMax {
		row, err := c.repo.Insert(ctx, string(payload))
		if err != nil || row == 0 {
			c.failed(n, "write a notice's body", err)
			return
		}
		c.metrics.Notice(n.Kind, Oversize)
		payload = mapper.FromClusterNoticeEntityToJSON(entity.ClusterNotice{ID: n.ID, Origin: n.Origin, Account: n.Account, Kind: n.Kind, Row: row})
	}
	if err := c.repo.Notify(ctx, string(payload)); err != nil {
		c.failed(n, "notify", err)
		return
	}
	c.metrics.Notice(n.Kind, Published)
}

func (c *controller) failed(n entity.ClusterNotice, what string, err error) {
	c.metrics.Notice(n.Kind, DroppedFailed)
	zlog.Debug().Err(err).Int64("account", n.Account).Str("kind", n.Kind).Msg("[cluster] could not " + what)
}

// take reads and deletes the row a large notice waits in, and returns the
// notice it holds, which must be the one that named it; nil if it cannot.
func (c *controller) take(header entity.ClusterNotice) *entity.ClusterNotice {
	ctx, cancel := context.WithTimeout(c.ctx, c.t.CallTimeout)
	defer cancel()
	body, err := c.repo.Take(ctx, header.Row)
	n := mapper.FromJSONToClusterNoticeEntity([]byte(body))
	if err != nil || n == nil || n.Row != 0 || n.ID != header.ID || n.Origin != header.Origin || n.Account != header.Account || n.Kind != header.Kind {
		c.failed(header, "read a notice's body", err)
		return nil
	}
	return n
}
