// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"context"
	"crypto/rand"
	"sync"
	"time"

	"github.com/agentrq/agentrq/backend/internal/controller/ownedaccounts"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	mapper "github.com/agentrq/agentrq/backend/internal/mapper/api"
	"github.com/agentrq/agentrq/backend/internal/repository/dbconn"
	"github.com/agentrq/agentrq/backend/internal/service/pubsub"
	"github.com/jackc/pgx/v5"
	"github.com/mustafaturan/monoflake"
	zlog "github.com/rs/zerolog/log"
)

const (
	// notifyWorkers is how many notifications are sent at once. Each worker
	// has a queue of its own, and an account always the same one, so an
	// account's events go out in the order they were made.
	notifyWorkers = 4
	// notifyQueueSize is how many notifications wait for one worker before
	// more are dropped: making an event never waits for the database.
	notifyQueueSize = 256
	// notifyChannel is the one channel every instance listens on.
	notifyChannel = "agentrq_cluster"
	// notifyInlineMax is the largest notification sent as it is; Postgres
	// refuses a payload of 8000 bytes or more. A larger one waits in the
	// notice table, and the notification names its row.
	notifyInlineMax = 7900
	// notifyRecentIDs is how many applied ids a receiver remembers, to
	// apply none twice.
	notifyRecentIDs = 4096
)

// The SQL the notifier runs: constant text, values through placeholders.
const (
	notifySetupSQL = notifyTableSQL + "; LISTEN " + notifyChannel
	// The notice table only holds a body until its owner reads it: unlogged,
	// it costs no WAL, and a crash may empty it, which loses only what was
	// in flight.
	notifyTableSQL  = "CREATE UNLOGGED TABLE IF NOT EXISTS cluster_notices (id bigserial PRIMARY KEY, body text NOT NULL, created_at timestamptz NOT NULL DEFAULT now())"
	notifyInsertSQL = "INSERT INTO cluster_notices (body) VALUES (?) RETURNING id"
	notifyTakeSQL   = "DELETE FROM cluster_notices WHERE id = ? RETURNING body"
	notifySweepSQL  = "DELETE FROM cluster_notices WHERE created_at < now() - make_interval(secs => ?)"
	notifySendSQL   = "SELECT pg_notify(?, ?)"
)

// Variables, so a test need not wait them out.
var (
	// notifyCallTimeout bounds one statement: a live event is stale long
	// before, and a hung database must not hold a worker.
	notifyCallTimeout = 3 * time.Second
	// The listener reconnects after notifyRetryBase, doubling to at most
	// notifyRetryMax while it keeps failing.
	notifyRetryBase = 250 * time.Millisecond
	notifyRetryMax  = 15 * time.Second
	// Every notifySweepEvery, each instance deletes the notices older than
	// notifySweepAge: their owner never read them.
	notifySweepEvery = time.Minute
	notifySweepAge   = 5 * time.Minute
)

// The results agentrq_cluster_notify_total counts.
const (
	notifyPublished        = "published"
	notifyApplied          = "applied"
	notifyIgnoredNotOwner  = "ignored_not_owner"
	notifyDroppedSelf      = "dropped_self"
	notifyDroppedDuplicate = "dropped_duplicate"
	notifyDroppedOverflow  = "dropped_overflow"
	notifyDroppedFailed    = "dropped_failed"
	notifyOversize         = "oversize"
)

// notifyKindUnknown labels a notification that could not be read.
const notifyKindUnknown = "unknown"

// notifyStore is the database instances share: DSN for the listener's own
// connection, DB for the rest.
type notifyStore struct {
	DSN string
	DB  dbconn.DBConn
}

