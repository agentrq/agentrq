// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package clusternotify

import (
	"context"
	"crypto/rand"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	mapper "github.com/agentrq/agentrq/backend/internal/mapper/api"
	"github.com/agentrq/agentrq/backend/internal/repository/clusternotices"
	"github.com/agentrq/agentrq/backend/internal/service/eventbus"
	"github.com/mustafaturan/monoflake"
	"gorm.io/gorm"
)

// These tests run several instances on one Postgres database, which
// AGENTRQ_TEST_POSTGRES_DSN names; without it they are skipped.

// pgRepo is a repository on a fresh database, the database, and its DSN.
func pgRepo(t *testing.T) (clusternotices.Repository, *gorm.DB, string) {
	t.Helper()
	db, dsn := freshPostgres(t)
	return clusternotices.New(gormConn{db}), db, dsn
}

// send notifies each payload on the channel, as a worker does.
func send(t *testing.T, db *gorm.DB, payloads ...string) {
	t.Helper()
	for _, p := range payloads {
		if err := db.Exec("SELECT pg_notify(?, ?)", clusternotices.Channel, p).Error; err != nil {
			t.Fatal(err)
		}
	}
}

// crudRuns records what a notifier's CRUD consumers ran.
type crudRuns struct {
	mu  sync.Mutex
	ran []entity.CRUDEvent
}

func (r *crudRuns) apply(_ context.Context, ev entity.CRUDEvent) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.ran = append(r.ran, ev)
}

func (r *crudRuns) all() []entity.CRUDEvent {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]entity.CRUDEvent(nil), r.ran...)
}

// pgCluster is three instances on one database: owner owns the account,
// events are made on other, and third owns none of it.
type pgCluster struct {
	owner, other, third    *node
	db                     *gorm.DB
	ownerTopic, otherTopic *fakeTopic
	ownerRuns              *crudRuns
	// otherApplied and thirdApplied count what their consumers ran for a
	// notification.
	otherApplied, thirdApplied atomic.Int32
}

func newPGCluster(t *testing.T, change ...func(*Params)) *pgCluster {
	t.Helper()
	repo, db, dsn := pgRepo(t)
	pc := &pgCluster{db: db, ownerTopic: &fakeTopic{}, otherTopic: &fakeTopic{}, ownerRuns: &crudRuns{}}
	pc.owner = newNode(t, "agentrq-owner", repo, dsn, change...)
	pc.other = newNode(t, "agentrq-other", repo, dsn, change...)
	pc.third = newNode(t, "agentrq-third", repo, dsn, change...)
	if err := pc.owner.HomeCRUD(pc.ownerTopic, pc.ownerRuns.apply); err != nil {
		t.Fatal(err)
	}
	if err := pc.other.HomeCRUD(pc.otherTopic, func(context.Context, entity.CRUDEvent) { pc.otherApplied.Add(1) }); err != nil {
		t.Fatal(err)
	}
	if err := pc.third.HomeCRUD(&fakeTopic{}, func(context.Context, entity.CRUDEvent) { pc.thirdApplied.Add(1) }); err != nil {
		t.Fatal(err)
	}
	for _, n := range []*node{pc.owner, pc.other, pc.third} {
		n.Start()
	}
	for _, n := range []*node{pc.owner, pc.other, pc.third} {
		waitUntil(t, n.origin+" to listen", n.m.isListening)
	}
	// Joined once every instance listens, its fence is not lost.
	pc.owner.owned.Record(testEventAccount)
	fenceThrough(t, pc.owner, testEventAccount)
	return pc
}

// fenceThrough has n, which owns account, send its fence through the
// database and wait for it to come back.
func fenceThrough(t *testing.T, n *node, account int64) {
	t.Helper()
	if n.admit(account) {
		t.Fatalf("%s applied notices for %d before its fence came back", n.origin, account)
	}
	waitUntil(t, n.origin+"'s fence", func() bool { return isAdmitted(n, account) })
}

func rows(t *testing.T, db *gorm.DB) int64 {
	t.Helper()
	var n int64
	if err := db.Raw("SELECT count(*) FROM cluster_notices").Scan(&n).Error; err != nil {
		t.Fatal(err)
	}
	return n
}

