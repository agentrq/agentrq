// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"context"
	"errors"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/handler/api/middleware/clientip"
	"github.com/agentrq/agentrq/backend/internal/service/eventbus"
	"github.com/agentrq/agentrq/backend/internal/service/pubsub"
)

const (
	testCRUDWorkspace = int64(31)
	testCRUDTask      = int64(41)
	testCRUDMessage   = int64(51)
	testCRUDDelegator = int64(61)
)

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
		return nil, errors.New("pubsub not found")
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

// fakeListens is the supervisor's listens, always on.
type fakeListens struct {
	mu      sync.Mutex
	changed [][3]int64
}

func (l *fakeListens) Listening() bool { return true }

func (l *fakeListens) TaskChanged(workspaceID, taskID, delegatedBy int64) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.changed = append(l.changed, [3]int64{workspaceID, taskID, delegatedBy})
}

func (l *fakeListens) all() [][3]int64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([][3]int64(nil), l.changed...)
}

// fakeAllower is the MCP manager's allow-all.
type fakeAllower struct{ allowed atomic.Int32 }

func (a *fakeAllower) AllowOutstandingRequests(_ context.Context, workspaceID, taskID int64) int {
	if workspaceID == testCRUDWorkspace && taskID == testCRUDTask {
		a.allowed.Add(1)
	}
	return 1
}

func testCRUDAccount() int64 {
	account, _ := strconv.ParseInt(testClusterAccount, 10, 64)
	return account
}

// A CRUD topic that cannot be read stops the start.
func TestACRUDTopicItCannotReadStopsTheStart(t *testing.T) {
	n := newNotifyNode(t, "agentrq-0", eventbus.New(), unreachableStore)
	if err := n.homeCRUD(&fakeTopic{fail: true}, nil); err == nil || n.notify.sub != nil {
		t.Errorf("err %v, subscription %v", err, n.notify.sub)
	}
}

// In a cluster-mode app, a CRUD event made for an account owned elsewhere
// reaches the notifier from the topic; on a database that is no Postgres it
// cannot be sent, and is counted.
func TestClusterModeSendsCRUDEventsFromTheTopic(t *testing.T) {
	a, err := New(testConfig(t, clusterOn(t, "127.0.0.1:0")))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = a.Shutdown(context.Background()) })
	if _, err := a.pubsub.Publish(context.Background(), pubsub.PublishRequest{PubSubID: entity.PubSubTopicCRUD, Event: entity.CRUDEvent{
		Action: entity.ActionTaskUpdate, WorkspaceID: testCRUDWorkspace, UserID: testCRUDAccount(), ResourceType: entity.ResourceTask, ResourceID: testCRUDTask,
	}}); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "the notification", func() bool {
		return noticeCount(a.cluster, entity.ClusterNoticeCRUD, notifyDroppedFailed) == 1
	})
}

func testClients(t *testing.T) *clientip.Resolver {
	t.Helper()
	clients, err := clientip.New("", "")
	if err != nil {
		t.Fatal(err)
	}
	return clients
}
