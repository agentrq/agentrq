// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/handler/api/middleware/clientip"
	"github.com/agentrq/agentrq/backend/internal/handler/internalapi"
	"github.com/agentrq/agentrq/backend/internal/service/clusterauth"
	"github.com/agentrq/agentrq/backend/internal/service/clusterclient"
	"github.com/agentrq/agentrq/backend/internal/service/eventbus"
	mock_repo "github.com/agentrq/agentrq/backend/internal/service/mocks/repository"
	"github.com/agentrq/agentrq/backend/internal/service/pubsub"
	"github.com/golang/mock/gomock"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"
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

// crudCluster is two instances behind a stand-in for the cluster proxy,
// which routes the account to "owner". Events are made on "other".
type crudCluster struct {
	owner, other           *clusterNode
	ownerTopic, otherTopic *fakeTopic
	listens                *fakeListens
	allower                *fakeAllower
	// otherApplied counts what other's consumers ran for a forwarded event.
	otherApplied atomic.Int32
	routed       atomic.Int32
}

func newCRUDCluster(t *testing.T) *crudCluster {
	t.Helper()
	cc := &crudCluster{ownerTopic: &fakeTopic{}, otherTopic: &fakeTopic{}, listens: &fakeListens{}, allower: &fakeAllower{}}
	clients, _ := clientip.New("127.0.0.1", "")

	ownerBlock := clusterBlock("127.0.0.1:0")
	ownerBlock.InstanceID = "agentrq-owner"
	var err error
	if cc.owner, err = newClusterNode(ownerBlock, clients, clusterHeld{}, newClusterMetrics(prometheus.NewRegistry()), nil, eventbus.New()); err != nil {
		t.Fatal(err)
	}
	repo := mock_repo.NewMockRepository(gomock.NewController(t))
	repo.EXPECT().SystemGetTask(gomock.Any(), testCRUDTask).Return(model.Task{ID: testCRUDTask, WorkspaceID: testCRUDWorkspace, CreatedByWorkspaceID: testCRUDDelegator}, nil).AnyTimes()
	repo.EXPECT().SystemGetMessage(gomock.Any(), testCRUDMessage).Return(model.Message{ID: testCRUDMessage, TaskID: testCRUDTask}, nil).AnyTimes()
	if err := cc.owner.homeCRUD(cc.ownerTopic, crudInMemory(repo, cc.listens, cc.allower)); err != nil {
		t.Fatal(err)
	}

	// The proxy verifies the instance's call, then re-signs it to the
	// owner's internal listener and passes the answer back.
	verifier := clusterauth.New(clusterauth.Params{Secret: testClusterSecret, From: "proxy:rp-0"})
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if err := verifier.Verify(r.Context(), r.Method, r.RequestURI, r.Header, body); err != nil || r.URL.Path != clusterclient.RoutePath {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		cc.routed.Add(1)
		path := r.URL.Query().Get(clusterclient.PathParam)
		req := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(body))
		req.Header = verifier.Sign(context.Background(), http.MethodPost, path, r.Header.Get(clusterauth.HeaderAccount), body)
		res, err := cc.owner.internal.Test(req)
		if err != nil {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		w.WriteHeader(res.StatusCode)
	}))
	t.Cleanup(proxy.Close)

	otherBlock := clusterBlock("127.0.0.1:0")
	otherBlock.InstanceID = "agentrq-other"
	otherBlock.ProxyURL = proxy.URL
	if cc.other, err = newClusterNode(otherBlock, clients, clusterHeld{}, newClusterMetrics(prometheus.NewRegistry()), nil, eventbus.New()); err != nil {
		t.Fatal(err)
	}
	if err := cc.other.homeCRUD(cc.otherTopic, func(context.Context, entity.CRUDEvent) { cc.otherApplied.Add(1) }); err != nil {
		t.Fatal(err)
	}
	cc.owner.crud.start()
	cc.other.crud.start()
	t.Cleanup(func() {
		cc.other.crud.stop()
		cc.owner.crud.stop()
		_ = cc.owner.listener.Close()
		_ = cc.other.listener.Close()
	})
	return cc
}

