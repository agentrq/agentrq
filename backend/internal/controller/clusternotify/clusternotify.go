// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Package clusternotify sends the events made on this instance for an
// account another instance owns to every instance, through Postgres
// LISTEN/NOTIFY, and applies those another instance sent for an account this
// one owns. Exactly one instance applies a notification: the account's
// owner, and only one instance owns an account at a time. A notification is
// never published again where it is applied, so whatever else an event sets
// off runs only where it was made.
package clusternotify

import (
	"context"
	"sync"
	"time"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/repository/clusternotices"
	"github.com/agentrq/agentrq/backend/internal/service/pglisten"
	"github.com/agentrq/agentrq/backend/internal/service/pubsub"
)

type err string

func (e err) Error() string { return string(e) }

// ErrSubscribeCRUD is the CRUD topic refusing the notifier's subscription.
const ErrSubscribeCRUD err = "cluster: subscribe the CRUD notifier"

const (
	// workers is how many notifications are sent at once. Each worker has a
	// queue of its own, and an account always the same one, so an account's
	// events go out in the order they were made.
	workers = 4
	// queueSize is how many notifications wait for one worker before more
	// are dropped: making an event never waits for the database.
	queueSize = 256
	// inlineMax is the largest notification sent as it is; Postgres refuses
	// a payload of 8000 bytes or more. A larger one waits in the notice
	// table, and the notification names its row.
	inlineMax = 7900
	// recentSize is how many applied ids a receiver remembers, to apply
	// none twice.
	recentSize = 4096
)

// The results agentrq_cluster_notify_total counts.
const (
	Published        = "published"
	Applied          = "applied"
	IgnoredNotOwner  = "ignored_not_owner"
	DroppedSelf      = "dropped_self"
	DroppedDuplicate = "dropped_duplicate"
	DroppedFenced    = "dropped_fenced"
	DroppedOverflow  = "dropped_overflow"
	DroppedFailed    = "dropped_failed"
	Oversize         = "oversize"
)

// KindUnknown labels a notification that could not be read.
const KindUnknown = "unknown"

// Timings are the notifier's periods; tests shorten them.
type Timings struct {
	// CallTimeout bounds one statement: a live event is stale long before,
	// and a hung database must not hold a worker.
	CallTimeout time.Duration
	// The listener reconnects after RetryBase, doubling to at most RetryMax
	// while it keeps failing.
	RetryBase, RetryMax time.Duration
	// FenceRetry is how long a fence may take to come back before another
	// is sent: one dropped or missed must not fence an account for good.
	FenceRetry time.Duration
	// IdleCheck is how long the listener waits for a notification before it
	// pings its connection.
	IdleCheck time.Duration
	// Every SweepEvery, each instance deletes the notices older than
	// SweepAge: their owner never read them.
	SweepEvery, SweepAge time.Duration
}

// DefaultTimings are the notifier's periods in production.
var DefaultTimings = Timings{
	CallTimeout: 3 * time.Second,
	RetryBase:   250 * time.Millisecond,
	RetryMax:    15 * time.Second,
	FenceRetry:  5 * time.Second,
	IdleCheck:   30 * time.Second,
	SweepEvery:  time.Minute,
	SweepAge:    5 * time.Minute,
}

// Owned is the owned set, as the notifier reads it: the accounts the
// cluster proxy sends here. A port, wired in app, so no controller imports
// another.
type Owned interface {
	Owns(account int64) bool
	// Release drops an account another instance claimed.
	Release(account int64)
}

// Metrics is what the notifier counts.
type Metrics interface {
	Notice(kind, result string)
	Swept(rows int64)
	ClaimedAway()
	ListenerConnect(ok bool)
	Listening(on bool)
}

