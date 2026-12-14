// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"context"
	"strconv"
	"sync"
	"time"

	"github.com/agentrq/agentrq/backend/internal/controller/ownedaccounts"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/handler/internalapi"
	mapper "github.com/agentrq/agentrq/backend/internal/mapper/api"
	"github.com/agentrq/agentrq/backend/internal/service/clusterclient"
	"github.com/mustafaturan/monoflake"
	zlog "github.com/rs/zerolog/log"
)

const (
	// eventWorkers is how many calls to the proxy are in flight at once.
	// Each has a queue of its own, and an account always the same one, so
	// an account's events arrive in the order they were published.
	eventWorkers = 4
	// eventQueueSize is how many events wait for one worker before more
	// are dropped: publish never waits for it.
	eventQueueSize = 256
	// eventCallTimeout bounds one call: a live event is stale long before
	// the client's own timeout, and a hung proxy must not hold a worker.
	eventCallTimeout = 3 * time.Second
)

// The results agentrq_cluster_events_total counts.
const (
	eventForwarded       = "forwarded"
	eventDelivered       = "delivered"
	eventDroppedOverflow = "dropped_overflow"
	eventDroppedFailed   = "dropped_failed"
)

// eventForwarder sends the bus's events for a user with no account stream
// here to the instance that owns the account, through the proxy.
type eventForwarder struct {
	owned   ownedaccounts.Controller
	proxy   clusterclient.Service
	metrics *clusterMetrics
	queues  [eventWorkers]chan entity.ClusterDeliverRequest
	ctx     context.Context
	cancel  context.CancelFunc
	done    sync.WaitGroup
}

func newEventForwarder(owned ownedaccounts.Controller, proxy clusterclient.Service, m *clusterMetrics) *eventForwarder {
	ctx, cancel := context.WithCancel(context.Background())
	f := &eventForwarder{owned: owned, proxy: proxy, metrics: m, ctx: ctx, cancel: cancel}
	for i := range f.queues {
		f.queues[i] = make(chan entity.ClusterDeliverRequest, eventQueueSize)
	}
	return f
}

// Elsewhere is whether userID is an account owned by another instance,
// where its pages are.
func (f *eventForwarder) Elsewhere(userID string) bool {
	account := monoflake.IDFromBase62(userID).Int64()
	return account > 0 && !f.owned.Owns(account)
}

// Offer queues an event for the owner, without waiting. An owned account's
// event has its subscribers here or nowhere, so it is not forwarded.
func (f *eventForwarder) Offer(workspaceID int64, userID string, data []byte) {
	if !f.Elsewhere(userID) {
		return
	}
	account := monoflake.IDFromBase62(userID).Int64()
	select {
	case f.queues[eventQueue(account)] <- entity.ClusterDeliverRequest{Account: account, WorkspaceID: workspaceID, Event: data}:
	default:
		f.metrics.event(eventDroppedOverflow)
	}
}

// eventQueue picks an account's queue. Not account%eventWorkers: an id's
// low bits are the node that made it, so every account made on one node
// would share one worker. A Fibonacci hash spreads every bit into the top
// ones, which pick it (for up to 16 workers).
func eventQueue(account int64) int {
	h := uint64(account) * 0x9E3779B97F4A7C15
	return int((h >> 60) % eventWorkers)
}

// start runs the workers until stop.
func (f *eventForwarder) start() {
	for _, queue := range f.queues {
		f.done.Add(1)
		go f.work(queue)
	}
}

// stop ends the workers, cutting calls in flight; what is queued is lost.
func (f *eventForwarder) stop() {
	f.cancel()
	f.done.Wait()
}

// work sends queue's events one at a time, in order. A failed call is not
// retried: the event is dropped, so an owner that is down costs one call per
// event and no more.
func (f *eventForwarder) work(queue chan entity.ClusterDeliverRequest) {
	defer f.done.Done()
	for {
		select {
		case <-f.ctx.Done():
			return
		case rq := <-queue:
			f.send(rq)
		}
	}
}

// send has the proxy deliver one event at its account's owner.
func (f *eventForwarder) send(rq entity.ClusterDeliverRequest) {
	ctx, cancel := context.WithTimeout(f.ctx, eventCallTimeout)
	defer cancel()
	_, err := f.proxy.Route(ctx, clusterclient.Request{
		Account: strconv.FormatInt(rq.Account, 10),
		Path:    internalapi.DeliverPath,
		Body:    mapper.FromClusterDeliverRequestEntityToHTTPRequest(rq),
	})
	if err != nil {
		f.metrics.event(eventDroppedFailed)
		zlog.Debug().Err(err).Int64("account", rq.Account).Msg("[cluster] an event was not forwarded")
		return
	}
	f.metrics.event(eventForwarded)
}
