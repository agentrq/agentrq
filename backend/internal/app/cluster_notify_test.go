// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"context"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/internal/controller/acpv1"
	"github.com/agentrq/agentrq/backend/internal/controller/mcp"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	mapper "github.com/agentrq/agentrq/backend/internal/mapper/api"
	"github.com/agentrq/agentrq/backend/internal/service/eventbus"
	"github.com/agentrq/agentrq/backend/internal/service/idgen"
	"github.com/glebarez/sqlite"
	"github.com/mustafaturan/monoflake"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

const testEventAccount = int64(482467435371298817)

// newNotifyNode is a cluster node named id on bus and store, its metrics in
// a registry of its own; it is stopped when the test ends, started or not.
func newNotifyNode(t *testing.T, id string, bus *eventbus.Bus, store notifyStore) *clusterNode {
	t.Helper()
	block := clusterBlock("127.0.0.1:0")
	block.InstanceID = id
	held := clusterHeld{acp: acpv1.NewHub(), mcp: mcp.NewManager(func(int64, string) *mcp.WorkspaceServer { return &mcp.WorkspaceServer{} })}
	n, err := newClusterNode(block, testClients(t), held, newClusterMetrics(prometheus.NewRegistry()), nil, bus, store)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		n.notify.stop()
		_ = n.listener.Close()
	})
	return n
}

// sqliteStore is a store whose database is no Postgres: every statement
// the notifier runs fails.
func sqliteStore(t *testing.T) notifyStore {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file::memory:"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if sqlDB, err := db.DB(); err == nil {
			_ = sqlDB.Close()
		}
	})
	return notifyStore{DSN: testUnreachableDSN, DB: gormConn{db}}
}

// admitNow admits account on n as a fence that came back would, and drops
// the fences n's queues hold: its workers must not have started.
func admitNow(n *clusterNode, account int64) {
	n.notify.mu.Lock()
	defer n.notify.mu.Unlock()
	n.notify.admitted[account] = struct{}{}
	delete(n.notify.fencing, account)
	for _, q := range n.notify.queues {
		for len(q) > 0 {
			<-q
		}
	}
}

// isAdmitted is whether n applies notices for account.
func isAdmitted(n *clusterNode, account int64) bool {
	n.notify.mu.Lock()
	defer n.notify.mu.Unlock()
	_, ok := n.notify.admitted[account]
	return ok
}

func noticeCount(n *clusterNode, kind, result string) float64 {
	return testutil.ToFloat64(n.metrics.notices.WithLabelValues(kind, result))
}

// queued is how many notifications wait in all of n's queues.
func queued(n *clusterNode) int {
	total := 0
	for _, q := range n.notify.queues {
		total += len(q)
	}
	return total
}

