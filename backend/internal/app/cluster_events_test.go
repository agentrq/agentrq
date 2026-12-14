// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/internal/handler/api/middleware/clientip"
	"github.com/agentrq/agentrq/backend/internal/handler/internalapi"
	"github.com/agentrq/agentrq/backend/internal/service/clusterauth"
	"github.com/agentrq/agentrq/backend/internal/service/clusterclient"
	"github.com/agentrq/agentrq/backend/internal/service/eventbus"
	"github.com/agentrq/agentrq/backend/internal/service/idgen"
	"github.com/mustafaturan/monoflake"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"
)

const testEventAccount = int64(482467435371298817)

// relay stands in for the cluster proxy: it hands each call to the owner's
// internal app, re-signed as the proxy signs it. With no owner, it fails.
type relay struct {
	t     *testing.T
	to    *clusterNode
	calls atomic.Int32
	block bool
	// bounded is whether every call had a deadline within eventCallTimeout.
	bounded atomic.Bool
}

// Get is never called from event forwarding.
func (r *relay) Get(context.Context, string) (*clusterclient.Response, error) {
	panic("events are routed, never a Get")
}

func (r *relay) Route(ctx context.Context, req clusterclient.Request) (*clusterclient.Response, error) {
	deadline, ok := ctx.Deadline()
	r.bounded.Store(ok && time.Until(deadline) <= eventCallTimeout && (r.calls.Load() == 0 || r.bounded.Load()))
	r.calls.Add(1)
	if r.block {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	if r.to == nil {
		return nil, errors.New("no owner")
	}
	if req.Path != internalapi.DeliverPath {
		r.t.Errorf("routed to %s", req.Path)
	}
	signer := clusterauth.New(clusterauth.Params{Secret: testClusterSecret, From: "proxy:rp-0"})
	hr := httptest.NewRequest(http.MethodPost, req.Path, bytes.NewReader(req.Body))
	hr.Header = signer.Sign(ctx, http.MethodPost, req.Path, req.Account, req.Body)
	res, err := r.to.internal.Test(hr)
	if err != nil {
		return nil, err
	}
	if res.StatusCode != http.StatusNoContent {
		return nil, &clusterclient.StatusError{Status: res.StatusCode}
	}
	return &clusterclient.Response{Status: res.StatusCode}, nil
}

// newEventNode is a cluster node on bus, its proxy p, its metrics in a
// registry of its own; its workers run until the test ends.
func newEventNode(t *testing.T, bus *eventbus.Bus, p clusterclient.Service, start bool) *clusterNode {
	t.Helper()
	clients, _ := clientip.New("", "")
	n, err := newClusterNode(clusterBlock("127.0.0.1:0"), clients, clusterHeld{}, newClusterMetrics(prometheus.NewRegistry()), nil, bus)
	if err != nil {
		t.Fatal(err)
	}
	n.events.proxy = p
	if start {
		n.events.start()
	}
	t.Cleanup(func() {
		n.events.stop()
		_ = n.listener.Close()
	})
	return n
}

// queued is how many events wait in all of n's queues.
func queued(n *clusterNode) int {
	total := 0
	for _, q := range n.events.queues {
		total += len(q)
	}
	return total
}

func eventCount(n *clusterNode, result string) float64 {
	return testutil.ToFloat64(n.events.metrics.events.WithLabelValues(result))
}

func waitUntil(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); !ok(); {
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
	case <-time.After(5 * time.Second):
		t.Fatal("no event arrived")
		return ""
	}
}

// An event for an account owned elsewhere goes once through the proxy and
// reaches the owner's subscribers, its workspace's too. The owner, with no
// subscriber of its own, never sends it on again.
func TestAnEventIsForwardedOnceAndNeverAgain(t *testing.T) {
	busA, busB := eventbus.New(), eventbus.New()
	nowhere := &relay{t: t}
	b := newEventNode(t, busB, nowhere, true)
	toB := &relay{t: t, to: b}
	a := newEventNode(t, busA, toB, true)

	user := monoflake.ID(testEventAccount).String()
	ch := busB.Subscribe(0, user)
	ws := busB.Subscribe(7, "")
	busA.Publish(7, user, eventbus.Event{Type: "team.task.updated", Payload: map[string]string{"id": "x"}, TeamID: "t"})
	want := "data: {\"type\":\"team.task.updated\",\"payload\":{\"id\":\"x\"},\"teamId\":\"t\"}\n\n"
	if got := receive(t, ch); got != want {
		t.Errorf("the owner's account stream got %q", got)
	}
	if got := receive(t, ws); got != want {
		t.Errorf("the owner's workspace stream got %q", got)
	}
	busB.Unsubscribe(0, user, ch)
	busB.Unsubscribe(7, "", ws)

	// Delivered where no page is open, it still goes nowhere else.
	busA.Publish(0, user, eventbus.Event{Type: "named.event"})
	waitUntil(t, "two deliveries", func() bool { return eventCount(b, eventDelivered) == 2 })
	if toB.calls.Load() != 2 || eventCount(a, eventForwarded) != 2 {
		t.Errorf("forwarded %d calls, counted %v", toB.calls.Load(), eventCount(a, eventForwarded))
	}
	if nowhere.calls.Load() != 0 || eventCount(b, eventForwarded) != 0 {
		t.Errorf("the owner forwarded a delivered event %d times", nowhere.calls.Load())
	}
}