func crudCount(n *clusterNode, result string) float64 {
	return testutil.ToFloat64(n.metrics.crudEvents.WithLabelValues(result))
}

func testCRUDAccount() int64 {
	account, _ := strconv.ParseInt(testClusterAccount, 10, 64)
	return account
}

// A task's allow-all switched, and a message in it, on an instance that
// does not own the account: the owner's supervisor listens hear of both
// and its allow-all answers the task. Nothing enters the owner's topic, so
// no other consumer runs twice and nothing is forwarded again; other runs
// nothing forwarded.
func TestACRUDEventOnANonOwnerRunsItsMemoryConsumersOnTheOwner(t *testing.T) {
	cc := newCRUDCluster(t)
	account := testCRUDAccount()
	cc.otherTopic.publish(entity.CRUDEvent{Action: entity.ActionTaskAllowAllCommandsToggle, WorkspaceID: testCRUDWorkspace, UserID: account, ResourceType: entity.ResourceTask, ResourceID: testCRUDTask})
	cc.otherTopic.publish(entity.CRUDEvent{Action: entity.ActionMessageCreate, WorkspaceID: testCRUDWorkspace, UserID: account, ResourceType: entity.ResourceMessage, ResourceID: testCRUDMessage})
	// Neither a workspace event, nor one for no account, nor anything else
	// on the topic, reaches those consumers: none is forwarded.
	cc.otherTopic.publish(entity.CRUDEvent{Action: entity.ActionWorkspaceUpdate, WorkspaceID: testCRUDWorkspace, UserID: account, ResourceType: entity.ResourceWorkspace, ResourceID: testCRUDWorkspace})
	cc.otherTopic.publish(entity.CRUDEvent{Action: entity.ActionTaskCreate, ResourceType: entity.ResourceTask, ResourceID: testCRUDTask})
	cc.otherTopic.publish("not an event")

	waitUntil(t, "both consumers", func() bool { return len(cc.listens.all()) == 2 && cc.allower.allowed.Load() == 1 })
	for _, got := range cc.listens.all() {
		if got != [3]int64{testCRUDWorkspace, testCRUDTask, testCRUDDelegator} {
			t.Errorf("the listens were told %v", got)
		}
	}
	if cc.routed.Load() != 2 || crudCount(cc.other, crudForwarded) != 2 || crudCount(cc.owner, crudApplied) != 2 {
		t.Errorf("routed %d, forwarded %v, applied %v", cc.routed.Load(), crudCount(cc.other, crudForwarded), crudCount(cc.owner, crudApplied))
	}
	if cc.ownerTopic.published.Load() != 0 || crudCount(cc.owner, crudForwarded)+crudCount(cc.owner, crudDroppedFailed) != 0 || cc.otherApplied.Load() != 0 {
		t.Errorf("a forwarded event was published %d times on the owner, or ran on other %d times", cc.ownerTopic.published.Load(), cc.otherApplied.Load())
	}
}

// An owned account's events ran their consumers here: none is forwarded.
func TestAnOwnedAccountsCRUDEventIsNotForwarded(t *testing.T) {
	cc := newCRUDCluster(t)
	cc.other.owned.Record(testCRUDAccount())
	cc.otherTopic.publish(entity.CRUDEvent{Action: entity.ActionTaskAllowAllCommandsToggle, WorkspaceID: testCRUDWorkspace, UserID: testCRUDAccount(), ResourceType: entity.ResourceTask, ResourceID: testCRUDTask})
	time.Sleep(50 * time.Millisecond)
	if queued := len(cc.other.crud.queues[eventQueue(testCRUDAccount())]); queued != 0 || cc.routed.Load() != 0 || crudCount(cc.other, crudForwarded) != 0 {
		t.Errorf("queued %d, routed %d", queued, cc.routed.Load())
	}
}