// clusterNotifier sends the events made here for an account another instance owns
// to every instance, through Postgres LISTEN/NOTIFY, and applies those
// another instance sent for an account this one owns. Exactly one instance
// applies a notification: the account's owner, and only one instance owns
// an account at a time. A notification is never published again where it is
// applied, so whatever else an event sets off runs only where it was made.
type clusterNotifier struct {
	origin  string
	owned   ownedaccounts.Controller
	metrics *clusterMetrics
	store   notifyStore
	// deliver sends an event to the subscribers here only: the bus's
	// Deliver.
	deliver func(workspaceID int64, userID string, data []byte)
	// apply runs a CRUD event's in-memory consumers; homeCRUD sets it, and
	// the topic it reads, before start.
	apply func(context.Context, entity.CRUDEvent)
	topic pubsub.Service
	sub   *pubsub.SubscribeResponse
	// queues are the workers' queues, picked by notifyQueue.
	queues [notifyWorkers]chan entity.ClusterNotice
	// recent is read and written by the listener alone.
	recent *recentIDs
	ctx    context.Context
	cancel context.CancelFunc
	done   sync.WaitGroup
}

func newClusterNotifier(origin string, owned ownedaccounts.Controller, m *clusterMetrics, store notifyStore, deliver func(int64, string, []byte)) *clusterNotifier {
	ctx, cancel := context.WithCancel(context.Background())
	f := &clusterNotifier{origin: origin, owned: owned, metrics: m, store: store, deliver: deliver,
		apply:  func(context.Context, entity.CRUDEvent) {},
		recent: newRecentIDs(notifyRecentIDs), ctx: ctx, cancel: cancel}
	for i := range f.queues {
		f.queues[i] = make(chan entity.ClusterNotice, notifyQueueSize)
	}
	return f
}

// Elsewhere is whether userID is an account owned by another instance,
// where its pages are.
func (f *clusterNotifier) Elsewhere(userID string) bool {
	account := monoflake.IDFromBase62(userID).Int64()
	return account > 0 && !f.owned.Owns(account)
}

// Offer queues a live event for the account's owner, without waiting. An
// owned account's event has its subscribers here or nowhere: it is never
// sent.
func (f *clusterNotifier) Offer(workspaceID int64, userID string, data []byte) {
	if !f.Elsewhere(userID) {
		return
	}
	f.enqueue(entity.ClusterNotice{Account: monoflake.IDFromBase62(userID).Int64(), Kind: entity.ClusterNoticeEvent, WorkspaceID: workspaceID, Event: data})
}

// offerCRUD queues a CRUD event for its account's owner, without waiting.
// Only task and message events reach the in-memory consumers, and an owned
// account's ran them here.
func (f *clusterNotifier) offerCRUD(ev entity.CRUDEvent) {
	if ev.UserID <= 0 || (ev.ResourceType != entity.ResourceTask && ev.ResourceType != entity.ResourceMessage) || f.owned.Owns(ev.UserID) {
		return
	}
	f.enqueue(entity.ClusterNotice{Account: ev.UserID, Kind: entity.ClusterNoticeCRUD, CRUD: ev})
}

// enqueue gives n an id of its own and this instance as its origin, and
// queues it, or drops it if its queue is full.
func (f *clusterNotifier) enqueue(n entity.ClusterNotice) {
	n.ID, n.Origin = rand.Text(), f.origin
	select {
	case f.queues[notifyQueue(n.Account)] <- n:
	default:
		f.metrics.notice(n.Kind, notifyDroppedOverflow)
	}
}

// notifyQueue picks an account's queue. Not account%notifyWorkers: an id's
// low bits are the node that made it, so every account made on one node
// would share one worker. A Fibonacci hash spreads every bit into the top
// ones, which pick it (for up to 16 workers).
func notifyQueue(account int64) int {
	h := uint64(account) * 0x9E3779B97F4A7C15
	return int((h >> 60) % notifyWorkers)
}

// start runs the workers, the listener, the sweep, and, once homeCRUD set
// it, the reader of the CRUD topic, until stop.
func (f *clusterNotifier) start() {
	for _, queue := range f.queues {
		f.done.Add(1)
		go f.work(queue)
	}
	f.done.Add(2)
	go f.listen()
	go f.sweep()
	if f.sub != nil {
		f.done.Add(1)
		go f.readCRUD()
	}
}

