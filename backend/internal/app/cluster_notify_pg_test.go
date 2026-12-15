// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"context"
	"crypto/rand"
	"fmt"
	"maps"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	mapper "github.com/agentrq/agentrq/backend/internal/mapper/api"
	"github.com/agentrq/agentrq/backend/internal/service/config"
	"github.com/agentrq/agentrq/backend/internal/service/eventbus"
	mock_repo "github.com/agentrq/agentrq/backend/internal/service/mocks/repository"
	"github.com/golang/mock/gomock"
	"github.com/jackc/pgx/v5"
	"github.com/mustafaturan/monoflake"
	"github.com/prometheus/client_golang/prometheus/testutil"
	"gorm.io/gorm"
)

// These tests run several instances on one Postgres database, which
// AGENTRQ_TEST_POSTGRES_DSN names; without it they are skipped.

// pgNotifyStore is a store on a fresh database, and the database.
func pgNotifyStore(t *testing.T) (notifyStore, *gorm.DB) {
	t.Helper()
	dsn := freshPostgres(t)
	db := openPostgres(t, dsn)
	return notifyStore{DSN: dsn, DB: gormConn{db}}, db
}

// pgCluster is three instances on one database: owner owns the account,
// events are made on other, and third owns none of it.
type pgCluster struct {
	owner, other, third    *clusterNode
	ownerBus, otherBus     *eventbus.Bus
	thirdBus               *eventbus.Bus
	db                     *gorm.DB
	ownerTopic, otherTopic *fakeTopic
	listens                *fakeListens
	allower                *fakeAllower
	// otherApplied and thirdApplied count what their consumers ran for a
	// notification.
	otherApplied, thirdApplied atomic.Int32
}

func newPGCluster(t *testing.T) *pgCluster {
	t.Helper()
	store, db := pgNotifyStore(t)
	pc := &pgCluster{db: db, ownerBus: eventbus.New(), otherBus: eventbus.New(), thirdBus: eventbus.New(), ownerTopic: &fakeTopic{}, otherTopic: &fakeTopic{}, listens: &fakeListens{}, allower: &fakeAllower{}}
	pc.owner = newNotifyNode(t, "agentrq-owner", pc.ownerBus, store)
	pc.other = newNotifyNode(t, "agentrq-other", pc.otherBus, store)
	pc.third = newNotifyNode(t, "agentrq-third", pc.thirdBus, store)

	repo := mock_repo.NewMockRepository(gomock.NewController(t))
	repo.EXPECT().SystemGetTask(gomock.Any(), testCRUDTask).Return(model.Task{ID: testCRUDTask, WorkspaceID: testCRUDWorkspace, CreatedByWorkspaceID: testCRUDDelegator}, nil).AnyTimes()
	repo.EXPECT().SystemGetMessage(gomock.Any(), testCRUDMessage).Return(model.Message{ID: testCRUDMessage, TaskID: testCRUDTask}, nil).AnyTimes()
	if err := pc.owner.homeCRUD(pc.ownerTopic, crudInMemory(repo, pc.listens, pc.allower)); err != nil {
		t.Fatal(err)
	}
	if err := pc.other.homeCRUD(pc.otherTopic, func(context.Context, entity.CRUDEvent) { pc.otherApplied.Add(1) }); err != nil {
		t.Fatal(err)
	}
	if err := pc.third.homeCRUD(&fakeTopic{}, func(context.Context, entity.CRUDEvent) { pc.thirdApplied.Add(1) }); err != nil {
		t.Fatal(err)
	}
	for _, n := range []*clusterNode{pc.owner, pc.other, pc.third} {
		n.notify.start()
	}
	for _, n := range []*clusterNode{pc.owner, pc.other, pc.third} {
		waitUntil(t, n.notify.origin+" to listen", func() bool { return testutil.ToFloat64(n.metrics.listener) == 1 })
	}
	// Joined once every instance listens, its fence is not lost.
	pc.owner.owned.Record(testEventAccount)
	fenceThrough(t, pc.owner, testEventAccount)
	return pc
}

// fenceThrough has n, which owns account, send its fence through the
// database and wait for it to come back.
func fenceThrough(t *testing.T, n *clusterNode, account int64) {
	t.Helper()
	if n.notify.admit(account) {
		t.Fatalf("%s applied notices for %d before its fence came back", n.notify.origin, account)
	}
	waitUntil(t, n.notify.origin+"'s fence", func() bool { return isAdmitted(n, account) })
}

