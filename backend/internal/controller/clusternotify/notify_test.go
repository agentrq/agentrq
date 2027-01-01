// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package clusternotify

import (
	"context"
	"strconv"
	"strings"
	"testing"
	"time"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	mapper "github.com/agentrq/agentrq/backend/internal/mapper/api"
	"github.com/agentrq/agentrq/backend/internal/repository/clusternotices"
	"github.com/agentrq/agentrq/backend/internal/service/eventbus"
	"github.com/agentrq/agentrq/backend/internal/service/idgen"
	"github.com/glebarez/sqlite"
	"github.com/mustafaturan/monoflake"
	"gorm.io/gorm"
)

// Zero timings are the defaults; set ones are kept.
func TestZeroTimingsAreTheDefaults(t *testing.T) {
	n := newNode(t, "agentrq-0", sqliteRepo(t), testUnreachableDSN)
	if n.t != DefaultTimings {
		t.Errorf("timings %+v", n.t)
	}
	fast := DefaultTimings
	fast.SweepEvery = time.Millisecond
	n = newNode(t, "agentrq-0", sqliteRepo(t), testUnreachableDSN, func(p *Params) { p.Timings = fast })
	if n.t != fast {
		t.Errorf("timings %+v", n.t)
	}
	// With no Claimed, a claim lets go of nothing.
	n.claimed(testEventAccount)
}