// stop leaves the CRUD topic and ends the rest, cutting statements in
// flight; what is queued is lost.
func (f *clusterNotifier) stop() {
	if f.sub != nil {
		_ = f.topic.Unsubscribe(context.Background(), pubsub.UnsubscribeRequest{PubSubID: entity.PubSubTopicCRUD, ID: f.sub.ID})
	}
	f.cancel()
	f.done.Wait()
}

func (f *clusterNotifier) readCRUD() {
	defer f.done.Done()
	for msg := range f.sub.Events {
		if ev, ok := msg.(entity.CRUDEvent); ok {
			f.offerCRUD(ev)
		}
	}
}

// work sends queue's notifications one at a time, in order. A failed one is
// dropped, not retried.
func (f *clusterNotifier) work(queue chan entity.ClusterNotice) {
	defer f.done.Done()
	for {
		select {
		case <-f.ctx.Done():
			return
		case n := <-queue:
			f.publish(n)
		}
	}
}

// publish notifies every instance of n, on the pool and in no transaction
// of a caller's: inline, or, too large, as the row its body is written to.
func (f *clusterNotifier) publish(n entity.ClusterNotice) {
	ctx, cancel := context.WithTimeout(f.ctx, notifyCallTimeout)
	defer cancel()
	db := f.store.DB.Conn(ctx).WithContext(ctx)
	payload := mapper.FromClusterNoticeEntityToJSON(n)
	if len(payload) > notifyInlineMax {
		var row int64
		if err := db.Raw(notifyInsertSQL, string(payload)).Scan(&row).Error; err != nil || row == 0 {
			f.failed(n, "write a notice's body", err)
			return
		}
		f.metrics.notice(n.Kind, notifyOversize)
		payload = mapper.FromClusterNoticeEntityToJSON(entity.ClusterNotice{ID: n.ID, Origin: n.Origin, Account: n.Account, Kind: n.Kind, Row: row})
	}
	if err := db.Exec(notifySendSQL, notifyChannel, string(payload)).Error; err != nil {
		f.failed(n, "notify", err)
		return
	}
	f.metrics.notice(n.Kind, notifyPublished)
}

func (f *clusterNotifier) failed(n entity.ClusterNotice, what string, err error) {
	f.metrics.notice(n.Kind, notifyDroppedFailed)
	zlog.Debug().Err(err).Int64("account", n.Account).Str("kind", n.Kind).Msg("[cluster] could not " + what)
}

// receive applies a notification if this instance owns its account and has
// not applied its id yet. One made here already ran here.
func (f *clusterNotifier) receive(payload string) {
	n := mapper.FromJSONToClusterNoticeEntity([]byte(payload))
	switch {
	case n == nil:
		f.metrics.notice(notifyKindUnknown, notifyDroppedFailed)
		return
	case n.Origin == f.origin:
		f.metrics.notice(n.Kind, notifyDroppedSelf)
		return
	case !f.owned.Owns(n.Account):
		f.metrics.notice(n.Kind, notifyIgnoredNotOwner)
		return
	case !f.recent.add(n.ID):
		f.metrics.notice(n.Kind, notifyDroppedDuplicate)
		return
	}
	if n.Row != 0 {
		if n = f.take(*n); n == nil {
			return
		}
	}
	switch n.Kind {
	case entity.ClusterNoticeEvent:
		f.deliver(n.WorkspaceID, monoflake.ID(n.Account).String(), n.Event)
	default:
		go f.apply(context.Background(), n.CRUD)
	}
	f.metrics.notice(n.Kind, notifyApplied)
}