// A copy made by this instance, routed back here, already ran here: it is
// dropped and counted.
func TestACRUDEventsCopyToItselfIsDropped(t *testing.T) {
	cc := newCRUDCluster(t)
	body := []byte(`{"account":"` + testClusterAccount + `","origin":"agentrq-owner","action":23,"workspaceId":"31","resourceType":3,"resourceId":"41"}`)
	signer := clusterauth.New(clusterauth.Params{Secret: testClusterSecret, From: "proxy:rp-0"})
	req := httptest.NewRequest(http.MethodPost, internalapi.CRUDPath, bytes.NewReader(body))
	req.Header = signer.Sign(context.Background(), http.MethodPost, internalapi.CRUDPath, testClusterAccount, body)
	res, err := cc.owner.internal.Test(req)
	if err != nil {
		t.Fatal(err)
	}
	if res.StatusCode != http.StatusNoContent || crudCount(cc.owner, crudDroppedSelf) != 1 || crudCount(cc.owner, crudApplied) != 0 {
		t.Errorf("%d, dropped %v", res.StatusCode, crudCount(cc.owner, crudDroppedSelf))
	}
	time.Sleep(50 * time.Millisecond)
	if len(cc.listens.all()) != 0 || cc.allower.allowed.Load() != 0 {
		t.Error("a copy to itself ran the consumers")
	}
}

// An unsigned or badly signed call is refused before the route, and runs
// nothing.
func TestAnUnsignedCRUDCallIsRefused(t *testing.T) {
	cc := newCRUDCluster(t)
	body := []byte(`{"account":"` + testClusterAccount + `","origin":"agentrq-other","action":23,"resourceType":3,"resourceId":"41"}`)
	signer := clusterauth.New(clusterauth.Params{Secret: "another-cluster-secret-0123456789abcdef", From: "proxy:rp-0"})
	for name, header := range map[string]http.Header{
		"unsigned":      {clusterauth.HeaderProtocol: {clusterauth.Protocol}},
		"badly signed":  signer.Sign(context.Background(), http.MethodPost, internalapi.CRUDPath, testClusterAccount, body),
		"no protocol 1": {clusterauth.HeaderProtocol: {"2"}},
	} {
		req := httptest.NewRequest(http.MethodPost, internalapi.CRUDPath, bytes.NewReader(body))
		req.Header = header
		res, err := cc.owner.internal.Test(req)
		if err != nil {
			t.Fatal(err)
		}
		want := http.StatusUnauthorized
		if name == "no protocol 1" {
			want = http.StatusBadRequest
		}
		if res.StatusCode != want {
			t.Errorf("%s = %d", name, res.StatusCode)
		}
	}
	if crudCount(cc.owner, crudApplied) != 0 || len(cc.listens.all()) != 0 {
		t.Error("a refused call ran the consumers")
	}
}

// A full queue never holds up the topic: the event over is dropped and
// counted. A call the proxy fails is counted as dropped too, and never
// retried.
func TestCRUDForwardingNeverBlocks(t *testing.T) {
	n, err := newClusterNode(clusterBlock("127.0.0.1:0"), testClients(t), clusterHeld{}, newClusterMetrics(prometheus.NewRegistry()), nil, eventbus.New())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = n.listener.Close() })
	topic := &fakeTopic{}
	if err := n.homeCRUD(topic, nil); err != nil {
		t.Fatal(err)
	}
	p := &relay{t: t}
	n.crud.proxy = p
	ev := entity.CRUDEvent{Action: entity.ActionTaskUpdate, UserID: testCRUDAccount(), ResourceType: entity.ResourceTask, ResourceID: testCRUDTask}
	done := make(chan struct{})
	go func() {
		for range eventQueueSize + 3 {
			n.crud.offer(ev)
		}
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("offer blocked on a full queue")
	}
	queue := n.crud.queues[eventQueue(testCRUDAccount())]
	if got := crudCount(n, crudDroppedOverflow); got != 3 || len(queue) != eventQueueSize {
		t.Errorf("dropped on overflow %v, queued %d", got, len(queue))
	}
	n.crud.start()
	t.Cleanup(n.crud.stop)
	waitUntil(t, "the queue to drain", func() bool { return crudCount(n, crudDroppedFailed) == eventQueueSize })
	if p.calls.Load() != eventQueueSize || !p.bounded.Load() {
		t.Errorf("%d calls for %d events, bounded %v", p.calls.Load(), eventQueueSize, p.bounded.Load())
	}
}