// Controller is the notifier.
type Controller interface {
	// Elsewhere is whether userID is an account owned by another instance,
	// where its pages are.
	Elsewhere(userID string) bool
	// Offer queues a live event for the account's owner, without waiting.
	Offer(workspaceID int64, userID string, data []byte)
	// Join sends the fence of an account that joined the owned set: the
	// owned set's onJoin.
	Join(account int64)
	// Forget drops what is known of an account this instance let go of,
	// once it left the owned set: joined again, it is fenced again.
	Forget(account int64)
	// HomeCRUD reads topic's CRUD events, to send those made here for an
	// account owned elsewhere, and runs apply on those another instance
	// sent for an account owned here. Before Start.
	HomeCRUD(topic pubsub.Service, apply func(context.Context, entity.CRUDEvent)) error
	// Start runs the workers, the listener, the sweep, and, once HomeCRUD
	// subscribed, the reader of the CRUD topic, until Stop.
	Start()
	// Stop leaves the CRUD topic and ends the rest, cutting statements in
	// flight; what is queued is lost.
	Stop()
}

// Params sets the notifier up.
type Params struct {
	// Origin is this instance's id, which its notifications carry.
	Origin string
	Owned  Owned
	// Metrics counts; it must not be nil.
	Metrics    Metrics
	Repository clusternotices.Repository
	// DSN is the database the listener opens a connection of its own on.
	DSN string
	// Deliver sends an event to the subscribers here only: the bus's
	// Deliver.
	Deliver func(workspaceID int64, userID string, data []byte)
	// Claimed lets go of what this instance holds for an account another
	// instance claimed, once it left the owned set. Nothing when nil.
	Claimed func(account int64)
	// Timings are DefaultTimings when zero.
	Timings Timings
}

type controller struct {
	origin  string
	owned   Owned
	metrics Metrics
	repo    clusternotices.Repository
	t       Timings
	deliver func(workspaceID int64, userID string, data []byte)
	// apply runs a CRUD event's in-memory consumers; HomeCRUD sets it, and
	// the topic it reads, before Start.
	apply    func(context.Context, entity.CRUDEvent)
	claimed  func(account int64)
	listener pglisten.Service
	topic    pubsub.Service
	sub      *pubsub.SubscribeResponse
	// queues are the workers' queues, picked by queueOf.
	queues [workers]chan entity.ClusterNotice
	// recent is read and written by the listener alone.
	recent *recentIDs
	// mu guards admitted and fencing: see admit.
	mu       sync.Mutex
	admitted map[int64]struct{}
	fencing  map[int64]*fenceWait
	ctx      context.Context
	cancel   context.CancelFunc
	done     sync.WaitGroup
}

// New returns p's notifier; nothing runs before Start.
func New(p Params) Controller {
	if p.Timings == (Timings{}) {
		p.Timings = DefaultTimings
	}
	if p.Claimed == nil {
		p.Claimed = func(int64) {}
	}
	ctx, cancel := context.WithCancel(context.Background())
	c := &controller{origin: p.Origin, owned: p.Owned, metrics: p.Metrics, repo: p.Repository, t: p.Timings, deliver: p.Deliver,
		apply:   func(context.Context, entity.CRUDEvent) {},
		claimed: p.Claimed,
		recent:  newRecentIDs(recentSize), admitted: map[int64]struct{}{}, fencing: map[int64]*fenceWait{}, ctx: ctx, cancel: cancel}
	for i := range c.queues {
		c.queues[i] = make(chan entity.ClusterNotice, queueSize)
	}
	c.listener = pglisten.New(pglisten.Params{
		DSN: p.DSN, AppName: "agentrq-listener " + p.Origin, Setup: clusternotices.ListenSQL,
		CallTimeout: p.Timings.CallTimeout, RetryBase: p.Timings.RetryBase, RetryMax: p.Timings.RetryMax, IdleCheck: p.Timings.IdleCheck,
		OnPayload: c.receive, OnConnect: p.Metrics.ListenerConnect, OnListening: p.Metrics.Listening,
	})
	return c
}