// take reads and deletes the row a large notice waits in, and returns the
// notice it holds, which must be the one that named it; nil if it cannot.
func (f *clusterNotifier) take(header entity.ClusterNotice) *entity.ClusterNotice {
	ctx, cancel := context.WithTimeout(f.ctx, notifyCallTimeout)
	defer cancel()
	var body string
	err := f.store.DB.Conn(ctx).WithContext(ctx).Raw(notifyTakeSQL, header.Row).Scan(&body).Error
	n := mapper.FromJSONToClusterNoticeEntity([]byte(body))
	if err != nil || n == nil || n.Row != 0 || n.ID != header.ID || n.Origin != header.Origin || n.Account != header.Account || n.Kind != header.Kind {
		f.failed(header, "read a notice's body", err)
		return nil
	}
	return n
}

// listen keeps a connection of its own listening on notifyChannel, until
// stop. A notification sent while it reconnects is never seen: at most once,
// never twice.
func (f *clusterNotifier) listen() {
	defer f.done.Done()
	wait := notifyRetryBase
	for {
		listened := f.session()
		f.metrics.listening(false)
		if f.ctx.Err() != nil {
			return
		}
		if listened {
			wait = notifyRetryBase
		}
		zlog.Warn().Dur("retryIn", wait).Msg("[cluster] the notification listener lost its connection")
		select {
		case <-f.ctx.Done():
			return
		case <-time.After(wait):
		}
		wait = min(2*wait, notifyRetryMax)
	}
}

// session connects, makes sure the notice table is there, listens and
// receives until the connection fails, and says whether it listened.
func (f *clusterNotifier) session() bool {
	cfg, err := pgx.ParseConfig(f.store.DSN)
	if err != nil {
		f.metrics.listenerConnect(false)
		zlog.Error().Err(err).Msg("[cluster] the notification listener cannot read postgres.dsn")
		return false
	}
	// So an operator can tell it in pg_stat_activity.
	cfg.RuntimeParams["application_name"] = "agentrq-listener " + f.origin
	conn, err := pgx.ConnectConfig(f.ctx, cfg)
	if err != nil {
		f.metrics.listenerConnect(false)
		return false
	}
	defer conn.Close(context.Background())
	// One simple-protocol round trip: the table, then LISTEN.
	if _, err := conn.Exec(f.ctx, notifySetupSQL); err != nil {
		f.metrics.listenerConnect(false)
		return false
	}
	f.metrics.listenerConnect(true)
	f.metrics.listening(true)
	for {
		n, err := conn.WaitForNotification(f.ctx)
		if err != nil {
			return true
		}
		f.receive(n.Payload)
	}
}

// sweep deletes, every notifySweepEvery, the notices no owner read in time.
// Every instance sweeps; a row deleted twice is deleted once.
func (f *clusterNotifier) sweep() {
	defer f.done.Done()
	tick := time.NewTicker(notifySweepEvery)
	defer tick.Stop()
	for {
		select {
		case <-f.ctx.Done():
			return
		case <-tick.C:
			f.sweepOnce()
		}
	}
}

func (f *clusterNotifier) sweepOnce() {
	ctx, cancel := context.WithTimeout(f.ctx, notifyCallTimeout)
	defer cancel()
	res := f.store.DB.Conn(ctx).WithContext(ctx).Exec(notifySweepSQL, notifySweepAge.Seconds())
	if res.Error != nil {
		zlog.Debug().Err(res.Error).Msg("[cluster] could not sweep the notices")
		return
	}
	f.metrics.swept(res.RowsAffected)
}

// recentIDs is a bounded set of the ids applied last: past size, the oldest
// is forgotten. Not safe for concurrent use.
type recentIDs struct {
	ids   map[string]struct{}
	slots []string
	next  int
}

func newRecentIDs(size int) *recentIDs {
	return &recentIDs{ids: make(map[string]struct{}, size), slots: make([]string, size)}
}

// add records id, and reports whether it was new.
func (r *recentIDs) add(id string) bool {
	if _, ok := r.ids[id]; ok {
		return false
	}
	if old := r.slots[r.next]; old != "" {
		delete(r.ids, old)
	}
	r.slots[r.next] = id
	r.ids[id] = struct{}{}
	r.next = (r.next + 1) % len(r.slots)
	return true
}
