// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"context"
	"strconv"
	"sync"

	"github.com/agentrq/agentrq/backend/internal/controller/ownedaccounts"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/handler/internalapi"
	mapper "github.com/agentrq/agentrq/backend/internal/mapper/api"
	"github.com/agentrq/agentrq/backend/internal/service/clusterclient"
	"github.com/mustafaturan/monoflake"
	zlog "github.com/rs/zerolog/log"
)

const (
	// eventQueueSize is how many events wait for the proxy before more are
	// dropped: publish never waits for it.
	eventQueueSize = 1024
	// eventWorkers is how many calls to the proxy are in flight at once.
	eventWorkers = 4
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
	queue   chan entity.ClusterDeliverRequest
	ctx     context.Context
	cancel  context.CancelFunc
	done    sync.WaitGroup
}

func newEventForwarder(owned ownedaccounts.Controller, proxy clusterclient.Service, m *clusterMetrics) *eventForwarder {
	ctx, cancel := context.WithCancel(context.Background())
	return &eventForwarder{owned: owned, proxy: proxy, metrics: m, queue: make(chan entity.ClusterDeliverRequest, eventQueueSize), ctx: ctx, cancel: cancel}
}

// offer queues an event for the owner, without waiting. An owned account's
// event has its subscribers here or nowhere, so it is not forwarded.
func (f *eventForwarder) offer(workspaceID int64, userID string, data []byte) {
	account := monoflake.IDFromBase62(userID).Int64()
	if account <= 0 || f.owned.Owns(account) {
		return
	}
	select {
	case f.queue <- entity.ClusterDeliverRequest{Account: account, WorkspaceID: workspaceID, Event: data}:
	default:
		f.metrics.event(eventDroppedOverflow)
	}
}

// start runs the workers until stop.
func (f *eventForwarder) start() {
	for range eventWorkers {
		f.done.Add(1)
		go f.work()
	}
}

// stop ends the workers, cutting calls in flight; what is queued is lost.
func (f *eventForwarder) stop() {
	f.cancel()
	f.done.Wait()
}

func (f *eventForwarder) work() {
	defer f.done.Done()
	for {
		select {
		case <-f.ctx.Done():
			return
		case rq := <-f.queue:
			f.send(rq)
		}
	}
}

// send has the proxy deliver one event at its account's owner.
func (f *eventForwarder) send(rq entity.ClusterDeliverRequest) {
	_, err := f.proxy.Route(f.ctx, clusterclient.Request{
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