// notify sends payload on the channel, as a worker does.
func (pc *pgCluster) notify(t *testing.T, payloads ...string) {
	t.Helper()
	for _, p := range payloads {
		if err := pc.db.Exec(notifySendSQL, notifyChannel, p).Error; err != nil {
			t.Fatal(err)
		}
	}
}

func (pc *pgCluster) rows(t *testing.T) int64 {
	t.Helper()
	var n int64
	if err := pc.db.Raw("SELECT count(*) FROM cluster_notices").Scan(&n).Error; err != nil {
		t.Fatal(err)
	}
	return n
}

// An event made on an instance that does not own the account reaches the
// owner's streams exactly once. The instance that made it drops its own
// copy, a third instance ignores it, and the owner sends nothing on.
func TestPGAnEventReachesItsOwnerExactlyOnce(t *testing.T) {
	pc := newPGCluster(t)
	user := monoflake.ID(testEventAccount).String()
	ch := pc.ownerBus.Subscribe(0, user)
	ws := pc.ownerBus.Subscribe(7, "")
	pc.otherBus.Publish(7, user, eventbus.Event{Type: "team.task.updated", Payload: map[string]string{"id": "x"}, TeamID: "t"})
	want := "data: {\"type\":\"team.task.updated\",\"payload\":{\"id\":\"x\"},\"teamId\":\"t\"}\n\n"
	if got := receive(t, ch); got != want {
		t.Errorf("the owner's account stream got %q", got)
	}
	if got := receive(t, ws); got != want {
		t.Errorf("the owner's workspace stream got %q", got)
	}
	waitUntil(t, "every instance to see it", func() bool {
		return noticeCount(pc.other, entity.ClusterNoticeEvent, notifyDroppedSelf) == 1 &&
			noticeCount(pc.third, entity.ClusterNoticeEvent, notifyIgnoredNotOwner) == 1
	})
	nothingMore(t, ch)
	if noticeCount(pc.other, entity.ClusterNoticeEvent, notifyPublished) != 1 || noticeCount(pc.owner, entity.ClusterNoticeEvent, notifyApplied) != 1 {
		t.Errorf("published %v, applied %v", noticeCount(pc.other, entity.ClusterNoticeEvent, notifyPublished), noticeCount(pc.owner, entity.ClusterNoticeEvent, notifyApplied))
	}
	for _, n := range []*clusterNode{pc.owner, pc.third} {
		if got := noticeCount(n, entity.ClusterNoticeEvent, notifyPublished); got != 0 {
			t.Errorf("%s published %v", n.notify.origin, got)
		}
	}
	if noticeCount(pc.third, entity.ClusterNoticeEvent, notifyApplied) != 0 || noticeCount(pc.other, entity.ClusterNoticeEvent, notifyApplied) != 0 {
		t.Error("an instance that does not own the account applied it")
	}
}

// An event for an account the instance owns is handled there: nothing is
// notified.
func TestPGAnOwnedAccountsEventIsNeverNotified(t *testing.T) {
	pc := newPGCluster(t)
	mine := testEventAccount + 1
	pc.other.owned.Record(mine)
	pc.otherBus.Publish(7, monoflake.ID(mine).String(), eventbus.Event{Type: "task.updated"})
	time.Sleep(300 * time.Millisecond)
	for _, n := range []*clusterNode{pc.owner, pc.other, pc.third} {
		for _, result := range []string{notifyPublished, notifyDroppedSelf, notifyIgnoredNotOwner, notifyApplied} {
			if got := noticeCount(n, entity.ClusterNoticeEvent, result); got != 0 {
				t.Errorf("%s %s = %v", n.notify.origin, result, got)
			}
		}
	}
}

// A notification sent twice is applied once.
func TestPGADuplicateIsAppliedOnce(t *testing.T) {
	pc := newPGCluster(t)
	user := monoflake.ID(testEventAccount).String()
	ch := pc.ownerBus.Subscribe(0, user)
	payload := notice(rand.Text(), "agentrq-other", testEventAccount, `{"type":"x"}`)
	pc.notify(t, payload, payload)
	receive(t, ch)
	waitUntil(t, "the copy", func() bool { return noticeCount(pc.owner, entity.ClusterNoticeEvent, notifyDroppedDuplicate) == 1 })
	nothingMore(t, ch)
	if got := noticeCount(pc.owner, entity.ClusterNoticeEvent, notifyApplied); got != 1 {
		t.Errorf("applied %v", got)
	}
}

