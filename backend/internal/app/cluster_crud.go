// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"context"
	"fmt"
	"strconv"
	"sync"

	"github.com/agentrq/agentrq/backend/internal/controller/livestream"
	"github.com/agentrq/agentrq/backend/internal/controller/ownedaccounts"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/handler/internalapi"
	mapper "github.com/agentrq/agentrq/backend/internal/mapper/api"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/agentrq/agentrq/backend/internal/service/clusterclient"
	"github.com/agentrq/agentrq/backend/internal/service/pubsub"
	zlog "github.com/rs/zerolog/log"
)

// The results agentrq_cluster_crud_events_total counts.
const (
	crudForwarded       = "forwarded"
	crudApplied         = "applied"
	crudDroppedSelf     = "dropped_self"
	crudDroppedOverflow = "dropped_overflow"
	crudDroppedFailed   = "dropped_failed"
)

// crudForwarder sends the CRUD events made here for an account owned
// elsewhere to that account's owner, through the proxy, where the consumers
// that hold state in memory (supervisor listens, allow-all) run. Every other
// consumer runs here, once.
type crudForwarder struct {
	origin  string
	owned   ownedaccounts.Controller
	proxy   clusterclient.Service
	metrics *clusterMetrics
	topic   pubsub.Service
	sub     *pubsub.SubscribeResponse
	// queues are the workers' queues, eventWorkers of them, picked by
	// eventQueue: one owner that hangs holds up only its share of accounts,
	// and an account's events go out in the order they came.
	queues [eventWorkers]chan entity.CRUDEvent
	ctx    context.Context
	cancel context.CancelFunc
	done   sync.WaitGroup
}

// homeCRUD runs a CRUD event's in-memory consumers, apply, on its account's
// owner: it subscribes to the CRUD topic, to forward what is made here for
// an account owned elsewhere, and serves the events forwarded here.
func (n *clusterNode) homeCRUD(topic pubsub.Service, apply func(context.Context, entity.CRUDEvent)) error {
	sub, err := topic.Subscribe(context.Background(), pubsub.SubscribeRequest{PubSubID: entity.PubSubTopicCRUD})
	if err != nil {
		return fmt.Errorf("cluster: subscribe the CRUD forwarder: %w", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	n.crud = &crudForwarder{origin: n.instanceID, owned: n.owned, proxy: n.proxy, metrics: n.metrics, topic: topic, sub: sub, ctx: ctx, cancel: cancel}
	for i := range n.crud.queues {
		n.crud.queues[i] = make(chan entity.CRUDEvent, eventQueueSize)
	}
	internalapi.CRUD(n.routes, func(rq entity.ClusterCRUDRequest) {
		// Made here, its consumers already ran here.
		if rq.Origin == n.instanceID {
			n.metrics.crudEvent(crudDroppedSelf)
			return
		}
		n.metrics.crudEvent(crudApplied)
		go apply(context.Background(), rq.Event)
	})
	return nil
}

// supervisorListens is the supervisor's listens to tasks, as
// livestream.NotifyTaskListeners tells them.
type supervisorListens interface {
	Listening() bool
	TaskChanged(workspaceID, taskID, delegatedByWorkspaceID int64)
}

// crudInMemory runs the CRUD consumers that hold state in this instance's
// memory: the supervisor's listens, and allow-all.
func crudInMemory(repo base.Repository, listens supervisorListens, servers outstandingAllower) func(context.Context, entity.CRUDEvent) {
	return func(ctx context.Context, event entity.CRUDEvent) {
		livestream.NotifyTaskListeners(ctx, repo, listens, event)
		allowWhenAllowAll(ctx, servers, event)
	}
}

// offer queues an event for its account's owner, without waiting. Only task
// and message events reach the in-memory consumers, and an owned account's
// ran them here.
func (f *crudForwarder) offer(ev entity.CRUDEvent) {
	if ev.UserID <= 0 || (ev.ResourceType != entity.ResourceTask && ev.ResourceType != entity.ResourceMessage) || f.owned.Owns(ev.UserID) {
		return
	}
	select {
	case f.queues[eventQueue(ev.UserID)] <- ev:
	default:
		f.metrics.crudEvent(crudDroppedOverflow)
	}
}

// start reads the topic and runs the workers until stop.
func (f *crudForwarder) start() {
	f.done.Add(1)
	go func() {
		defer f.done.Done()
		for msg := range f.sub.Events {
			if ev, ok := msg.(entity.CRUDEvent); ok {
				f.offer(ev)
			}
		}
	}()
	for _, queue := range f.queues {
		f.done.Add(1)
		go f.work(queue)
	}
}

// stop leaves the topic and ends the workers, cutting a call in flight; what
// is queued is lost.
func (f *crudForwarder) stop() {
	_ = f.topic.Unsubscribe(context.Background(), pubsub.UnsubscribeRequest{PubSubID: entity.PubSubTopicCRUD, ID: f.sub.ID})
	f.cancel()
	f.done.Wait()
}

// work sends queue's events one at a time, in order. A failed call is
// dropped, not retried, as a live event's is.
func (f *crudForwarder) work(queue chan entity.CRUDEvent) {
	defer f.done.Done()
	for {
		select {
		case <-f.ctx.Done():
			return
		case ev := <-queue:
			f.send(ev)
		}
	}
}

func (f *crudForwarder) send(ev entity.CRUDEvent) {
	ctx, cancel := context.WithTimeout(f.ctx, eventCallTimeout)
	defer cancel()
	_, err := f.proxy.Route(ctx, clusterclient.Request{
		Account: strconv.FormatInt(ev.UserID, 10),
		Path:    internalapi.CRUDPath,
		Body:    mapper.FromClusterCRUDRequestEntityToHTTPRequest(entity.ClusterCRUDRequest{Origin: f.origin, Event: ev}),
	})
	if err != nil {
		f.metrics.crudEvent(crudDroppedFailed)
		zlog.Debug().Err(err).Int64("account", ev.UserID).Msg("[cluster] a CRUD event was not forwarded")
		return
	}
	f.metrics.crudEvent(crudForwarded)
}