func noticeTable(t *testing.T, db *gorm.DB) bool {
	t.Helper()
	var exists bool
	if err := db.Raw("SELECT to_regclass('cluster_notices') IS NOT NULL").Scan(&exists).Error; err != nil {
		t.Fatal(err)
	}
	return exists
}

// An event made on an instance that does not own the account reaches the
// owner's streams exactly once. The instance that made it drops its own
// copy, a third instance ignores it, and the owner sends nothing on.
func TestPGAnEventReachesItsOwnerExactlyOnce(t *testing.T) {
	pc := newPGCluster(t)
	user := monoflake.ID(testEventAccount).String()
	ch := pc.owner.bus.Subscribe(0, user, user)
	ws := pc.owner.bus.Subscribe(7, user, user)
	pc.other.bus.Publish(7, user, eventbus.Event{Type: "team.task.updated", Payload: map[string]string{"id": "x"}, Scope: "t"})
	want := "data: {\"type\":\"team.task.updated\",\"payload\":{\"id\":\"x\"},\"teamId\":\"t\"}\n\n"
	if got := receive(t, ch); got != want {
		t.Errorf("the owner's account stream got %q", got)
	}
	if got := receive(t, ws); got != want {
		t.Errorf("the owner's workspace stream got %q", got)
	}
	waitUntil(t, "every instance to see it", func() bool {
		return pc.other.m.notice(entity.ClusterNoticeEvent, DroppedSelf) == 1 &&
			pc.third.m.notice(entity.ClusterNoticeEvent, IgnoredNotOwner) == 1
	})
	nothingMore(t, ch)
	if pc.other.m.notice(entity.ClusterNoticeEvent, Published) != 1 || pc.owner.m.notice(entity.ClusterNoticeEvent, Applied) != 1 {
		t.Errorf("published %v, applied %v", pc.other.m.notice(entity.ClusterNoticeEvent, Published), pc.owner.m.notice(entity.ClusterNoticeEvent, Applied))
	}
	for _, n := range []*node{pc.owner, pc.third} {
		if got := n.m.notice(entity.ClusterNoticeEvent, Published); got != 0 {
			t.Errorf("%s published %v", n.origin, got)
		}
	}
	if pc.third.m.notice(entity.ClusterNoticeEvent, Applied) != 0 || pc.other.m.notice(entity.ClusterNoticeEvent, Applied) != 0 {
		t.Error("an instance that does not own the account applied it")
	}
}

// An event for an account the instance owns is handled there: nothing is
// notified.
func TestPGAnOwnedAccountsEventIsNeverNotified(t *testing.T) {
	pc := newPGCluster(t)
	mine := testEventAccount + 1
	pc.other.owned.Record(mine)
	pc.other.bus.Publish(7, monoflake.ID(mine).String(), eventbus.Event{Type: "task.updated"})
	time.Sleep(300 * time.Millisecond)
	for _, n := range []*node{pc.owner, pc.other, pc.third} {
		for _, result := range []string{Published, DroppedSelf, IgnoredNotOwner, Applied} {
			if got := n.m.notice(entity.ClusterNoticeEvent, result); got != 0 {
				t.Errorf("%s %s = %v", n.origin, result, got)
			}
		}
	}
}

// A notification sent twice is applied once.
func TestPGADuplicateIsAppliedOnce(t *testing.T) {
	pc := newPGCluster(t)
	user := monoflake.ID(testEventAccount).String()
	ch := pc.owner.bus.Subscribe(0, user, user)
	payload := notice(rand.Text(), "agentrq-other", testEventAccount, `{"type":"x"}`)
	send(t, pc.db, payload, payload)
	receive(t, ch)
	waitUntil(t, "the copy", func() bool { return pc.owner.m.notice(entity.ClusterNoticeEvent, DroppedDuplicate) == 1 })
	nothingMore(t, ch)
	if got := pc.owner.m.notice(entity.ClusterNoticeEvent, Applied); got != 1 {
		t.Errorf("applied %v", got)
	}
}