// Postgres folds identical payloads notified in one transaction: two
// identical events, each with an id of its own, both arrive.
func TestPGIdenticalEventsInOneTransactionBothArrive(t *testing.T) {
	pc := newPGCluster(t)
	user := monoflake.ID(testEventAccount).String()
	ch := pc.ownerBus.Subscribe(0, user)
	same := notice("same", "agentrq-other", testEventAccount, `{"type":"x"}`)
	if err := pc.db.Transaction(func(tx *gorm.DB) error {
		for _, p := range []string{
			notice(rand.Text(), "agentrq-other", testEventAccount, `{"type":"x"}`),
			notice(rand.Text(), "agentrq-other", testEventAccount, `{"type":"x"}`),
			same, same,
		} {
			if err := tx.Exec(notifySendSQL, notifyChannel, p).Error; err != nil {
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
	if got := noticeCount(pc.owner, entity.ClusterNoticeEvent, notifyApplied); got != 3 {
		t.Errorf("applied %v: the ids did not keep the two apart", got)
	}
	if got := noticeCount(pc.owner, entity.ClusterNoticeEvent, notifyDroppedDuplicate); got != 0 {
		t.Errorf("the folded copy arrived: %v", got)
	}
}

// An event too large to notify inline waits in a row its owner reads and
// deletes; the instances that do not own it leave the row alone. The sweep
// deletes what nobody read in time, and sweeping again deletes nothing more.
func TestPGAnOversizeEventGoesThroughTheTableAndTheSweepRuns(t *testing.T) {
	pc := newPGCluster(t)
	user := monoflake.ID(testEventAccount).String()
	ch := pc.ownerBus.Subscribe(0, user)
	big := strings.Repeat("y", 2*notifyInlineMax)
	pc.otherBus.Publish(0, user, eventbus.Event{Type: "big", Payload: big})
	if got := receive(t, ch); got != "data: {\"type\":\"big\",\"payload\":\""+big+"\"}\n\n" {
		t.Errorf("the owner got %d bytes", len(got))
	}
	waitUntil(t, "the third to ignore it", func() bool {
		return noticeCount(pc.third, entity.ClusterNoticeEvent, notifyIgnoredNotOwner) == 1
	})
	if noticeCount(pc.other, entity.ClusterNoticeEvent, notifyOversize) != 1 || noticeCount(pc.other, entity.ClusterNoticeEvent, notifyPublished) != 1 {
		t.Errorf("oversize %v", noticeCount(pc.other, entity.ClusterNoticeEvent, notifyOversize))
	}
	if rows := pc.rows(t); rows != 0 {
		t.Errorf("%d rows left after the owner read it", rows)
	}

	// A row nobody read for longer than the sweep's age, and a fresh one.
	if err := pc.db.Exec("INSERT INTO cluster_notices (body, created_at) VALUES ('old', now() - interval '10 minutes'), ('fresh', now())").Error; err != nil {
		t.Fatal(err)
	}
	pc.other.notify.sweepOnce()
	pc.third.notify.sweepOnce()
	if rows := pc.rows(t); rows != 1 {
		t.Errorf("%d rows after the sweep, want the fresh one", rows)
	}
	swept := testutil.ToFloat64(pc.other.metrics.swepts) + testutil.ToFloat64(pc.third.metrics.swepts)
	if swept != 1 {
		t.Errorf("swept %v", swept)
	}

	// A notification naming a row that is gone is dropped.
	pc.notify(t, `{"id":"`+rand.Text()+`","origin":"agentrq-other","account":"`+testClusterAccount+`","kind":"event","row":"999999"}`)
	waitUntil(t, "the missing row", func() bool {
		return noticeCount(pc.owner, entity.ClusterNoticeEvent, notifyDroppedFailed) == 1
	})
	// A row whose body is not the notice that named it is dropped too.
	var row int64
	if err := pc.db.Raw(notifyInsertSQL, notice("another", "agentrq-other", testEventAccount, `{"type":"x"}`)).Scan(&row).Error; err != nil {
		t.Fatal(err)
	}
	pc.notify(t, string(mapper.FromClusterNoticeEntityToJSON(entity.ClusterNotice{ID: rand.Text(), Origin: "agentrq-other", Account: testEventAccount, Kind: entity.ClusterNoticeEvent, Row: row})))
	waitUntil(t, "the wrong row", func() bool {
		return noticeCount(pc.owner, entity.ClusterNoticeEvent, notifyDroppedFailed) == 2
	})
	nothingMore(t, ch)
}

// A listener whose connection is killed reconnects, and goes on applying.
func TestPGTheListenerReconnects(t *testing.T) {
	base := notifyRetryBase
	notifyRetryBase = 10 * time.Millisecond
	t.Cleanup(func() { notifyRetryBase = base })
	pc := newPGCluster(t)
	var killed int64
	if err := pc.db.Raw("SELECT count(pg_terminate_backend(pid)) FROM pg_stat_activity WHERE application_name = ?", "agentrq-listener agentrq-owner").Scan(&killed).Error; err != nil || killed != 1 {
		t.Fatalf("killed %d: %v", killed, err)
	}
	waitUntil(t, "the reconnect", func() bool {
		return testutil.ToFloat64(pc.owner.metrics.connects.WithLabelValues("ok")) == 2 && testutil.ToFloat64(pc.owner.metrics.listener) == 1
	})
	user := monoflake.ID(testEventAccount).String()
	ch := pc.ownerBus.Subscribe(0, user)
	pc.otherBus.Publish(0, user, eventbus.Event{Type: "after"})
	if got := receive(t, ch); got != "data: {\"type\":\"after\",\"payload\":null}\n\n" {
		t.Errorf("after the reconnect: %q", got)
	}
}

// A task's allow-all switched, and a message in it, on an instance that does
// not own the account: the owner's supervisor listens hear of both, and its
// allow-all answers the task, once. Nothing enters the owner's CRUD topic,
// so the consumers there (push, email, Slack, telemetry, add-ons) ran only
// where the events were made; no other instance runs the in-memory ones.
func TestPGCRUDEventsRunTheirMemoryConsumersOnceOnTheOwner(t *testing.T) {
	pc := newPGCluster(t)
	account := testEventAccount
	pc.otherTopic.publish(entity.CRUDEvent{Action: entity.ActionTaskAllowAllCommandsToggle, WorkspaceID: testCRUDWorkspace, UserID: account, ResourceType: entity.ResourceTask, ResourceID: testCRUDTask})
	pc.otherTopic.publish(entity.CRUDEvent{Action: entity.ActionMessageCreate, WorkspaceID: testCRUDWorkspace, UserID: account, ResourceType: entity.ResourceMessage, ResourceID: testCRUDMessage})
	pc.otherTopic.publish("not an event")

	waitUntil(t, "both consumers", func() bool { return len(pc.listens.all()) == 2 && pc.allower.allowed.Load() == 1 })
	waitUntil(t, "the third to ignore both", func() bool {
		return noticeCount(pc.third, entity.ClusterNoticeCRUD, notifyIgnoredNotOwner) == 2
	})
	time.Sleep(300 * time.Millisecond)
	for _, got := range pc.listens.all() {
		if got != [3]int64{testCRUDWorkspace, testCRUDTask, testCRUDDelegator} {
			t.Errorf("the listens were told %v", got)
		}
	}
	if len(pc.listens.all()) != 2 || pc.allower.allowed.Load() != 1 {
		t.Errorf("listens told %d times, allow-all %d", len(pc.listens.all()), pc.allower.allowed.Load())
	}
	if noticeCount(pc.other, entity.ClusterNoticeCRUD, notifyPublished) != 2 || noticeCount(pc.owner, entity.ClusterNoticeCRUD, notifyApplied) != 2 {
		t.Errorf("published %v, applied %v", noticeCount(pc.other, entity.ClusterNoticeCRUD, notifyPublished), noticeCount(pc.owner, entity.ClusterNoticeCRUD, notifyApplied))
	}
	if pc.ownerTopic.published.Load() != 0 || pc.otherApplied.Load() != 0 || pc.thirdApplied.Load() != 0 {
		t.Errorf("published on the owner's topic %d times; ran on other %d, third %d times", pc.ownerTopic.published.Load(), pc.otherApplied.Load(), pc.thirdApplied.Load())
	}
}

// listeners counts the notification listeners connected to db.
func listeners(t *testing.T, db *gorm.DB) int64 {
	t.Helper()
	var n int64
	if err := db.Raw("SELECT count(*) FROM pg_stat_activity WHERE datname = current_database() AND application_name LIKE 'agentrq-listener %'").Scan(&n).Error; err != nil {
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

// onPostgres runs a test app on the fresh database dsn names, with the
// blocks in overlay.
func onPostgres(t *testing.T, dsn string, overlay map[string][]byte) func(*Config) {
	return func(cfg *Config) {
		blocks := maps.Clone(overlay)
		blocks["postgres"] = []byte(`{"enabled":true,"dsn":"` + dsn + `"}`)
		svc, err := config.Overlay(cfg.ConfigSvc, blocks)
		if err != nil {
			t.Fatal(err)
		}
		db, err := openMigratedDatabase(svc)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { db.Close(context.Background()) })
		cfg.ConfigSvc, cfg.DB = svc, db
	}
}

// With cluster mode off, an app on Postgres opens no listener connection,
// makes no notice table and holds no node lease: its node is configured or
// derived, as ever.
func TestPGClusterModeOffListensToNothing(t *testing.T) {
	dsn := freshPostgres(t)
	db := openPostgres(t, dsn)
	a := newTestApp(t, onPostgres(t, dsn, map[string][]byte{}))
	if a.cluster != nil || a.bus.Forwarding() || a.lease != nil {
		t.Fatal("cluster mode off built the cluster node")
	}
	time.Sleep(300 * time.Millisecond)
	if n := listeners(t, db); n != 0 || noticeTable(t, db) || leaseTableExists(t, db) {
		t.Errorf("%d listeners, notice table %v, lease table %v", n, noticeTable(t, db), leaseTableExists(t, db))
	}
}

// In cluster mode, the app's listener connects on a connection of its own
// and makes the notice table; shutdown closes it.
func TestPGClusterModeOnListens(t *testing.T) {
	dsn := freshPostgres(t)
	db := openPostgres(t, dsn)
	a, err := New(testConfig(t, onPostgres(t, dsn, clusterReady), func(cfg *Config) {
		cfg.Idgen.Node = 7
		cfg.Network.TrustedProxies = "127.0.0.1"
		cfg.Prometheus = PrometheusConfig{Enabled: true, Token: testMetricsToken}
		cfg.Cluster = clusterBlock("127.0.0.1:0")
	}))
	if err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "the listener", func() bool { return testutil.ToFloat64(a.cluster.metrics.listener) == 1 })
	if n := listeners(t, db); n != 1 || !noticeTable(t, db) {
		t.Errorf("%d listeners, notice table %v", n, noticeTable(t, db))
	}
	if err := a.Shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "the listener to close", func() bool { return listeners(t, db) == 0 })
}

// A listener that connects but cannot make the table or listen counts the
// connect as an error, and keeps trying.
func TestPGAListenerThatCannotSetUpRetries(t *testing.T) {
	base := notifyRetryBase
	notifyRetryBase = time.Millisecond
	t.Cleanup(func() { notifyRetryBase = base })
	store, db := pgNotifyStore(t)
	store.DSN += " default_transaction_read_only=on"
	n := newNotifyNode(t, "agentrq-0", eventbus.New(), store)
	n.notify.start()
	waitUntil(t, "two failed set-ups", func() bool {
		return testutil.ToFloat64(n.metrics.connects.WithLabelValues("error")) >= 2
	})
	if testutil.ToFloat64(n.metrics.connects.WithLabelValues("ok")) != 0 || noticeTable(t, db) {
		t.Error("a read-only connection set the listener up")
	}
}

// An account moves to another owner while a notice for it is on its way.
// The old owner applied it; the new one, whose listener is behind, receives
// it after it joined and drops it, until its own fence comes back. From then
// on, the new owner alone applies what is made for the account.
func TestPGAHandoffNeverAppliesANoticeTwice(t *testing.T) {
	pc := newPGCluster(t)
	user := monoflake.ID(testEventAccount).String()
	ownerCh := pc.ownerBus.Subscribe(0, user)
	thirdCh := pc.thirdBus.Subscribe(0, user)
	late := notice("late", "agentrq-other", testEventAccount, `{"type":"late"}`)
	pc.notify(t, late)
	if got := receive(t, ownerCh); got != "data: {\"type\":\"late\"}\n\n" {
		t.Errorf("the old owner got %q", got)
	}
	waitUntil(t, "the third to ignore it", func() bool {
		return noticeCount(pc.third, entity.ClusterNoticeEvent, notifyIgnoredNotOwner) == 1
	})

	pc.owner.owned.Release(testEventAccount)
	pc.owner.notify.forget(testEventAccount)
	pc.third.owned.Record(testEventAccount)
	// The new owner's listener, behind, receives the notice only now.
	pc.third.notify.receive(late)
	nothingMore(t, thirdCh)
	if got := noticeCount(pc.third, entity.ClusterNoticeEvent, notifyDroppedFenced); got != 1 {
		t.Errorf("the new owner dropped %v notices behind its fence", got)
	}
	waitUntil(t, "the new owner's fence", func() bool { return isAdmitted(pc.third, testEventAccount) })

	pc.otherBus.Publish(0, user, eventbus.Event{Type: "after"})
	if got := receive(t, thirdCh); got != "data: {\"type\":\"after\",\"payload\":null}\n\n" {
		t.Errorf("the new owner got %q", got)
	}
	nothingMore(t, ownerCh)
	nothingMore(t, thirdCh)
	if got := noticeCount(pc.owner, entity.ClusterNoticeEvent, notifyApplied); got != 1 {
		t.Errorf("the old owner applied %v", got)
	}
}

// blackHole forwards TCP connections to target until frozen; frozen, it
// drops what either side sends, as a network that lost the path silently
// does, and holds every connection open.
type blackHole struct {
	ln     net.Listener
	frozen atomic.Bool
	mu     sync.Mutex
	conns  []net.Conn
}

func newBlackHole(t *testing.T, target string) *blackHole {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	b := &blackHole{ln: ln}
	t.Cleanup(func() {
		_ = ln.Close()
		b.mu.Lock()
		defer b.mu.Unlock()
		for _, c := range b.conns {
			_ = c.Close()
		}
	})
	go func() {
		for {
			in, err := ln.Accept()
			if err != nil {
				return
			}
			out, err := net.Dial("tcp", target)
			if err != nil {
				_ = in.Close()
				continue
			}
			b.mu.Lock()
			b.conns = append(b.conns, in, out)
			b.mu.Unlock()
			go b.pipe(in, out)
			go b.pipe(out, in)
		}
	}()
	return b
}

func (b *blackHole) pipe(from, to net.Conn) {
	buf := make([]byte, 32*1024)
	for {
		n, err := from.Read(buf)
		if err != nil {
			return
		}
		if !b.frozen.Load() {
			if _, err := to.Write(buf[:n]); err != nil {
				return
			}
		}
	}
}

// A listener whose connection went silent, sending no error, notices it
// within its idle check and a ping, reconnects once the path is back, and
// its owner applies notices again.
func TestPGAListenerOnASilentConnectionReconnects(t *testing.T) {
	retry, idle, call := notifyRetryBase, notifyIdleCheck, notifyCallTimeout
	notifyRetryBase, notifyIdleCheck, notifyCallTimeout = 10*time.Millisecond, 100*time.Millisecond, 500*time.Millisecond
	t.Cleanup(func() { notifyRetryBase, notifyIdleCheck, notifyCallTimeout = retry, idle, call })
	store, _ := pgNotifyStore(t)
	cfg, err := pgx.ParseConfig(store.DSN)
	if err != nil {
		t.Fatal(err)
	}
	hole := newBlackHole(t, net.JoinHostPort(cfg.Host, fmt.Sprint(cfg.Port)))
	proxied := store
	proxied.DSN += " host=127.0.0.1 port=" + fmt.Sprint(hole.ln.Addr().(*net.TCPAddr).Port)
	ownerBus, otherBus := eventbus.New(), eventbus.New()
	owner := newNotifyNode(t, "agentrq-owner", ownerBus, proxied)
	other := newNotifyNode(t, "agentrq-other", otherBus, store)
	owner.notify.start()
	other.notify.start()
	for _, n := range []*clusterNode{owner, other} {
		waitUntil(t, n.notify.origin+" to listen", func() bool { return testutil.ToFloat64(n.metrics.listener) == 1 })
	}
	owner.owned.Record(testEventAccount)
	waitUntil(t, "the owner's fence", func() bool { return isAdmitted(owner, testEventAccount) })

	hole.frozen.Store(true)
	waitUntil(t, "the silent connection to be dropped", func() bool {
		return testutil.ToFloat64(owner.metrics.listener) == 0 && testutil.ToFloat64(owner.metrics.connects.WithLabelValues("error")) >= 1
	})
	hole.frozen.Store(false)
	waitUntil(t, "the reconnect", func() bool { return testutil.ToFloat64(owner.metrics.listener) == 1 })

	user := monoflake.ID(testEventAccount).String()
	ch := ownerBus.Subscribe(0, user)
	otherBus.Publish(0, user, eventbus.Event{Type: "after"})
	if got := receive(t, ch); got != "data: {\"type\":\"after\",\"payload\":null}\n\n" {
		t.Errorf("after the reconnect: %q", got)
	}
}
