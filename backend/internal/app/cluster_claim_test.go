// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"fmt"
	"sync"
	"testing"
	"time"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	mapper "github.com/agentrq/agentrq/backend/internal/mapper/api"
	"github.com/agentrq/agentrq/backend/internal/service/eventbus"
	"github.com/mustafaturan/monoflake"
	"github.com/prometheus/client_golang/prometheus/testutil"
)

// fenceNotice is the fence origin sends itself for account.
func fenceNotice(id, origin string, account int64) string {
	return string(mapper.FromClusterNoticeEntityToJSON(entity.ClusterNotice{ID: id, Origin: origin, Account: account, Kind: entity.ClusterNoticeFence}))
}

func claimsAway(n *clusterNode) float64 {
	return testutil.ToFloat64(n.metrics.claims)
}

// Another instance's fence for an account admitted here takes it out of
// the owned set before the listener reads the next notice, which is then
// another instance's; what this instance held for the account goes after.
func TestAnotherInstancesFenceClaimsAnAdmittedAccount(t *testing.T) {
	n := newNotifyNode(t, "agentrq-owner", eventbus.New(), unreachableStore)
	letGo := n.notify.claimed
	tornDown := make(chan int64, 1)
	n.notify.claimed = func(account int64) {
		letGo(account)
		tornDown <- account
	}
	n.owned.Record(testEventAccount)
	admitNow(n, testEventAccount)

	n.notify.receive(fenceNotice("f1", "agentrq-other", testEventAccount))
	if n.owned.Owns(testEventAccount) || isAdmitted(n, testEventAccount) {
		t.Fatal("the claimed account is still owned or admitted")
	}
	n.notify.receive(notice("after", "agentrq-third", testEventAccount, `{"type":"after"}`))
	if got := noticeCount(n, entity.ClusterNoticeEvent, notifyIgnoredNotOwner); got != 1 {
		t.Errorf("the notice after the claim was ignored %v times", got)
	}
	if noticeCount(n, entity.ClusterNoticeEvent, notifyApplied) != 0 {
		t.Error("the notice after the claim was applied by the old holder")
	}
	if got := claimsAway(n); got != 1 {
		t.Errorf("claimed away %v", got)
	}
	select {
	case got := <-tornDown:
		if got != testEventAccount {
			t.Errorf("let go of %d", got)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("what the account held here was never let go of")
	}

	// Recorded again, the account is fenced again, as after a release.
	n.owned.Record(testEventAccount)
	if n.notify.admit(testEventAccount) {
		t.Error("an account recorded again after a claim was admitted without a fence")
	}
}

// A fence for an account not owned here, or owned but not admitted yet,
// changes nothing: the second may have been sent before this instance
// joined the account. A fenced instance owns nothing to be claimed.
func TestAFenceForAnAccountNotHeldIsNoClaim(t *testing.T) {
	n := newNotifyNode(t, "agentrq-owner", eventbus.New(), unreachableStore)
	n.notify.receive(fenceNotice("f1", "agentrq-other", testEventAccount))
	if n.owned.Owns(testEventAccount) || claimsAway(n) != 0 {
		t.Error("a fence for an account not held claimed something")
	}

	n.owned.Record(testEventAccount)
	n.notify.receive(fenceNotice("f2", "agentrq-other", testEventAccount))
	if !n.owned.Owns(testEventAccount) || claimsAway(n) != 0 {
		t.Error("a fence received before this instance's own came back evicted it")
	}

	// Admitted, then released: the release forgot it.
	admitNow(n, testEventAccount)
	n.owned.Release(testEventAccount)
	n.notify.receive(fenceNotice("f3", "agentrq-other", testEventAccount))
	if claimsAway(n) != 0 {
		t.Error("a fence for a released account counted as a claim")
	}

	n.owned.Record(testEventAccount)
	admitNow(n, testEventAccount)
	n.fence()
	n.notify.receive(fenceNotice("f4", "agentrq-other", testEventAccount))
	if claimsAway(n) != 0 {
		t.Error("a fenced instance was claimed from")
	}
}

// An instance's own fence admits; it never evicts the account.
func TestAnInstancesOwnFenceNeverEvictsIt(t *testing.T) {
	n := newNotifyNode(t, "agentrq-owner", eventbus.New(), unreachableStore)
	n.owned.Record(testEventAccount)
	admitNow(n, testEventAccount)
	for i := range 3 {
		n.notify.receive(fenceNotice(fmt.Sprintf("own%d", i), "agentrq-owner", testEventAccount))
	}
	if !n.owned.Owns(testEventAccount) || !isAdmitted(n, testEventAccount) || claimsAway(n) != 0 {
		t.Error("an instance's own fence evicted the account")
	}
}

// Nothing is counted without a registry.
func TestClaimsAwayWithoutPrometheus(t *testing.T) {
	newClusterMetrics(nil).claimedAway()
}

// deliveries records, by event, what an instance's notifier delivered.
type deliveries struct {
	mu   sync.Mutex
	seen map[string]int
}

func (d *deliveries) deliver(_ int64, _ string, data []byte) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.seen[string(data)]++
}

func (d *deliveries) of(event string) int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.seen[event]
}

func (d *deliveries) total() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	total := 0
	for _, n := range d.seen {
		total += n
	}
	return total
}