// Postgres folds identical payloads notified in one transaction: two
// identical events, each with an id of its own, both arrive.
func TestPGIdenticalEventsInOneTransactionBothArrive(t *testing.T) {
	pc := newPGCluster(t)
	user := monoflake.ID(testEventAccount).String()
	ch := pc.owner.bus.Subscribe(0, user, user)
	same := notice("same", "agentrq-other", testEventAccount, `{"type":"x"}`)
	if err := pc.db.Transaction(func(tx *gorm.DB) error {
		for _, p := range []string{
			notice(rand.Text(), "agentrq-other", testEventAccount, `{"type":"x"}`),
			notice(rand.Text(), "agentrq-other", testEventAccount, `{"type":"x"}`),
			same, same,
		} {
			if err := tx.Exec("SELECT pg_notify(?, ?)", clusternotices.Channel, p).Error; err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	for range 3 {
		receive(t, ch)
	}
	nothingMore(t, ch)
	if got := pc.owner.m.notice(entity.ClusterNoticeEvent, Applied); got != 3 {
		t.Errorf("applied %v: the ids did not keep the two apart", got)
	}
	if got := pc.owner.m.notice(entity.ClusterNoticeEvent, DroppedDuplicate); got != 0 {
		t.Errorf("the folded copy arrived: %v", got)
	}
}

// An event too large to notify inline waits in a row its owner reads and
// deletes; the instances that do not own it leave the row alone. The sweep
// deletes what nobody read in time, and sweeping again deletes nothing more.
func TestPGAnOversizeEventGoesThroughTheTableAndTheSweepRuns(t *testing.T) {
	pc := newPGCluster(t)
	user := monoflake.ID(testEventAccount).String()
	ch := pc.owner.bus.Subscribe(0, user, user)
	big := strings.Repeat("y", 2*inlineMax)
	pc.other.bus.Publish(0, user, eventbus.Event{Type: "big", Payload: big})
	if got := receive(t, ch); got != "data: {\"type\":\"big\",\"payload\":\""+big+"\"}\n\n" {
		t.Errorf("the owner got %d bytes", len(got))
	}
	waitUntil(t, "the third to ignore it", func() bool {
		return pc.third.m.notice(entity.ClusterNoticeEvent, IgnoredNotOwner) == 1
	})
	if pc.other.m.notice(entity.ClusterNoticeEvent, Oversize) != 1 || pc.other.m.notice(entity.ClusterNoticeEvent, Published) != 1 {
		t.Errorf("oversize %v", pc.other.m.notice(entity.ClusterNoticeEvent, Oversize))
	}
	if n := rows(t, pc.db); n != 0 {
		t.Errorf("%d rows left after the owner read it", n)
	}

	// A row nobody read for longer than the sweep's age, and a fresh one.
	if err := pc.db.Exec("INSERT INTO cluster_notices (body, created_at) VALUES ('old', now() - interval '10 minutes'), ('fresh', now())").Error; err != nil {
		t.Fatal(err)
	}
	pc.other.sweepOnce()
	pc.third.sweepOnce()
	if n := rows(t, pc.db); n != 1 {
		t.Errorf("%d rows after the sweep, want the fresh one", n)
	}
	if swept := pc.other.m.sweptRows() + pc.third.m.sweptRows(); swept != 1 {
		t.Errorf("swept %v", swept)
	}

	// A notification naming a row that is gone is dropped.
	send(t, pc.db, `{"id":"`+rand.Text()+`","origin":"agentrq-other","account":"482467435371298817","kind":"event","row":"999999"}`)
	waitUntil(t, "the missing row", func() bool {
		return pc.owner.m.notice(entity.ClusterNoticeEvent, DroppedFailed) == 1
	})
	// A row whose body is not the notice that named it is dropped too.
	var row int64
	if err := pc.db.Raw("INSERT INTO cluster_notices (body) VALUES (?) RETURNING id", notice("another", "agentrq-other", testEventAccount, `{"type":"x"}`)).Scan(&row).Error; err != nil {
		t.Fatal(err)
	}
	send(t, pc.db, string(mapper.FromClusterNoticeEntityToJSON(entity.ClusterNotice{ID: rand.Text(), Origin: "agentrq-other", Account: testEventAccount, Kind: entity.ClusterNoticeEvent, Row: row})))
	waitUntil(t, "the wrong row", func() bool {
		return pc.owner.m.notice(entity.ClusterNoticeEvent, DroppedFailed) == 2
	})
	nothingMore(t, ch)
}

// A listener whose connection is killed reconnects, and goes on applying.
// Its connection is named for its instance.
func TestPGTheListenerReconnects(t *testing.T) {
	fast := DefaultTimings
	fast.RetryBase = 10 * time.Millisecond
	pc := newPGCluster(t, func(p *Params) { p.Timings = fast })
	var killed int64
	if err := pc.db.Raw("SELECT count(pg_terminate_backend(pid)) FROM pg_stat_activity WHERE application_name = ?", "agentrq-listener agentrq-owner").Scan(&killed).Error; err != nil || killed != 1 {
		t.Fatalf("killed %d: %v", killed, err)
	}
	waitUntil(t, "the reconnect", func() bool {
		return pc.owner.m.connected(true) == 2 && pc.owner.m.isListening()
	})
	user := monoflake.ID(testEventAccount).String()
	ch := pc.owner.bus.Subscribe(0, user, user)
	pc.other.bus.Publish(0, user, eventbus.Event{Type: "after"})
	if got := receive(t, ch); got != "data: {\"type\":\"after\",\"payload\":null}\n\n" {
		t.Errorf("after the reconnect: %q", got)
	}
}

// A task's allow-all switched, and a message in it, on an instance that does
// not own the account: the owner's in-memory consumers run for both, once.
// Nothing enters the owner's CRUD topic, so the consumers there ran only
// where the events were made; no other instance runs the in-memory ones.
func TestPGCRUDEventsRunTheirMemoryConsumersOnceOnTheOwner(t *testing.T) {
	pc := newPGCluster(t)
	account := testEventAccount
	toggle := entity.CRUDEvent{Action: entity.ActionTaskAllowAllCommandsToggle, WorkspaceID: testCRUDWorkspace, UserID: account, ResourceType: entity.ResourceTask, ResourceID: testCRUDTask}
	message := entity.CRUDEvent{Action: entity.ActionMessageCreate, WorkspaceID: testCRUDWorkspace, UserID: account, ResourceType: entity.ResourceMessage, ResourceID: testCRUDMessage}
	pc.otherTopic.publish(toggle)
	pc.otherTopic.publish(message)
	pc.otherTopic.publish("not an event")

	waitUntil(t, "both consumers", func() bool { return len(pc.ownerRuns.all()) == 2 })
	waitUntil(t, "the third to ignore both", func() bool {
		return pc.third.m.notice(entity.ClusterNoticeCRUD, IgnoredNotOwner) == 2
	})
	time.Sleep(300 * time.Millisecond)
	// Each runs once, in no promised order: every notice is applied on a
	// goroutine of its own.
	if got := pc.ownerRuns.all(); len(got) != 2 || !slices.Contains(got, toggle) || !slices.Contains(got, message) {
		t.Errorf("the owner ran %+v", got)
	}
	if pc.other.m.notice(entity.ClusterNoticeCRUD, Published) != 2 || pc.owner.m.notice(entity.ClusterNoticeCRUD, Applied) != 2 {
		t.Errorf("published %v, applied %v", pc.other.m.notice(entity.ClusterNoticeCRUD, Published), pc.owner.m.notice(entity.ClusterNoticeCRUD, Applied))
	}
	if pc.ownerTopic.published.Load() != 0 || pc.otherApplied.Load() != 0 || pc.thirdApplied.Load() != 0 {
		t.Errorf("published on the owner's topic %d times; ran on other %d, third %d times", pc.ownerTopic.published.Load(), pc.otherApplied.Load(), pc.thirdApplied.Load())
	}
}

// A listener that connects but cannot make the table or listen counts the
// connect as an error, and keeps trying.
func TestPGAListenerThatCannotSetUpRetries(t *testing.T) {
	fast := DefaultTimings
	fast.RetryBase = time.Millisecond
	repo, db, dsn := pgRepo(t)
	n := newNode(t, "agentrq-0", repo, dsn+" default_transaction_read_only=on", func(p *Params) { p.Timings = fast })
	n.Start()
	waitUntil(t, "two failed set-ups", func() bool { return n.m.connected(false) >= 2 })
	if n.m.connected(true) != 0 || noticeTable(t, db) {
		t.Error("a read-only connection set the listener up")
	}
}

// An account moves to another owner while a notice for it is on its way.
// The old owner applied it; the new one, whose listener is behind, receives
// it after it joined and drops it, until its own fence comes back. From then
// on, the new owner alone applies what is made for the account.
func TestPGAHandoffNeverAppliesANoticeTwice(t *testing.T) {
	gate := &heldFences{origin: "agentrq-third", held: make(chan struct{}), let: make(chan struct{})}
	pc := newPGCluster(t, func(p *Params) {
		if p.Origin == gate.origin {
			gate.Repository, p.Repository = p.Repository, gate
		}
	})
	user := monoflake.ID(testEventAccount).String()
	ownerCh := pc.owner.bus.Subscribe(0, user, user)
	thirdCh := pc.third.bus.Subscribe(0, user, user)
	late := notice("late", "agentrq-other", testEventAccount, `{"type":"late"}`)
	send(t, pc.db, late)
	if got := receive(t, ownerCh); got != "data: {\"type\":\"late\"}\n\n" {
		t.Errorf("the old owner got %q", got)
	}
	waitUntil(t, "the third to ignore it", func() bool {
		return pc.third.m.notice(entity.ClusterNoticeEvent, IgnoredNotOwner) == 1
	})

	pc.owner.owned.Release(testEventAccount)
	pc.owner.Forget(testEventAccount)
	pc.third.owned.Record(testEventAccount)
	// The new owner's listener, behind, receives the notice only now, before
	// its own fence: one connection receives in commit order, and late was
	// committed before the fence was sent. The gate holds the fence until
	// then, or under load it could come back first, an order no listener
	// sees.
	select {
	case <-gate.held:
	case <-time.After(10 * time.Second):
		t.Fatal("the new owner sent no fence")
	}
	pc.third.receive(late)
	close(gate.let)
	nothingMore(t, thirdCh)
	if got := pc.third.m.notice(entity.ClusterNoticeEvent, DroppedFenced); got != 1 {
		t.Errorf("the new owner dropped %v notices behind its fence", got)
	}
	waitUntil(t, "the new owner's fence", func() bool { return isAdmitted(pc.third, testEventAccount) })

	pc.other.bus.Publish(0, user, eventbus.Event{Type: "after"})
	if got := receive(t, thirdCh); got != "data: {\"type\":\"after\",\"payload\":null}\n\n" {
		t.Errorf("the new owner got %q", got)
	}
	nothingMore(t, ownerCh)
	nothingMore(t, thirdCh)
	if got := pc.owner.m.notice(entity.ClusterNoticeEvent, Applied); got != 1 {
		t.Errorf("the old owner applied %v", got)
	}
}

// heldFences is a repository whose Notify holds origin's fences, once one
// is held, until let is closed: a fence still on its way.
type heldFences struct {
	clusternotices.Repository
	origin    string
	held, let chan struct{}
	once      sync.Once
}

func (r *heldFences) Notify(ctx context.Context, payload string) error {
	if n := mapper.FromJSONToClusterNoticeEntity([]byte(payload)); n != nil && n.Kind == entity.ClusterNoticeFence && n.Origin == r.origin {
		r.once.Do(func() { close(r.held) })
		select {
		case <-r.let:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return r.Repository.Notify(ctx, payload)
}

func TestPGMachineRevocationReachesEveryOtherInstance(t *testing.T) {
	pc := newPGCluster(t)
	for _, action := range []entity.Action{entity.ActionMachineDisable, entity.ActionMachineRemove} {
		pc.ownerTopic.publish(entity.CRUDEvent{Action: action, UserID: testEventAccount, ResourceType: entity.ResourceMachine, ResourceID: 7})
	}
	waitUntil(t, "revocations on both non-owners", func() bool { return pc.otherApplied.Load() == 2 && pc.thirdApplied.Load() == 2 })
	if len(pc.ownerRuns.all()) != 0 {
		t.Error("the owner applied its own revocation twice")
	}
}
