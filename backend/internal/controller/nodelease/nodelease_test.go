// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package nodelease

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	leaserepo "github.com/agentrq/agentrq/backend/internal/repository/nodelease"
	"github.com/agentrq/agentrq/backend/internal/service/idgen"
)

const errDown err = "connection refused"

func ptr(n int64) *int64 { return &n }

// fakeClock is a clock a test moves: each of the three apart, as a
// suspended machine or a stepped clock moves them.
type fakeClock struct {
	mu   sync.Mutex
	mono time.Duration
	wall time.Time
	boot time.Duration
}

func newFakeClock() *fakeClock {
	return &fakeClock{wall: time.Date(2026, 12, 15, 9, 0, 0, 0, time.UTC)}
}

func (c *fakeClock) clock() Clock {
	return Clock{
		Mono: func() time.Duration { c.mu.Lock(); defer c.mu.Unlock(); return c.mono },
		Wall: func() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.wall },
		Boot: func() time.Duration { c.mu.Lock(); defer c.mu.Unlock(); return c.boot },
	}
}

// advance moves every clock by d.
func (c *fakeClock) advance(d time.Duration) { c.move(d, d); c.suspend(d) }

func (c *fakeClock) move(mono, wall time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.mono += mono
	c.wall = c.wall.Add(wall)
}

// suspend moves the clock since boot alone.
func (c *fakeClock) suspend(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.boot += d
}

// fakeRepo answers renewals and releases with renewed or err, and claims
// with tx, or claimErr.
type fakeRepo struct {
	mu       sync.Mutex
	renewed  bool
	err      error
	claimErr error
	tx       leaserepo.Tx
	calls    int
}

// set changes what renewals answer from now on.
func (r *fakeRepo) set(renewed bool, err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.renewed, r.err = renewed, err
}

func (r *fakeRepo) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.calls
}

func (r *fakeRepo) Claim(_ context.Context, fn func(leaserepo.Tx) error) error {
	if r.claimErr != nil {
		return r.claimErr
	}
	return fn(r.tx)
}

func (r *fakeRepo) Renew(context.Context, int64, string, time.Duration) (bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.calls++
	return r.renewed, r.err
}

func (r *fakeRepo) Release(context.Context, int64, string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.calls++
	return r.err
}

// fakeTx answers a claim's statements; got lists Take's answers in turn,
// and false after them.
type fakeTx struct {
	candidates    model.ClusterNodeLeaseCandidates
	candidatesErr error
	got           []bool
	takeErr       error
	state         model.ClusterNodeLeaseState
	stateErr      error
	taken         []model.ClusterNodeLease
}

func (t *fakeTx) Candidates(context.Context, string, time.Duration) (model.ClusterNodeLeaseCandidates, error) {
	return t.candidates, t.candidatesErr
}

func (t *fakeTx) Take(_ context.Context, l model.ClusterNodeLease, _, _ time.Duration) (bool, error) {
	t.taken = append(t.taken, l)
	if t.takeErr != nil {
		return false, t.takeErr
	}
	if len(t.got) == 0 {
		return false, nil
	}
	got := t.got[0]
	t.got = t.got[1:]
	return got, nil
}

func (t *fakeTx) State(context.Context, int64, time.Duration) (model.ClusterNodeLeaseState, error) {
	return t.state, t.stateErr
}

// exitRecorder records the exit codes a lease asked for.
type exitRecorder struct {
	mu    sync.Mutex
	codes []int
}

func (r *exitRecorder) exit(code int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.codes = append(r.codes, code)
}

func (r *exitRecorder) got() []int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]int(nil), r.codes...)
}

// unitTimings are the shipped periods, with a short Renew: NextID waits
// that long for a renewal.
var unitTimings = Timings{TTL: 30 * time.Second, Renew: 20 * time.Millisecond, Margin: 5 * time.Second, Quarantine: 10 * time.Minute}

func newLease(repo leaserepo.Repository, c *fakeClock, rec *exitRecorder) *lease {
	return New(Params{Repository: repo, Holder: "host-a", Timings: unitTimings, Clock: c.clock(), Exit: rec.exit}).(*lease)
}

