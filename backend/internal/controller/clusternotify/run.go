// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package clusternotify

import (
	"context"
	"fmt"
	"time"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/service/pubsub"
	"github.com/agentrq/agentrq/backend/internal/service/recovery"
	zlog "github.com/rs/zerolog/log"
)

// HomeCRUD makes the account's owner the one place a CRUD event's in-memory
// consumers run: every other consumer runs where the event was made, once.
func (c *controller) HomeCRUD(topic pubsub.Service, apply func(context.Context, entity.CRUDEvent)) error {
	sub, err := topic.Subscribe(context.Background(), pubsub.SubscribeRequest{PubSubID: entity.PubSubTopicCRUD})
	if err != nil {
		return fmt.Errorf("%w: %w", ErrSubscribeCRUD, err)
	}
	c.topic, c.sub, c.apply = topic, sub, apply
	return nil
}

func (c *controller) Start() {
	for _, queue := range c.queues {
		c.done.Add(1)
		go c.work(queue)
	}
	c.done.Add(2)
	go c.listen()
	go c.sweep()
	if c.sub != nil {
		c.done.Add(1)
		go c.readCRUD()
	}
}

func (c *controller) Stop() {
	if c.sub != nil {
		_ = c.topic.Unsubscribe(context.Background(), pubsub.UnsubscribeRequest{PubSubID: entity.PubSubTopicCRUD, ID: c.sub.ID})
	}
	c.cancel()
	c.done.Wait()
}

func (c *controller) readCRUD() {
	defer c.done.Done()
	defer c.sub.Done()
	for msg := range c.sub.Events {
		if ev, ok := msg.(entity.CRUDEvent); ok {
			c.offerCRUD(ev)
		}
	}
}

// listen keeps a connection of its own listening on the channel, until
// Stop.
func (c *controller) listen() {
	defer c.done.Done()
	c.listener.Run(c.ctx)
}

// sweep deletes, every SweepEvery, the notices no owner read in time.
// Every instance sweeps; a row deleted twice is deleted once.
func (c *controller) sweep() {
	defer c.done.Done()
	tick := time.NewTicker(c.t.SweepEvery)
	defer tick.Stop()
	for {
		select {
		case <-c.ctx.Done():
			return
		case <-tick.C:
			c.sweepOnce()
		}
	}
}

func (c *controller) sweepOnce() {
	defer recovery.Log("[cluster] sweeping old notices")
	ctx, cancel := context.WithTimeout(c.ctx, c.t.CallTimeout)
	defer cancel()
	rows, err := c.repo.Sweep(ctx, c.t.SweepAge)
	if err != nil {
		zlog.Debug().Err(err).Msg("[cluster] could not sweep the notices")
		return
	}
	c.metrics.Swept(rows)
}