func waitUntil(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); !ok(); {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func receive(t *testing.T, ch chan []byte) string {
	t.Helper()
	select {
	case line := <-ch:
		return string(line)
	case <-time.After(10 * time.Second):
		t.Fatal("no event arrived")
		return ""
	}
}

// nothingMore fails if ch receives anything within a while.
func nothingMore(t *testing.T, ch chan []byte) {
	t.Helper()
	select {
	case line := <-ch:
		t.Errorf("a second event arrived: %q", line)
	case <-time.After(300 * time.Millisecond):
	}
}

// notice is the notification origin would send for an event for account.
func notice(id, origin string, account int64, event string) string {
	return string(mapper.FromClusterNoticeEntityToJSON(entity.ClusterNotice{ID: id, Origin: origin, Account: account, Kind: entity.ClusterNoticeEvent, WorkspaceID: 7, Event: []byte(event)}))
}

// The owner applies a notification once, to its subscribers here; its own,
// one for an account it does not own, a second copy of an id, and one it
// cannot read are dropped, each counted.
func TestANotificationIsAppliedOnlyByItsOwnerAndOnlyOnce(t *testing.T) {
	bus := eventbus.New()
	n := newNotifyNode(t, "agentrq-owner", bus, unreachableStore)
	n.owned.Record(testEventAccount)
	admitNow(n, testEventAccount)
	user := monoflake.ID(testEventAccount).String()
	ch := bus.Subscribe(0, user)
	ws := bus.Subscribe(7, "")

	n.notify.receive(notice("a", "agentrq-other", testEventAccount, `{"type":"x"}`))
	if got := receive(t, ch); got != "data: {\"type\":\"x\"}\n\n" {
		t.Errorf("the account stream got %q", got)
	}
	if got := receive(t, ws); got != "data: {\"type\":\"x\"}\n\n" {
		t.Errorf("the workspace stream got %q", got)
	}
	n.notify.receive(notice("a", "agentrq-other", testEventAccount, `{"type":"x"}`))
	n.notify.receive(notice("b", "agentrq-owner", testEventAccount, `{"type":"x"}`))
	n.notify.receive(notice("c", "agentrq-other", testEventAccount+1, `{"type":"x"}`))
	n.notify.receive(`{"id":"d"}`)
	nothingMore(t, ch)
	for result, want := range map[string]float64{notifyApplied: 1, notifyDroppedDuplicate: 1, notifyDroppedSelf: 1, notifyIgnoredNotOwner: 1} {
		if got := noticeCount(n, entity.ClusterNoticeEvent, result); got != want {
			t.Errorf("%s = %v, want %v", result, got, want)
		}
	}
	if got := noticeCount(n, notifyKindUnknown, notifyDroppedFailed); got != 1 {
		t.Errorf("unreadable = %v", got)
	}
	// Applying publishes nothing: the bus has no notification to send.
	if queued(n) != 0 {
		t.Errorf("an applied event was queued to be sent again")
	}
}

// A CRUD notification runs the in-memory consumers on the owner, and only
// there; it never enters the CRUD topic.
func TestACRUDNotificationRunsTheConsumersOnTheOwner(t *testing.T) {
	n := newNotifyNode(t, "agentrq-owner", eventbus.New(), unreachableStore)
	topic := &fakeTopic{}
	ran := make(chan entity.CRUDEvent, 4)
	if err := n.homeCRUD(topic, func(_ context.Context, ev entity.CRUDEvent) { ran <- ev }); err != nil {
		t.Fatal(err)
	}
	n.owned.Record(testEventAccount)
	admitNow(n, testEventAccount)
	ev := entity.CRUDEvent{Action: entity.ActionTaskAllowAllCommandsToggle, WorkspaceID: testCRUDWorkspace, UserID: testEventAccount, ResourceType: entity.ResourceTask, ResourceID: testCRUDTask}
	payload := string(mapper.FromClusterNoticeEntityToJSON(entity.ClusterNotice{ID: "a", Origin: "agentrq-other", Account: testEventAccount, Kind: entity.ClusterNoticeCRUD, CRUD: ev}))
	n.notify.receive(payload)
	n.notify.receive(payload)
	select {
	case got := <-ran:
		if got != ev {
			t.Errorf("ran %+v", got)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the consumers did not run")
	}
	select {
	case got := <-ran:
		t.Errorf("ran twice: %+v", got)
	case <-time.After(200 * time.Millisecond):
	}
	if topic.published.Load() != 0 || noticeCount(n, entity.ClusterNoticeCRUD, notifyApplied) != 1 || noticeCount(n, entity.ClusterNoticeCRUD, notifyDroppedDuplicate) != 1 {
		t.Errorf("published %d, applied %v", topic.published.Load(), noticeCount(n, entity.ClusterNoticeCRUD, notifyApplied))
	}
}

// Only a task's or a message's event for an account owned elsewhere is
// queued to be sent: an owned account's ran its consumers here.
func TestOnlyACRUDEventForAnAccountOwnedElsewhereIsSent(t *testing.T) {
	n := newNotifyNode(t, "agentrq-other", eventbus.New(), unreachableStore)
	account := testEventAccount
	for _, ev := range []entity.CRUDEvent{
		{Action: entity.ActionWorkspaceUpdate, UserID: account, ResourceType: entity.ResourceWorkspace, ResourceID: 1},
		{Action: entity.ActionTaskCreate, ResourceType: entity.ResourceTask, ResourceID: 1},
		{Action: entity.ActionTaskCreate, UserID: account + 1, ResourceType: entity.ResourceTask, ResourceID: 1},
	} {
		if ev.UserID == account+1 {
			n.owned.Record(account + 1)
			admitNow(n, account+1)
		}
		n.notify.offerCRUD(ev)
	}
	if queued(n) != 0 {
		t.Errorf("queued %d", queued(n))
	}
	n.notify.offerCRUD(entity.CRUDEvent{Action: entity.ActionMessageCreate, UserID: account, ResourceType: entity.ResourceMessage, ResourceID: 1})
	n.notify.offerCRUD(entity.CRUDEvent{Action: entity.ActionTaskUpdate, UserID: account, ResourceType: entity.ResourceTask, ResourceID: 1})
	q := n.notify.queues[notifyQueue(account)]
	if len(q) != 2 {
		t.Fatalf("queued %d", len(q))
	}
	first, second := <-q, <-q
	if first.ID == "" || first.ID == second.ID || first.Origin != "agentrq-other" || first.Kind != entity.ClusterNoticeCRUD || first.CRUD.ResourceType != entity.ResourceMessage {
		t.Errorf("queued %+v then %+v", first, second)
	}
}

// An owned account with no page open here has none anywhere: its event is
// never sent. Nor is one for a user that is no account id.
func TestAnOwnedAccountsEventIsNeverSent(t *testing.T) {
	bus := eventbus.New()
	n := newNotifyNode(t, "agentrq-0", bus, unreachableStore)
	n.owned.Record(testEventAccount)
	admitNow(n, testEventAccount)
	bus.Publish(7, monoflake.ID(testEventAccount).String(), eventbus.Event{Type: "task.updated"})
	bus.Publish(7, "!", eventbus.Event{Type: "task.updated"})
	if queued(n) != 0 {
		t.Errorf("queued %d", queued(n))
	}
	// Owned elsewhere, it is.
	bus.Publish(7, monoflake.ID(testEventAccount+1).String(), eventbus.Event{Type: "task.updated"})
	if queued(n) != 1 {
		t.Errorf("queued %d", queued(n))
	}
}

// A full queue never holds up publish: the event over is dropped and
// counted. A notification the database refuses is dropped too, counted,
// and never retried; one account fills only its own queue.
func TestNotifyingNeverBlocksPublish(t *testing.T) {
	bus := eventbus.New()
	n := newNotifyNode(t, "agentrq-0", bus, sqliteStore(t))
	user := monoflake.ID(testEventAccount).String()
	done := make(chan struct{})
	go func() {
		for range notifyQueueSize + 3 {
			bus.Publish(0, user, eventbus.Event{Type: "x"})
		}
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("publish blocked on a full queue")
	}
	if got := noticeCount(n, entity.ClusterNoticeEvent, notifyDroppedOverflow); got != 3 {
		t.Errorf("dropped on overflow %v", got)
	}
	if queued(n) != notifyQueueSize {
		t.Errorf("queued %d: one account filled more than its queue", queued(n))
	}
	n.notify.start()
	waitUntil(t, "the queue to drain", func() bool {
		return noticeCount(n, entity.ClusterNoticeEvent, notifyDroppedFailed) == notifyQueueSize
	})
	if got := noticeCount(n, entity.ClusterNoticeEvent, notifyPublished); got != 0 {
		t.Errorf("published %v", got)
	}
}

// An oversize body the database will not take is dropped and counted, and
// its notification never sent.
func TestAnOversizeBodyThatCannotBeWrittenIsDropped(t *testing.T) {
	n := newNotifyNode(t, "agentrq-0", eventbus.New(), sqliteStore(t))
	n.notify.publish(entity.ClusterNotice{ID: "a", Origin: "agentrq-0", Account: testEventAccount, Kind: entity.ClusterNoticeEvent, Event: []byte(`{"x":"` + strings.Repeat("y", notifyInlineMax) + `"}`)})
	if noticeCount(n, entity.ClusterNoticeEvent, notifyDroppedFailed) != 1 || noticeCount(n, entity.ClusterNoticeEvent, notifyOversize) != 0 {
		t.Errorf("failed %v, oversize %v", noticeCount(n, entity.ClusterNoticeEvent, notifyDroppedFailed), noticeCount(n, entity.ClusterNoticeEvent, notifyOversize))
	}
}

// A large notification whose row cannot be read is dropped and counted.
func TestARowThatCannotBeReadIsDropped(t *testing.T) {
	n := newNotifyNode(t, "agentrq-owner", eventbus.New(), sqliteStore(t))
	n.owned.Record(testEventAccount)
	admitNow(n, testEventAccount)
	n.notify.receive(`{"id":"a","origin":"agentrq-other","account":"` + strconv.FormatInt(testEventAccount, 10) + `","kind":"event","row":"5"}`)
	if noticeCount(n, entity.ClusterNoticeEvent, notifyDroppedFailed) != 1 || noticeCount(n, entity.ClusterNoticeEvent, notifyApplied) != 0 {
		t.Errorf("failed %v", noticeCount(n, entity.ClusterNoticeEvent, notifyDroppedFailed))
	}
	// A sweep the database refuses is only logged.
	n.notify.sweepOnce()
}

// Accounts made on one node, whose ids share their low bits, still spread
// over every worker.
func TestOneNodesAccountsUseEveryWorker(t *testing.T) {
	ids, err := idgen.New(1)
	if err != nil {
		t.Fatal(err)
	}
	used := map[int]bool{}
	for range 64 {
		used[notifyQueue(ids.NextID())] = true
	}
	if len(used) != notifyWorkers {
		t.Errorf("64 accounts of one node used %d of %d workers", len(used), notifyWorkers)
	}
}

// The recent ids are bounded: past their size the oldest is forgotten.
func TestRecentIDsForgetTheOldest(t *testing.T) {
	r := newRecentIDs(2)
	if !r.add("a") || !r.add("b") || r.add("a") || r.add("b") {
		t.Fatal("two ids within the size")
	}
	if !r.add("c") || len(r.ids) != 2 {
		t.Fatalf("a third: %v", r.ids)
	}
	if !r.add("a") || r.add("c") {
		t.Error("the oldest was not the one forgotten")
	}
}

// A listener that cannot reach its database keeps trying, counted, and
// stop ends it; one whose DSN cannot be read never connects.
func TestAListenerThatCannotConnectRetriesUntilStopped(t *testing.T) {
	base, maximum := notifyRetryBase, notifyRetryMax
	notifyRetryBase, notifyRetryMax = time.Millisecond, 4*time.Millisecond
	t.Cleanup(func() { notifyRetryBase, notifyRetryMax = base, maximum })
	for name, dsn := range map[string]string{"unreachable": testUnreachableDSN, "unreadable": "host=127.0.0.1 port=notaport"} {
		n := newNotifyNode(t, "agentrq-0", eventbus.New(), notifyStore{DSN: dsn})
		n.notify.start()
		waitUntil(t, name+" retries", func() bool {
			return testutil.ToFloat64(n.metrics.connects.WithLabelValues("error")) >= 3
		})
		stopped := make(chan struct{})
		go func() { n.notify.stop(); close(stopped) }()
		select {
		case <-stopped:
		case <-time.After(5 * time.Second):
			t.Fatalf("%s: stop waited on the listener", name)
		}
		if got := testutil.ToFloat64(n.metrics.listener); got != 0 {
			t.Errorf("%s: listening = %v", name, got)
		}
	}
}

// The sweep runs on its own every notifySweepEvery, until stop.
func TestTheSweepRunsOnATimer(t *testing.T) {
	every := notifySweepEvery
	notifySweepEvery = time.Millisecond
	t.Cleanup(func() { notifySweepEvery = every })
	db, err := gorm.Open(sqlite.Open("file::memory:"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	swept := make(chan struct{}, 1)
	if err := db.Callback().Raw().Before("gorm:raw").Register("test:swept", func(tx *gorm.DB) {
		if strings.HasPrefix(tx.Statement.SQL.String(), "DELETE FROM cluster_notices WHERE created_at") {
			select {
			case swept <- struct{}{}:
			default:
			}
		}
	}); err != nil {
		t.Fatal(err)
	}
	n := newNotifyNode(t, "agentrq-0", eventbus.New(), notifyStore{DSN: testUnreachableDSN, DB: gormConn{db}})
	n.notify.start()
	select {
	case <-swept:
	case <-time.After(5 * time.Second):
		t.Fatal("the sweep never ran")
	}
}

// Without prometheus, nothing is counted, and nothing fails.
func TestNotifyCountsWithoutPrometheus(t *testing.T) {
	m := newClusterMetrics(nil)
	m.notice(entity.ClusterNoticeEvent, notifyPublished)
	m.swept(1)
	m.listenerConnect(true)
	m.listening(true)
}

// The add-on host's gates: off, only pages open here count; in cluster
// mode an account owned elsewhere counts as listening, and so does the
// cluster as a whole.
func TestAddOnGatesInClusterMode(t *testing.T) {
	offBus := eventbus.New()
	off := &addOnServices{bus: offBus}
	if off.listening(testEventAccount) || off.anyListening() {
		t.Error("off: listening with no page open")
	}
	user := monoflake.ID(testEventAccount).String()
	ch := offBus.Subscribe(0, user)
	defer offBus.Unsubscribe(0, user, ch)
	if !off.listening(testEventAccount) || !off.anyListening() {
		t.Error("off: a page open here is not listening")
	}

	onBus := eventbus.New()
	n := newNotifyNode(t, "agentrq-0", onBus, unreachableStore)
	on := &addOnServices{bus: onBus}
	if !on.listening(testEventAccount) || !on.anyListening() {
		t.Error("on: an account owned elsewhere is not listening")
	}
	n.owned.Record(testEventAccount)
	if on.listening(testEventAccount) {
		t.Error("on: an owned account with no page open is listening")
	}
	if n.notify.Elsewhere("!") {
		t.Error("a user that is no account id is elsewhere")
	}
}

// A new owner applies no notice for an account until its own fence comes
// back: one received before may have been applied by the previous owner.
// Only its own fence admits the account, one that comes back after a
// release admits nothing, and a fence that never comes back is sent again.
func TestANewOwnerAppliesOnlyWhatFollowsItsFence(t *testing.T) {
	bus := eventbus.New()
	n := newNotifyNode(t, "agentrq-owner", bus, unreachableStore)
	ch := bus.Subscribe(0, monoflake.ID(testEventAccount).String())
	queue := n.notify.queues[notifyQueue(testEventAccount)]
	fenceOf := func(id, origin string) string {
		return string(mapper.FromClusterNoticeEntityToJSON(entity.ClusterNotice{ID: id, Origin: origin, Account: testEventAccount, Kind: entity.ClusterNoticeFence}))
	}
	if n.notify.admit(testEventAccount) || queued(n) != 0 {
		t.Fatal("an account owned elsewhere was admitted or fenced")
	}

	// Joining sends the fence; the notices before it comes back send none.
	n.owned.Record(testEventAccount)
	n.notify.join(testEventAccount)
	n.notify.receive(notice("a", "agentrq-other", testEventAccount, `{"type":"before"}`))
	n.notify.receive(notice("b", "agentrq-other", testEventAccount, `{"type":"before"}`))
	if got := noticeCount(n, entity.ClusterNoticeEvent, notifyDroppedFenced); got != 2 || queued(n) != 1 {
		t.Fatalf("dropped %v behind the fence, %d fences queued", got, queued(n))
	}
	fence := <-queue
	if fence.Kind != entity.ClusterNoticeFence || fence.Origin != "agentrq-owner" || fence.Account != testEventAccount || fence.ID == "" {
		t.Fatalf("the fence is %+v", fence)
	}
	n.notify.receive(fenceOf(fence.ID, "agentrq-other"))
	n.notify.receive(fenceOf("stale", "agentrq-owner"))
	if isAdmitted(n, testEventAccount) {
		t.Fatal("another instance's fence, or a stale one, admitted the account")
	}
	n.notify.receive(fenceOf(fence.ID, "agentrq-owner"))
	if !isAdmitted(n, testEventAccount) || noticeCount(n, entity.ClusterNoticeFence, notifyApplied) != 1 {
		t.Fatal("the fence that came back did not admit the account")
	}
	n.notify.receive(notice("c", "agentrq-other", testEventAccount, `{"type":"after"}`))
	if got := receive(t, ch); got != "data: {\"type\":\"after\"}\n\n" {
		t.Errorf("after the fence: %q", got)
	}
	nothingMore(t, ch)

	// Released and joined again, it is fenced again; that fence, back after
	// a second release, admits nothing.
	n.owned.Release(testEventAccount)
	n.notify.forget(testEventAccount)
	n.owned.Record(testEventAccount)
	n.notify.receive(notice("d", "agentrq-other", testEventAccount, `{"type":"x"}`))
	again := <-queue
	n.owned.Release(testEventAccount)
	n.notify.receive(fenceOf(again.ID, "agentrq-owner"))
	n.notify.join(testEventAccount)
	n.notify.forget(testEventAccount)
	if isAdmitted(n, testEventAccount) || queued(n) != 0 {
		t.Fatal("a fence back after the release admitted the account, or one was sent for an account not owned")
	}

	// A fence that does not come back in time is sent again.
	retry := notifyFenceRetry
	notifyFenceRetry = 0
	t.Cleanup(func() { notifyFenceRetry = retry })
	n.owned.Record(testEventAccount)
	n.notify.receive(notice("e", "agentrq-other", testEventAccount, `{"type":"x"}`))
	if queued(n) != 2 {
		t.Fatalf("%d fences queued, want 2", queued(n))
	}
	// Any fence sent since the join admits it, the first one too.
	first := <-queue
	<-queue
	n.notify.receive(fenceOf(first.ID, "agentrq-owner"))
	if !isAdmitted(n, testEventAccount) {
		t.Error("an earlier fence of the same join did not admit the account")
	}
	// Admitted, a join sends no fence, and a fence coming back twice
	// changes nothing.
	n.notify.join(testEventAccount)
	n.notify.receive(fenceOf(first.ID, "agentrq-owner"))
	if queued(n) != 0 {
		t.Errorf("%d fences queued for an admitted account", queued(n))
	}
	nothingMore(t, ch)
}