// heldLease is a lease that holds node 3 since now on c, renewing on repo.
func heldLease(t *testing.T, repo leaserepo.Repository, c *fakeClock) (*lease, *exitRecorder) {
	t.Helper()
	rec := &exitRecorder{}
	l := newLease(repo, c, rec)
	ids, err := idgen.New(3)
	if err != nil {
		t.Fatal(err)
	}
	l.node, l.sent = 3, c.clock().stamp()
	l.Mint(ids)
	return l, rec
}

// refuses reports whether NextID refused, with ErrLeaseExpired.
func refuses(l *lease) (refused bool) {
	defer func() {
		if r := recover(); r != nil {
			err, _ := r.(error)
			refused = errors.Is(err, ErrLeaseExpired)
		}
	}()
	_ = l.NextID()
	return false
}

func waitUntil(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// The shipped periods: renewals well inside the TTL, minting stopping a
// margin before the database lets the lease lapse, and room for several
// failed renewals in between.
func TestDefaultTimings(t *testing.T) {
	d := DefaultTimings
	if d.TTL != 30*time.Second || d.Renew != 3*time.Second || d.Margin != 5*time.Second || d.GiveUp != 10*time.Minute || d.Quarantine != 10*time.Minute {
		t.Fatalf("timings = %+v", d)
	}
	if tries := (d.TTL - d.Margin) / d.Renew; tries < 5 {
		t.Errorf("only %d renewals fit before the deadline", tries)
	}
}

// New fills in the shipped timings, the system clock and os.Exit, and
// gives every lease its own token.
func TestNewDefaults(t *testing.T) {
	a := New(Params{Holder: "h"}).(*lease)
	b := New(Params{Holder: "h"}).(*lease)
	if a.t != DefaultTimings || a.clock.Mono == nil || a.clock.Wall == nil || a.clock.Boot == nil || a.exit == nil {
		t.Errorf("lease = %+v", a)
	}
	// A give-up left out is the default's, and a clock with no boot reading
	// runs on the other two.
	c := newFakeClock().clock()
	c.Boot = nil
	l := New(Params{Holder: "h", Timings: Timings{TTL: time.Minute}, Clock: c}).(*lease)
	if l.t.GiveUp != DefaultTimings.GiveUp || l.t.TTL != time.Minute || l.clock.Boot() != 0 {
		t.Errorf("timings = %+v, boot %v", l.t, l.clock.Boot())
	}
	if a.token == "" || a.token == b.token {
		t.Errorf("tokens %q, %q", a.token, b.token)
	}
}

// Only 1-1023 ever reach idgen: 0 is unset, 1024 would mint node 0's ids.
func TestCheckNode(t *testing.T) {
	for _, tc := range []struct {
		n  int64
		ok bool
	}{{-1, false}, {0, false}, {1, true}, {512, true}, {1023, true}, {1024, false}, {1025, false}, {65536 + 1, false}} {
		got, err := CheckNode(tc.n)
		switch {
		case tc.ok && (err != nil || int64(got) != tc.n):
			t.Errorf("%d: %d, %v", tc.n, got, err)
		case !tc.ok && !errors.Is(err, ErrNodeOutOfRange):
			t.Errorf("%d: no refusal, %v", tc.n, err)
		}
	}
	if MinNode != 1 || MaxNode != 1023 {
		t.Errorf("range %d-%d", MinNode, MaxNode)
	}
}

// The holder is the instance id when set, else the host name.
func TestHolder(t *testing.T) {
	host := func() (string, error) { return " box-1 ", nil }
	if got, err := Holder(" agentrq-3 ", host); err != nil || got != "agentrq-3" {
		t.Errorf("instance id: %q, %v", got, err)
	}
	if got, err := Holder(" ", host); err != nil || got != "box-1" {
		t.Errorf("host name: %q, %v", got, err)
	}
	if _, err := Holder("", func() (string, error) { return "", errDown }); !errors.Is(err, ErrNoHolder) || !errors.Is(err, errDown) {
		t.Errorf("host name failing: %v", err)
	}
	_, err := Holder("", func() (string, error) { return "  ", nil })
	if want := string(ErrNoHolder) + ": the host name is empty"; err == nil || err.Error() != want {
		t.Errorf("empty host name: %v, want %q", err, want)
	}
}

// pausingIDs is an idgen whose mint takes pause on the clock: a process
// frozen between NextID's check and its mint.
type pausingIDs struct {
	c     *fakeClock
	pause time.Duration
}

func (p pausingIDs) NextID() int64 {
	p.c.move(time.Millisecond, p.pause)
	return 1
}

// A process frozen after NextID's check but before its mint wakes past the
// deadline: the id it minted is thrown away, never returned.
func TestAProcessFrozenMidMintReturnsNoID(t *testing.T) {
	c := newFakeClock()
	l, _ := heldLease(t, &fakeRepo{err: errDown}, c)
	c.advance(24 * time.Second)
	l.Mint(pausingIDs{c: c, pause: time.Hour})
	if !refuses(l) {
		t.Error("returned an id minted past the deadline")
	}

	// A mint that lands before the deadline is returned.
	c = newFakeClock()
	l, _ = heldLease(t, &fakeRepo{err: errDown}, c)
	l.Mint(pausingIDs{c: c, pause: time.Second})
	if refuses(l) {
		t.Error("refused an id minted 1 s after the claim")
	}
}

// The system clock reads both clocks, and time since a stamp only grows.
func TestSystemClock(t *testing.T) {
	c := SystemClock()
	s := c.stamp()
	if s.wall.IsZero() || s.wall != s.wall.Round(0) {
		t.Errorf("wall = %v, want one with no monotonic reading", s.wall)
	}
	time.Sleep(5 * time.Millisecond)
	if d := c.since(s); d < 5*time.Millisecond {
		t.Errorf("since = %s", d)
	}
}

// Renewals that fail are counted and retried. At the deadline the lease
// lapses: no id is minted and the process stays. After GiveUp without one
// that landed, it exits.
func TestRenewalsFailingLapseThenExit(t *testing.T) {
	c := newFakeClock()
	l, rec := heldLease(t, &fakeRepo{err: errDown}, c)
	ctx := context.Background()
	for range 8 {
		c.advance(3 * time.Second)
		if !l.renew(ctx) || l.Lapsed() {
			t.Fatalf("stopped or lapsed at %s, before the deadline", c.mono)
		}
		_ = l.NextID()
	}
	if got := l.Failures(); got != 8 || len(rec.got()) != 0 {
		t.Fatalf("%d failures, exits %v", got, rec.got())
	}
	c.advance(time.Second) // 25 s since the claim was sent
	if !l.Lapsed() || !refuses(l) {
		t.Error("holding at the deadline")
	}
	for range 2 {
		if !l.renew(ctx) {
			t.Fatal("stopped at the deadline")
		}
	}
	c.advance(10*time.Minute - 25*time.Second - time.Millisecond)
	if !l.renew(ctx) || len(rec.got()) != 0 {
		t.Fatalf("gave up before 10 minutes: exits %v", rec.got())
	}
	c.advance(time.Millisecond)
	if l.renew(ctx) {
		t.Fatal("renewing after giving up")
	}
	if got := rec.got(); len(got) != 1 || got[0] != 1 {
		t.Errorf("exits = %v, want [1]", got)
	}
}

// A renewal that lands after a lapse, however long, ends it: the token shows
// nobody had the number meanwhile, so the instance mints again.
func TestALapsedLeaseIsHeldAgain(t *testing.T) {
	for _, gap := range []time.Duration{time.Minute, time.Hour} {
		c := newFakeClock()
		repo := &fakeRepo{err: errDown}
		l, rec := heldLease(t, repo, c)
		c.advance(30 * time.Second)
		if !l.renew(context.Background()) || !l.Lapsed() {
			t.Fatal("not lapsed")
		}
		c.advance(gap)
		repo.set(true, nil)
		if !l.renew(context.Background()) || l.Lapsed() || refuses(l) || l.saidLapsed {
			t.Errorf("%s: still lapsed", gap)
		}
		if len(rec.got()) != 0 {
			t.Errorf("%s: exits %v", gap, rec.got())
		}
	}
}

// A number taken during the lapse ends the process at the next renewal the
// database answers.
func TestANumberTakenDuringALapseExits(t *testing.T) {
	c := newFakeClock()
	repo := &fakeRepo{err: errDown}
	l, rec := heldLease(t, repo, c)
	c.advance(time.Minute)
	if !l.renew(context.Background()) {
		t.Fatal("stopped while lapsed")
	}
	repo.set(false, nil)
	if l.renew(context.Background()) {
		t.Fatal("went on with a lost lease")
	}
	if got := rec.got(); len(got) != 1 || got[0] != 1 {
		t.Errorf("exits = %v, want [1]", got)
	}
}

// A renewal that lands moves the deadline to its own send time plus the
// TTL less the margin.
func TestARenewalMovesTheDeadline(t *testing.T) {
	c := newFakeClock()
	l, rec := heldLease(t, &fakeRepo{renewed: true}, c)
	c.advance(20 * time.Second)
	if !l.renew(context.Background()) {
		t.Fatal("a renewal that landed stopped the lease")
	}
	c.advance(24 * time.Second)
	if refuses(l) {
		t.Error("refused 24 s after a renewal")
	}
	c.advance(time.Second)
	if !refuses(l) {
		t.Error("minted 25 s after a renewal")
	}
	if len(rec.got()) != 0 || l.Failures() != 0 {
		t.Errorf("exits %v, failures %d", rec.got(), l.Failures())
	}
}

// A process that was frozen, its machine suspended, wakes with the
// monotonic clock barely moved: the wall clock, or the one since boot, still
// tells it the deadline passed, and it mints nothing. A wall clock stepped
// back is caught by the monotonic one.
func TestAFrozenProcessWakingPastTheDeadlineMintsNothing(t *testing.T) {
	c := newFakeClock()
	l, _ := heldLease(t, &fakeRepo{err: errDown}, c)
	c.move(time.Second, 26*time.Second)
	if !refuses(l) {
		t.Error("minted with the wall clock past the deadline")
	}

	c = newFakeClock()
	l, _ = heldLease(t, &fakeRepo{err: errDown}, c)
	c.move(26*time.Second, -time.Hour)
	if !refuses(l) {
		t.Error("minted with the monotonic clock past the deadline")
	}

	// Suspended, then resumed with the wall clock not yet set.
	c = newFakeClock()
	l, _ = heldLease(t, &fakeRepo{err: errDown}, c)
	c.suspend(26 * time.Second)
	if !refuses(l) || !l.Lapsed() {
		t.Error("minted with the clock since boot past the deadline")
	}
}

// Past the deadline, NextID waits for the renewal a waking process sends
// at once, and mints once it lands.
func TestNextIDWaitsForARenewal(t *testing.T) {
	c := newFakeClock()
	l, _ := heldLease(t, &fakeRepo{renewed: true}, c)
	l.t.Renew = 10 * time.Second
	c.advance(time.Minute)
	minted := make(chan int64)
	go func() { minted <- l.NextID() }()
	time.Sleep(20 * time.Millisecond)
	if !l.renew(context.Background()) {
		t.Fatal("renewal stopped")
	}
	select {
	case id := <-minted:
		if id == 0 {
			t.Error("minted 0")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("NextID still waiting after a renewal")
	}
}

// A renewal that finds the lease another token's exits at once.
func TestALostLeaseExits(t *testing.T) {
	c := newFakeClock()
	l, rec := heldLease(t, &fakeRepo{renewed: false}, c)
	if l.renew(context.Background()) {
		t.Fatal("went on with a lost lease")
	}
	if got := rec.got(); len(got) != 1 || got[0] != 1 {
		t.Errorf("exits = %v, want [1]", got)
	}
	if l.Failures() != 0 {
		t.Error("a lost lease counted as a failed renewal")
	}
}

// A renewal cut short by the stop neither counts nor exits.
func TestARenewalStoppedAtShutdownIsNoFailure(t *testing.T) {
	c := newFakeClock()
	l, rec := heldLease(t, &fakeRepo{err: context.Canceled}, c)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	c.advance(time.Hour)
	if l.renew(ctx) {
		t.Error("went on after the stop")
	}
	if len(rec.got()) != 0 || l.Failures() != 0 {
		t.Errorf("exits %v, failures %d", rec.got(), l.Failures())
	}
}

// The renewal loop renews until release, which stops it, marks the lease
// released and stops minting; a release that fails leaves the lease to
// lapse, and still stops minting.
func TestTheLoopRenewsUntilRelease(t *testing.T) {
	c := newFakeClock()
	repo := &fakeRepo{renewed: true}
	l, rec := heldLease(t, repo, c)
	l.Start()
	waitUntil(t, "two renewals", func() bool { return repo.count() >= 2 })
	l.Release(context.Background())
	before := repo.count()
	time.Sleep(3 * unitTimings.Renew)
	if repo.count() != before {
		t.Errorf("%d calls after release", repo.count()-before)
	}
	if !refuses(l) {
		t.Error("minted after release")
	}
	// Released, it is not lapsed: shutdown's own statements still run.
	c.advance(time.Hour)
	if l.Lapsed() {
		t.Error("a released lease lapsed")
	}

	l, _ = heldLease(t, &fakeRepo{err: errDown}, c)
	l.Release(context.Background())
	if !refuses(l) {
		t.Error("minted after a failed release")
	}
	if len(rec.got()) != 0 {
		t.Errorf("exits %v", rec.got())
	}
}

// The loop ends by itself when the lease is lost.
func TestTheLoopEndsOnALostLease(t *testing.T) {
	c := newFakeClock()
	repo := &fakeRepo{renewed: false}
	l, rec := heldLease(t, repo, c)
	l.Start()
	waitUntil(t, "the exit", func() bool { return len(rec.got()) == 1 })
	l.done.Wait()
	if repo.count() != 1 {
		t.Errorf("%d renewals after the loss", repo.count())
	}
}

// claimWith claims configured on a lease whose claims see tx.
func claimWith(tx *fakeTx, configured uint16, timings Timings) (*lease, entity.ClusterNodeLease, error) {
	l := newLease(&fakeRepo{tx: tx}, newFakeClock(), &exitRecorder{})
	l.t = timings
	got, err := l.Claim(context.Background(), configured)
	return l, got, err
}

// A leased claim takes the holder's own lapsed number first, else a free
// one, and never a number past 1023.
func TestClaimLeased(t *testing.T) {
	l, got, err := claimWith(&fakeTx{candidates: model.ClusterNodeLeaseCandidates{Own: ptr(4), Free: ptr(1)}, got: []bool{true}}, 0, unitTimings)
	if err != nil || got != (entity.ClusterNodeLease{Node: 4, Holder: "host-a"}) || l.Lease() != got {
		t.Errorf("own: %+v, %v", got, err)
	}
	tx := &fakeTx{candidates: model.ClusterNodeLeaseCandidates{Free: ptr(9)}, got: []bool{true}}
	if _, got, err := claimWith(tx, 0, unitTimings); err != nil || got.Node != 9 {
		t.Errorf("free: %+v, %v", got, err)
	}
	if w := tx.taken[0]; w.Node != 9 || w.Holder != "host-a" || w.Token == "" || w.Pinned {
		t.Errorf("written %+v", w)
	}
	if _, _, err := claimWith(&fakeTx{candidates: model.ClusterNodeLeaseCandidates{Free: ptr(1024)}, got: []bool{true}}, 0, unitTimings); !errors.Is(err, ErrNodeOutOfRange) {
		t.Errorf("1024: %v", err)
	}
	if _, _, err := claimWith(&fakeTx{}, 0, unitTimings); !errors.Is(err, ErrNoFreeNode) || err.Error() != string(ErrNoFreeNode)+": the quarantine is 10m0s" {
		t.Errorf("none free: %v", err)
	}
	if _, _, err := claimWith(&fakeTx{candidates: model.ClusterNodeLeaseCandidates{Free: ptr(2)}}, 0, unitTimings); !errors.Is(err, ErrRefusedWhileClaimed) {
		t.Errorf("refused: %v", err)
	}
	if _, _, err := claimWith(&fakeTx{candidatesErr: errDown}, 0, unitTimings); !errors.Is(err, errDown) {
		t.Errorf("candidates: %v", err)
	}
}

// A configured claim registers the number pinned, and names who holds it
// when it is refused.
func TestClaimConfigured(t *testing.T) {
	tx := &fakeTx{got: []bool{true}}
	if _, got, err := claimWith(tx, 5, unitTimings); err != nil || got != (entity.ClusterNodeLease{Node: 5, Holder: "host-a", Pinned: true}) || !tx.taken[0].Pinned {
		t.Errorf("claim = %+v, %v", got, err)
	}
	free := time.Date(2026, 12, 15, 9, 10, 0, 0, time.UTC)
	for _, tc := range []struct {
		state model.ClusterNodeLeaseState
		want  error
		text  string
	}{
		{model.ClusterNodeLeaseState{Holder: "host-x", Live: true}, ErrHeld, `node 5, held by "host-x"`},
		{model.ClusterNodeLeaseState{Holder: "host-x", FreeAt: free}, ErrInQuarantine, `node 5, held by "host-x", free for another instance from 2026-12-15T09:10:00Z`},
	} {
		if _, _, err := claimWith(&fakeTx{state: tc.state}, 5, unitTimings); !errors.Is(err, tc.want) || err.Error() != tc.want.Error()+": "+tc.text {
			t.Errorf("%+v: %v", tc.state, err)
		}
	}
	if _, _, err := claimWith(&fakeTx{takeErr: errDown}, 5, unitTimings); !errors.Is(err, errDown) {
		t.Errorf("write: %v", err)
	}
	if _, _, err := claimWith(&fakeTx{stateErr: errDown}, 5, unitTimings); !errors.Is(err, errDown) {
		t.Errorf("state: %v", err)
	}
	if _, _, err := claimWith(&fakeTx{}, 1024, unitTimings); !errors.Is(err, ErrNodeOutOfRange) {
		t.Errorf("configured 1024: %v", err)
	}
}

// A claim whose transaction fails fails the start.
func TestAClaimThatCannotBeginFails(t *testing.T) {
	l := newLease(&fakeRepo{claimErr: errDown}, newFakeClock(), &exitRecorder{})
	if _, err := l.Claim(context.Background(), 0); !errors.Is(err, errDown) {
		t.Errorf("claim = %v", err)
	}
}

// This holder's own number, live under another token, is waited for; once
// TTL plus the margin passed it is a live sibling's: a leased claim takes a
// free number, a configured one refuses.
func TestClaimWaitsForItsOwnLiveNumber(t *testing.T) {
	short := Timings{TTL: 40 * time.Millisecond, Renew: 10 * time.Millisecond, Margin: 10 * time.Millisecond, Quarantine: time.Minute}
	clock := SystemClock()

	l := New(Params{Repository: &fakeRepo{tx: &fakeTx{candidates: model.ClusterNodeLeaseCandidates{Own: ptr(1), OwnLive: true, Free: ptr(2)}, got: []bool{true}}}, Holder: "host-a", Timings: short, Clock: clock})
	start := time.Now()
	if got, err := l.Claim(context.Background(), 0); err != nil || got.Node != 2 || time.Since(start) < short.TTL+short.Margin {
		t.Errorf("sibling: %+v, %v after %s", got, err, time.Since(start))
	}

	l = New(Params{Repository: &fakeRepo{tx: &fakeTx{state: model.ClusterNodeLeaseState{Holder: "host-a", Live: true}}}, Holder: "host-a", Timings: short, Clock: clock})
	if _, err := l.Claim(context.Background(), 5); !errors.Is(err, ErrHeldBySibling) || err.Error() != ErrHeldBySibling.Error()+`: node 5, name "host-a"` {
		t.Errorf("configured sibling: %v", err)
	}

	l = New(Params{Repository: &fakeRepo{tx: &fakeTx{candidates: model.ClusterNodeLeaseCandidates{Own: ptr(1), OwnLive: true}}}, Holder: "host-a", Timings: Timings{TTL: time.Hour, Renew: 10 * time.Millisecond, Margin: time.Second, Quarantine: time.Hour}, Clock: clock})
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if _, err := l.Claim(ctx, 0); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("stopped while waiting: %v", err)
	}
}