// Two instances on one database: b joins the account a holds while notices
// for it keep coming. a lets go of it at b's fence, and every notice is
// applied exactly once in total: a applies those committed before the
// fence, which b drops behind it, and b those after.
func TestPGAClaimAppliesEveryNoticeAroundItExactlyOnce(t *testing.T) {
	store, db := pgNotifyStore(t)
	a := newNotifyNode(t, "agentrq-a", eventbus.New(), store)
	b := newNotifyNode(t, "agentrq-b", eventbus.New(), store)
	byA, byB := &deliveries{seen: map[string]int{}}, &deliveries{seen: map[string]int{}}
	a.notify.deliver, b.notify.deliver = byA.deliver, byB.deliver
	for _, n := range []*clusterNode{a, b} {
		n.notify.start()
	}
	for _, n := range []*clusterNode{a, b} {
		waitUntil(t, n.notify.origin+" to listen", func() bool { return testutil.ToFloat64(n.metrics.listener) == 1 })
	}
	a.owned.Record(testEventAccount)
	fenceThrough(t, a, testEventAccount)

	const burst = 200
	for i := range burst {
		if i == burst/4 {
			b.owned.Record(testEventAccount)
		}
		if i == burst/2 {
			// The claim, b's fence, is committed inside the burst.
			waitUntil(t, "b's fence", func() bool { return noticeCount(b, entity.ClusterNoticeFence, notifyPublished) == 1 })
		}
		event := fmt.Sprintf(`{"type":"b%d"}`, i)
		if err := db.Exec(notifySendSQL, notifyChannel, notice(fmt.Sprintf("b%d", i), "agentrq-maker", testEventAccount, event)).Error; err != nil {
			t.Fatal(err)
		}
	}
	waitUntil(t, "every notice to be applied", func() bool { return byA.total()+byB.total() >= burst })
	time.Sleep(300 * time.Millisecond)
	for i := range burst {
		event := fmt.Sprintf(`{"type":"b%d"}`, i)
		if got := byA.of(event) + byB.of(event); got != 1 {
			t.Errorf("%s applied %d times", event, got)
		}
	}
	if byA.total() == 0 || byB.total() == 0 {
		t.Errorf("a applied %d, b %d: the claim was not inside the burst", byA.total(), byB.total())
	}
	if a.owned.Owns(testEventAccount) || !isAdmitted(b, testEventAccount) {
		t.Error("a still holds the account, or b was not admitted")
	}
	if claimsAway(a) != 1 || claimsAway(b) != 0 {
		t.Errorf("claimed away: a %v, b %v", claimsAway(a), claimsAway(b))
	}
}

// The old owner serving the account again claims it back the same way, and
// from then on applies its notices alone.
func TestPGAnInstanceClaimsAnAccountBack(t *testing.T) {
	pc := newPGCluster(t)
	user := monoflake.ID(testEventAccount).String()
	ownerCh := pc.ownerBus.Subscribe(0, user)
	thirdCh := pc.thirdBus.Subscribe(0, user)

	pc.third.owned.Record(testEventAccount)
	waitUntil(t, "the claim", func() bool {
		return isAdmitted(pc.third, testEventAccount) && !pc.owner.owned.Owns(testEventAccount)
	})
	pc.owner.owned.Record(testEventAccount)
	waitUntil(t, "the claim back", func() bool {
		return isAdmitted(pc.owner, testEventAccount) && !pc.third.owned.Owns(testEventAccount)
	})
	if claimsAway(pc.owner) != 1 || claimsAway(pc.third) != 1 {
		t.Errorf("claimed away: owner %v, third %v", claimsAway(pc.owner), claimsAway(pc.third))
	}

	pc.otherBus.Publish(0, user, eventbus.Event{Type: "back"})
	if got := receive(t, ownerCh); got != "data: {\"type\":\"back\",\"payload\":null}\n\n" {
		t.Errorf("the owner got %q", got)
	}
	nothingMore(t, thirdCh)
	nothingMore(t, ownerCh)
}

// A fence queued before the account was admitted, released or claimed is
// never sent: another instance would take it for a claim by one that let go.
func TestAFenceNoLongerAwaitedIsNeverSent(t *testing.T) {
	n := newNotifyNode(t, "agentrq-owner", eventbus.New(), sqliteStore(t))
	queuedFence := func() entity.ClusterNotice {
		t.Helper()
		select {
		case f := <-n.notify.queues[notifyQueue(testEventAccount)]:
			return f
		default:
			t.Fatal("no fence was queued")
			return entity.ClusterNotice{}
		}
	}
	sent := func() float64 {
		return noticeCount(n, entity.ClusterNoticeFence, notifyDroppedFailed) + noticeCount(n, entity.ClusterNoticeFence, notifyPublished)
	}

	n.owned.Record(testEventAccount)
	awaited := queuedFence()
	n.notify.publish(awaited)
	if sent() != 1 {
		t.Fatal("an awaited fence was not sent")
	}

	n.notify.publish(entity.ClusterNotice{ID: "other", Origin: n.notify.origin, Account: testEventAccount, Kind: entity.ClusterNoticeFence})
	n.owned.Release(testEventAccount)
	n.notify.forget(testEventAccount)
	n.notify.publish(awaited)
	if sent() != 1 {
		t.Error("a fence not awaited, or one for an account let go of, was sent")
	}
}

// What a claim ends is not ended once the account joined again: it is the
// new join's.
func TestAClaimLetsGoOnlyOfAnAccountNotJoinedAgain(t *testing.T) {
	n := newNotifyNode(t, "agentrq-owner", eventbus.New(), unreachableStore)
	var let []int64
	n.notify.claimed = func(account int64) { let = append(let, account) }
	n.owned.Record(testEventAccount)
	n.notify.letGo(testEventAccount)
	if len(let) != 0 {
		t.Fatal("let go of an account joined again")
	}
	n.owned.Release(testEventAccount)
	n.notify.letGo(testEventAccount)
	if len(let) != 1 || let[0] != testEventAccount {
		t.Errorf("let go of %v", let)
	}
}