// An owned account with no page open here has none anywhere: its event is
// dropped as before, and neither forwarded nor counted. Nor is an event for
// a user that is no account id.
func TestAnOwnedAccountsEventIsNotForwarded(t *testing.T) {
	bus := eventbus.New()
	p := &relay{t: t}
	n := newEventNode(t, bus, p, false)
	n.owned.Record(testEventAccount)
	bus.Publish(7, monoflake.ID(testEventAccount).String(), eventbus.Event{Type: "task.updated"})
	bus.Publish(7, "!", eventbus.Event{Type: "task.updated"})
	if queued(n) != 0 || p.calls.Load() != 0 || eventCount(n, eventForwarded) != 0 {
		t.Errorf("queued %d, routed %d", queued(n), p.calls.Load())
	}
}

// A full queue never holds up publish: the event over is dropped and
// counted. A call the proxy fails is counted as dropped too, and never
// retried. One account fills only its own queue.
func TestForwardingNeverBlocksPublish(t *testing.T) {
	bus := eventbus.New()
	n := newEventNode(t, bus, &relay{t: t}, false)
	user := monoflake.ID(testEventAccount).String()
	done := make(chan struct{})
	go func() {
		for range eventQueueSize + 3 {
			bus.Publish(0, user, eventbus.Event{Type: "x"})
		}
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("publish blocked on a full queue")
	}
	if got := eventCount(n, eventDroppedOverflow); got != 3 {
		t.Errorf("dropped on overflow %v", got)
	}
	if queued(n) != eventQueueSize {
		t.Errorf("queued %d: one account filled more than its queue", queued(n))
	}
	p := n.events.proxy.(*relay)
	n.events.start()
	waitUntil(t, "the queue to drain", func() bool { return eventCount(n, eventDroppedFailed) == eventQueueSize })
	if p.calls.Load() != eventQueueSize {
		t.Errorf("%d calls for %d events: a failure was retried", p.calls.Load(), eventQueueSize)
	}
}

// An account's events reach its owner in the order they were published,
// while other accounts' go out alongside.
func TestAnAccountsEventsKeepTheirOrder(t *testing.T) {
	busA, busB := eventbus.New(), eventbus.New()
	b := newEventNode(t, busB, &relay{t: t}, true)
	a := newEventNode(t, busA, &relay{t: t, to: b}, true)
	user := monoflake.ID(testEventAccount).String()
	ch := busB.Subscribe(0, user)
	defer busB.Unsubscribe(0, user, ch)
	const n = 30 // within a subscriber's buffer
	for i := range n {
		busA.Publish(0, user, eventbus.Event{Type: "e", Payload: i})
		busA.Publish(0, monoflake.ID(testEventAccount+1+int64(i%3)).String(), eventbus.Event{Type: "other"})
	}
	for i := range n {
		want := "data: {\"type\":\"e\",\"payload\":" + strconv.Itoa(i) + "}\n\n"
		if got := receive(t, ch); got != want {
			t.Fatalf("event %d = %q", i, got)
		}
	}
	waitUntil(t, "every call", func() bool { return eventCount(a, eventForwarded)+eventCount(a, eventDroppedFailed) == 2*n })
}

// Shutdown cuts a call the proxy is holding, and every call has a deadline
// of its own.
func TestStopCutsACallInFlight(t *testing.T) {
	bus := eventbus.New()
	p := &relay{t: t, block: true}
	n := newEventNode(t, bus, p, true)
	bus.Publish(0, monoflake.ID(testEventAccount).String(), eventbus.Event{Type: "x"})
	waitUntil(t, "the call", func() bool { return p.calls.Load() == 1 })
	stopped := make(chan struct{})
	go func() { n.events.stop(); close(stopped) }()
	select {
	case <-stopped:
	case <-time.After(5 * time.Second):
		t.Fatal("stop waited on the proxy")
	}
	if !p.bounded.Load() {
		t.Error("a call to the proxy had no deadline of its own")
	}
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
	n := newEventNode(t, onBus, &relay{t: t}, false)
	on := &addOnServices{bus: onBus}
	if !on.listening(testEventAccount) || !on.anyListening() {
		t.Error("on: an account owned elsewhere is not listening")
	}
	n.owned.Record(testEventAccount)
	if on.listening(testEventAccount) {
		t.Error("on: an owned account with no page open is listening")
	}
	if n.events.Elsewhere("!") {
		t.Error("a user that is no account id is elsewhere")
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
		used[eventQueue(ids.NextID())] = true
	}
	if len(used) != eventWorkers {
		t.Errorf("64 accounts of one node used %d of %d workers", len(used), eventWorkers)
	}
}

// Without prometheus, events are not counted, and nothing fails.
func TestEventCountsWithoutPrometheus(t *testing.T) {
	newClusterMetrics(nil).event(eventForwarded)
	if !strings.HasPrefix(internalapi.DeliverPath, internalapi.Prefix) {
		t.Error(internalapi.DeliverPath)
	}
}