// hangsFor is a proxy whose calls for one account hang until their
// deadline; every other call succeeds and is counted.
type hangsFor struct {
	clusterclient.Service
	account string
	sent    atomic.Int32
}

func (h *hangsFor) Route(ctx context.Context, req clusterclient.Request) (*clusterclient.Response, error) {
	if req.Account == h.account {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	h.sent.Add(1)
	return &clusterclient.Response{Status: http.StatusNoContent}, nil
}

// An owner that hangs holds up only the accounts sharing its worker: an
// account on another worker is still forwarded.
func TestAHungOwnerHoldsUpNoOtherWorker(t *testing.T) {
	n, err := newClusterNode(clusterBlock("127.0.0.1:0"), testClients(t), clusterHeld{}, newClusterMetrics(prometheus.NewRegistry()), nil, eventbus.New())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = n.listener.Close() })
	if err := n.homeCRUD(&fakeTopic{}, nil); err != nil {
		t.Fatal(err)
	}
	hung := testCRUDAccount()
	other := hung + 1
	for eventQueue(other) == eventQueue(hung) {
		other++
	}
	p := &hangsFor{account: strconv.FormatInt(hung, 10)}
	n.crud.proxy = p
	n.crud.start()
	t.Cleanup(n.crud.stop)
	for _, account := range []int64{hung, hung, other} {
		n.crud.offer(entity.CRUDEvent{Action: entity.ActionTaskUpdate, UserID: account, ResourceType: entity.ResourceTask, ResourceID: testCRUDTask})
	}
	waitUntil(t, "the other account's event", func() bool { return p.sent.Load() == 1 })
	if crudCount(n, crudDroppedFailed) != 0 {
		t.Errorf("a hung call ended within %v", eventCallTimeout)
	}
}

// A CRUD topic that cannot be read stops the start.
func TestACRUDTopicItCannotReadStopsTheStart(t *testing.T) {
	n, err := newClusterNode(clusterBlock("127.0.0.1:0"), testClients(t), clusterHeld{}, newClusterMetrics(nil), nil, eventbus.New())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = n.listener.Close() })
	if err := n.homeCRUD(&fakeTopic{fail: true}, nil); err == nil || n.crud != nil {
		t.Errorf("err %v, forwarder %v", err, n.crud)
	}
	// Without prometheus, the counts are not kept and nothing fails.
	n.metrics.crudEvent(crudForwarded)
}

// In a cluster-mode app, a CRUD event made for an account owned elsewhere
// goes to the proxy; one forwarded here runs the real consumers and answers
// 204.
func TestClusterModeForwardsAndAppliesCRUDEvents(t *testing.T) {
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
	// The proxy URL leads nowhere: the call fails, and is counted.
	waitUntil(t, "the forward", func() bool { return crudCount(a.cluster, crudDroppedFailed) == 1 })

	body := []byte(`{"account":"` + testClusterAccount + `","origin":"agentrq-1","action":23,"workspaceId":"31","resourceType":3,"resourceId":"41"}`)
	signer := clusterauth.New(clusterauth.Params{Secret: testClusterSecret, From: "proxy:rp-0"})
	req := httptest.NewRequest(http.MethodPost, internalapi.CRUDPath, bytes.NewReader(body))
	req.Header = signer.Sign(context.Background(), http.MethodPost, internalapi.CRUDPath, testClusterAccount, body)
	res, err := a.cluster.internal.Test(req)
	if err != nil {
		t.Fatal(err)
	}
	if res.StatusCode != http.StatusNoContent || crudCount(a.cluster, crudApplied) != 1 {
		t.Errorf("%d, applied %v", res.StatusCode, crudCount(a.cluster, crudApplied))
	}
}

func testClients(t *testing.T) *clientip.Resolver {
	t.Helper()
	clients, err := clientip.New("", "")
	if err != nil {
		t.Fatal(err)
	}
	return clients
}
