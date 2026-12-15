// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package clusternotify

import (
	"context"
	"fmt"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/internal/controller/ownedaccounts"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	mapper "github.com/agentrq/agentrq/backend/internal/mapper/api"
	"github.com/agentrq/agentrq/backend/internal/repository/clusternotices"
	"github.com/agentrq/agentrq/backend/internal/service/eventbus"
	"github.com/agentrq/agentrq/backend/internal/service/pubsub"
	"github.com/glebarez/sqlite"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

const testEventAccount = int64(482467435371298817)

// testUnreachableDSN names a Postgres nobody listens on: a notifier built on
// it keeps trying to connect its listener, and hears nothing.
const testUnreachableDSN = "host=127.0.0.1 port=1 user=agentrq dbname=agentrq sslmode=disable connect_timeout=1"

const (
	testCRUDWorkspace = int64(31)
	testCRUDTask      = int64(41)
	testCRUDMessage   = int64(51)
)

const errNotFound err = "pubsub not found"

// fakeMetrics counts what the notifier counts.
type fakeMetrics struct {
	mu        sync.Mutex
	notices   map[[2]string]float64
	swept     int64
	claims    int
	connects  map[bool]int
	listening bool
}

func newFakeMetrics() *fakeMetrics {
	return &fakeMetrics{notices: map[[2]string]float64{}, connects: map[bool]int{}}
}

func (m *fakeMetrics) Notice(kind, result string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.notices[[2]string{kind, result}]++
}

func (m *fakeMetrics) Swept(rows int64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.swept += rows
}

func (m *fakeMetrics) ClaimedAway() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.claims++
}

func (m *fakeMetrics) ListenerConnect(ok bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.connects[ok]++
}

func (m *fakeMetrics) Listening(on bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.listening = on
}

func (m *fakeMetrics) notice(kind, result string) float64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.notices[[2]string{kind, result}]
}

func (m *fakeMetrics) sweptRows() int64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.swept
}

func (m *fakeMetrics) claimsAway() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.claims
}

func (m *fakeMetrics) connected(ok bool) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.connects[ok]
}

func (m *fakeMetrics) isListening() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.listening
}

// node is one instance's notifier, with its owned set, metrics and bus, as
// the cluster node wires them: the owned set's onJoin is Join, and the bus
// forwards to the notifier and is what it delivers to.
type node struct {
	*controller
	owned ownedaccounts.Controller
	m     *fakeMetrics
	bus   *eventbus.Bus
}

// newNode is the notifier named origin on repo and dsn, with p's changes;
// it is stopped when the test ends, started or not.
func newNode(t *testing.T, origin string, repo clusternotices.Repository, dsn string, change ...func(*Params)) *node {
	t.Helper()
	n := &node{m: newFakeMetrics(), bus: eventbus.New()}
	n.owned = ownedaccounts.New(func(account int64) { n.Join(account) })
	p := Params{Origin: origin, Owned: n.owned, Metrics: n.m, Repository: repo, DSN: dsn, Deliver: n.bus.Deliver}
	for _, f := range change {
		f(&p)
	}
	n.controller = New(p).(*controller)
	n.bus.Forward(n.controller)
	t.Cleanup(n.Stop)
	return n
}

// sqliteRepo is a repository on a database that is no Postgres: every
// statement fails.
func sqliteRepo(t *testing.T) clusternotices.Repository {
	t.Helper()
	return clusternotices.New(gormConn{openDB(t, sqlite.Open("file::memory:"))})
}

// gormConn is a DBConn on one *gorm.DB.
type gormConn struct{ db *gorm.DB }

func (c gormConn) Conn(context.Context) *gorm.DB { return c.db }
func (c gormConn) Close(context.Context)         {}

func openDB(t *testing.T, dialector gorm.Dialector) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(dialector, &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if sqlDB, err := db.DB(); err == nil {
			_ = sqlDB.Close()
		}
	})
	return db
}

// freshPostgres is a new empty database on AGENTRQ_TEST_POSTGRES_DSN's
// server, dropped when the test ends, and its DSN; or a skip.
func freshPostgres(t *testing.T) (*gorm.DB, string) {
	t.Helper()
	server := os.Getenv("AGENTRQ_TEST_POSTGRES_DSN")
	if server == "" {
		t.Skip("AGENTRQ_TEST_POSTGRES_DSN is not set")
	}
	admin := openDB(t, postgres.Open(server))
	name := fmt.Sprintf("cluster_notify_%d", time.Now().UnixNano())
	if err := admin.Exec("CREATE DATABASE " + name).Error; err != nil {
		t.Fatalf("create database: %v", err)
	}
	t.Cleanup(func() { admin.Exec("DROP DATABASE IF EXISTS " + name + " WITH (FORCE)") })
	dsn := server + " dbname=" + name
	return openDB(t, postgres.Open(dsn)), dsn
}

// admitNow admits account on n as a fence that came back would, and drops
// the fences n's queues hold: its workers must not have started.
func admitNow(n *node, account int64) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.admitted[account] = struct{}{}
	delete(n.fencing, account)
	for _, q := range n.queues {
		for len(q) > 0 {
			<-q
		}
	}
}

// isAdmitted is whether n applies notices for account.
func isAdmitted(n *node, account int64) bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	_, ok := n.admitted[account]
	return ok
}

// queued is how many notifications wait in all of n's queues.
func queued(n *node) int {
	total := 0
	for _, q := range n.queues {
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

// fenceNotice is the fence origin sends itself for account.
func fenceNotice(id, origin string, account int64) string {
	return string(mapper.FromClusterNoticeEntityToJSON(entity.ClusterNotice{ID: id, Origin: origin, Account: account, Kind: entity.ClusterNoticeFence}))
}

// fakeTopic is the CRUD topic: one subscriber at a time, and a count of
// everything published to it.
type fakeTopic struct {
	pubsub.Service
	fail      bool
	mu        sync.Mutex
	events    chan any
	published atomic.Int32
}

func (f *fakeTopic) Subscribe(_ context.Context, req pubsub.SubscribeRequest) (*pubsub.SubscribeResponse, error) {
	if f.fail || req.PubSubID != entity.PubSubTopicCRUD {
		return nil, errNotFound
	}
	f.events = make(chan any)
	return &pubsub.SubscribeResponse{ID: 1, Events: f.events}, nil
}

func (f *fakeTopic) Unsubscribe(context.Context, pubsub.UnsubscribeRequest) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.events != nil {
		close(f.events)
		f.events = nil
	}
	return nil
}

// publish hands ev to the subscriber, as the topic does.
func (f *fakeTopic) publish(ev any) {
	f.published.Add(1)
	f.events <- ev
}