// The owner applies a notification once, to its subscribers here; its own,
// one for an account it does not own, a second copy of an id, and one it
// cannot read are dropped, each counted.
func TestANotificationIsAppliedOnlyByItsOwnerAndOnlyOnce(t *testing.T) {
	n := newNode(t, "agentrq-owner", sqliteRepo(t), testUnreachableDSN)
	n.owned.Record(testEventAccount)
	admitNow(n, testEventAccount)
	user := monoflake.ID(testEventAccount).String()
	ch := n.bus.Subscribe(0, user, user)
	ws := n.bus.Subscribe(7, user, user)

	n.receive(notice("a", "agentrq-other", testEventAccount, `{"type":"x"}`))
	if got := receive(t, ch); got != "data: {\"type\":\"x\"}\n\n" {
		t.Errorf("the account stream got %q", got)
	}
	if got := receive(t, ws); got != "data: {\"type\":\"x\"}\n\n" {
		t.Errorf("the workspace stream got %q", got)
	}
	n.receive(notice("a", "agentrq-other", testEventAccount, `{"type":"x"}`))
	n.receive(notice("b", "agentrq-owner", testEventAccount, `{"type":"x"}`))
	n.receive(notice("c", "agentrq-other", testEventAccount+1, `{"type":"x"}`))
	n.receive(`{"id":"d"}`)
	nothingMore(t, ch)
	for result, want := range map[string]float64{Applied: 1, DroppedDuplicate: 1, DroppedSelf: 1, IgnoredNotOwner: 1} {
		if got := n.m.notice(entity.ClusterNoticeEvent, result); got != want {
			t.Errorf("%s = %v, want %v", result, got, want)
		}
	}
	if got := n.m.notice(KindUnknown, DroppedFailed); got != 1 {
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
	n := newNode(t, "agentrq-owner", sqliteRepo(t), testUnreachableDSN)
	topic := &fakeTopic{}
	ran := make(chan entity.CRUDEvent, 4)
	if err := n.HomeCRUD(topic, func(_ context.Context, ev entity.CRUDEvent) { ran <- ev }); err != nil {
		t.Fatal(err)
	}
	n.owned.Record(testEventAccount)
	admitNow(n, testEventAccount)
	ev := entity.CRUDEvent{Action: entity.ActionTaskAllowAllCommandsToggle, WorkspaceID: testCRUDWorkspace, UserID: testEventAccount, ResourceType: entity.ResourceTask, ResourceID: testCRUDTask}
	payload := string(mapper.FromClusterNoticeEntityToJSON(entity.ClusterNotice{ID: "a", Origin: "agentrq-other", Account: testEventAccount, Kind: entity.ClusterNoticeCRUD, CRUD: ev}))
	n.receive(payload)
	n.receive(payload)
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
	if topic.published.Load() != 0 || n.m.notice(entity.ClusterNoticeCRUD, Applied) != 1 || n.m.notice(entity.ClusterNoticeCRUD, DroppedDuplicate) != 1 {
		t.Errorf("published %d, applied %v", topic.published.Load(), n.m.notice(entity.ClusterNoticeCRUD, Applied))
	}
}

// Only a task's, a message's or a deleted workspace's event for an account owned
// elsewhere is queued to be sent: an owned account's ran its consumers here.
func TestOnlyACRUDEventForAnAccountOwnedElsewhereIsSent(t *testing.T) {
	n := newNode(t, "agentrq-other", sqliteRepo(t), testUnreachableDSN)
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
		n.offerCRUD(ev)
	}
	if queued(n) != 0 {
		t.Errorf("queued %d", queued(n))
	}
	n.offerCRUD(entity.CRUDEvent{Action: entity.ActionMessageCreate, UserID: account, ResourceType: entity.ResourceMessage, ResourceID: 1})
	n.offerCRUD(entity.CRUDEvent{Action: entity.ActionTaskUpdate, UserID: account, ResourceType: entity.ResourceTask, ResourceID: 1})
	n.offerCRUD(entity.CRUDEvent{Action: entity.ActionWorkspaceDelete, UserID: account, ResourceType: entity.ResourceWorkspace, ResourceID: 1})
	n.offerCRUD(entity.CRUDEvent{Action: entity.ActionWorkspaceMove, UserID: account, ResourceType: entity.ResourceWorkspace, ResourceID: 1})
	q := n.queues[queueOf(account)]
	if len(q) != 4 {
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
	n := newNode(t, "agentrq-0", sqliteRepo(t), testUnreachableDSN)
	n.owned.Record(testEventAccount)
	admitNow(n, testEventAccount)
	n.bus.Publish(7, monoflake.ID(testEventAccount).String(), eventbus.Event{Type: "task.updated"})
	n.bus.Publish(7, "!", eventbus.Event{Type: "task.updated"})
	if queued(n) != 0 {
		t.Errorf("queued %d", queued(n))
	}
	if n.Elsewhere("!") {
		t.Error("a user that is no account id is elsewhere")
	}
	// Owned elsewhere, it is.
	n.bus.Publish(7, monoflake.ID(testEventAccount+1).String(), eventbus.Event{Type: "task.updated"})
	if queued(n) != 1 {
		t.Errorf("queued %d", queued(n))
	}
}

// A full queue never holds up publish: the event over is dropped and
// counted. A notification the database refuses is dropped too, counted,
// and never retried; one account fills only its own queue.
func TestNotifyingNeverBlocksPublish(t *testing.T) {
	n := newNode(t, "agentrq-0", sqliteRepo(t), testUnreachableDSN)
	user := monoflake.ID(testEventAccount).String()
	done := make(chan struct{})
	go func() {
		for range queueSize + 3 {
			n.bus.Publish(0, user, eventbus.Event{Type: "x"})
		}
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("publish blocked on a full queue")
	}
	if got := n.m.notice(entity.ClusterNoticeEvent, DroppedOverflow); got != 3 {
		t.Errorf("dropped on overflow %v", got)
	}
	if queued(n) != queueSize {
		t.Errorf("queued %d: one account filled more than its queue", queued(n))
	}
	n.Start()
	waitUntil(t, "the queue to drain", func() bool {
		return n.m.notice(entity.ClusterNoticeEvent, DroppedFailed) == queueSize
	})
	if got := n.m.notice(entity.ClusterNoticeEvent, Published); got != 0 {
		t.Errorf("published %v", got)
	}
}

// An oversize body the database will not take is dropped and counted, and
// its notification never sent.
func TestAnOversizeBodyThatCannotBeWrittenIsDropped(t *testing.T) {
	n := newNode(t, "agentrq-0", sqliteRepo(t), testUnreachableDSN)
	n.publish(entity.ClusterNotice{ID: "a", Origin: "agentrq-0", Account: testEventAccount, Kind: entity.ClusterNoticeEvent, Event: []byte(`{"x":"` + strings.Repeat("y", inlineMax) + `"}`)})
	if n.m.notice(entity.ClusterNoticeEvent, DroppedFailed) != 1 || n.m.notice(entity.ClusterNoticeEvent, Oversize) != 0 {
		t.Errorf("failed %v, oversize %v", n.m.notice(entity.ClusterNoticeEvent, DroppedFailed), n.m.notice(entity.ClusterNoticeEvent, Oversize))
	}
}

// A large notification whose row cannot be read is dropped and counted.
func TestARowThatCannotBeReadIsDropped(t *testing.T) {
	n := newNode(t, "agentrq-owner", sqliteRepo(t), testUnreachableDSN)
	n.owned.Record(testEventAccount)
	admitNow(n, testEventAccount)
	n.receive(`{"id":"a","origin":"agentrq-other","account":"` + strconv.FormatInt(testEventAccount, 10) + `","kind":"event","row":"5"}`)
	if n.m.notice(entity.ClusterNoticeEvent, DroppedFailed) != 1 || n.m.notice(entity.ClusterNoticeEvent, Applied) != 0 {
		t.Errorf("failed %v", n.m.notice(entity.ClusterNoticeEvent, DroppedFailed))
	}
	// A sweep the database refuses is only logged.
	n.sweepOnce()
	if n.m.sweptRows() != 0 {
		t.Errorf("swept %d", n.m.sweptRows())
	}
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
		used[queueOf(ids.NextID())] = true
	}
	if len(used) != workers {
		t.Errorf("64 accounts of one node used %d of %d workers", len(used), workers)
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
// Stop ends it; one whose DSN cannot be read never connects.
func TestAListenerThatCannotConnectRetriesUntilStopped(t *testing.T) {
	fast := DefaultTimings
	fast.RetryBase, fast.RetryMax = time.Millisecond, 4*time.Millisecond
	for name, dsn := range map[string]string{"unreachable": testUnreachableDSN, "unreadable": "host=127.0.0.1 port=notaport"} {
		n := newNode(t, "agentrq-0", sqliteRepo(t), dsn, func(p *Params) { p.Timings = fast })
		n.Start()
		waitUntil(t, name+" retries", func() bool { return n.m.connected(false) >= 3 })
		stopped := make(chan struct{})
		go func() { n.Stop(); close(stopped) }()
		select {
		case <-stopped:
		case <-time.After(5 * time.Second):
			t.Fatalf("%s: stop waited on the listener", name)
		}
		if n.m.isListening() {
			t.Errorf("%s: listening", name)
		}
	}
}

// The sweep runs on its own every SweepEvery, until Stop.
func TestTheSweepRunsOnATimer(t *testing.T) {
	fast := DefaultTimings
	fast.SweepEvery = time.Millisecond
	db := openDB(t, sqlite.Open("file::memory:"))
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
	n := newNode(t, "agentrq-0", clusternotices.New(gormConn{db}), testUnreachableDSN, func(p *Params) { p.Timings = fast })
	n.Start()
	select {
	case <-swept:
	case <-time.After(5 * time.Second):
		t.Fatal("the sweep never ran")
	}
}

// A CRUD topic that cannot be read stops the start.
func TestACRUDTopicItCannotReadStopsTheStart(t *testing.T) {
	n := newNode(t, "agentrq-0", sqliteRepo(t), testUnreachableDSN)
	err := n.HomeCRUD(&fakeTopic{fail: true}, nil)
	if err == nil || err.Error() != "cluster: subscribe the CRUD notifier: pubsub not found" || n.sub != nil {
		t.Errorf("err %v, subscription %v", err, n.sub)
	}
}

// A new owner applies no notice for an account until its own fence comes
// back: one received before may have been applied by the previous owner.
// Only its own fence admits the account, one that comes back after a
// release admits nothing, and a fence that never comes back is sent again.
func TestANewOwnerAppliesOnlyWhatFollowsItsFence(t *testing.T) {
	n := newNode(t, "agentrq-owner", sqliteRepo(t), testUnreachableDSN)
	ch := n.bus.Subscribe(0, monoflake.ID(testEventAccount).String(), monoflake.ID(testEventAccount).String())
	queue := n.queues[queueOf(testEventAccount)]
	if n.admit(testEventAccount) || queued(n) != 0 {
		t.Fatal("an account owned elsewhere was admitted or fenced")
	}

	// Joining sends the fence; the notices before it comes back send none.
	n.owned.Record(testEventAccount)
	n.Join(testEventAccount)
	n.receive(notice("a", "agentrq-other", testEventAccount, `{"type":"before"}`))
	n.receive(notice("b", "agentrq-other", testEventAccount, `{"type":"before"}`))
	if got := n.m.notice(entity.ClusterNoticeEvent, DroppedFenced); got != 2 || queued(n) != 1 {
		t.Fatalf("dropped %v behind the fence, %d fences queued", got, queued(n))
	}
	fence := <-queue
	if fence.Kind != entity.ClusterNoticeFence || fence.Origin != "agentrq-owner" || fence.Account != testEventAccount || fence.ID == "" {
		t.Fatalf("the fence is %+v", fence)
	}
	n.receive(fenceNotice(fence.ID, "agentrq-other", testEventAccount))
	n.receive(fenceNotice("stale", "agentrq-owner", testEventAccount))
	if isAdmitted(n, testEventAccount) {
		t.Fatal("another instance's fence, or a stale one, admitted the account")
	}
	n.receive(fenceNotice(fence.ID, "agentrq-owner", testEventAccount))
	if !isAdmitted(n, testEventAccount) || n.m.notice(entity.ClusterNoticeFence, Applied) != 1 {
		t.Fatal("the fence that came back did not admit the account")
	}
	n.receive(notice("c", "agentrq-other", testEventAccount, `{"type":"after"}`))
	if got := receive(t, ch); got != "data: {\"type\":\"after\"}\n\n" {
		t.Errorf("after the fence: %q", got)
	}
	nothingMore(t, ch)

	// Released and joined again, it is fenced again; that fence, back after
	// a second release, admits nothing.
	n.owned.Release(testEventAccount)
	n.Forget(testEventAccount)
	n.owned.Record(testEventAccount)
	n.receive(notice("d", "agentrq-other", testEventAccount, `{"type":"x"}`))
	again := <-queue
	n.owned.Release(testEventAccount)
	n.receive(fenceNotice(again.ID, "agentrq-owner", testEventAccount))
	n.Join(testEventAccount)
	n.Forget(testEventAccount)
	if isAdmitted(n, testEventAccount) || queued(n) != 0 {
		t.Fatal("a fence back after the release admitted the account, or one was sent for an account not owned")
	}

	// A fence that does not come back in time is sent again.
	n.t.FenceRetry = 0
	n.owned.Record(testEventAccount)
	n.receive(notice("e", "agentrq-other", testEventAccount, `{"type":"x"}`))
	if queued(n) != 2 {
		t.Fatalf("%d fences queued, want 2", queued(n))
	}
	// Any fence sent since the join admits it, the first one too.
	first := <-queue
	<-queue
	n.receive(fenceNotice(first.ID, "agentrq-owner", testEventAccount))
	if !isAdmitted(n, testEventAccount) {
		t.Error("an earlier fence of the same join did not admit the account")
	}
	// Admitted, a join sends no fence, and a fence coming back twice
	// changes nothing.
	n.Join(testEventAccount)
	n.receive(fenceNotice(first.ID, "agentrq-owner", testEventAccount))
	if queued(n) != 0 {
		t.Errorf("%d fences queued for an admitted account", queued(n))
	}
	nothingMore(t, ch)
}

func TestMachineRevocationReachesEvenANonOwner(t *testing.T) {
	owner := newNode(t, "owner", sqliteRepo(t), testUnreachableDSN)
	owner.owned.Record(testEventAccount)
	admitNow(owner, testEventAccount)
	other := newNode(t, "other", sqliteRepo(t), testUnreachableDSN)
	ran := make(chan entity.CRUDEvent, 4)
	other.apply = func(_ context.Context, ev entity.CRUDEvent) { ran <- ev }
	ev := entity.CRUDEvent{UserID: testEventAccount, ResourceType: entity.ResourceMachine, ResourceID: 7}
	for _, action := range []entity.Action{entity.ActionMachineDisable, entity.ActionMachineRemove} {
		ev.Action = action
		owner.offerCRUD(ev)
		if queued(owner) != 1 {
			t.Fatalf("owner did not queue %v", action)
		}
		payload := string(mapper.FromClusterNoticeEntityToJSON(<-owner.queues[queueOf(testEventAccount)]))
		other.receive(payload)
		other.receive(payload)
		owner.receive(payload)
		select {
		case got := <-ran:
			if got != ev {
				t.Errorf("got %+v, want %+v", got, ev)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("revocation did not reach the other instance")
		}
	}
	ev.Action = entity.ActionMachineEnable
	owner.offerCRUD(ev)
	if queued(owner) != 0 || queued(other) != 0 || other.m.notice(entity.ClusterNoticeCRUD, DroppedDuplicate) != 2 || owner.m.notice(entity.ClusterNoticeCRUD, DroppedSelf) != 2 {
		t.Fatal("a revocation was repeated or an enable was sent")
	}
}
