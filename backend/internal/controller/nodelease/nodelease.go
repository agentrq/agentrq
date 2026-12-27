// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Package nodelease holds this instance's idgen node number in the database,
// in cluster mode, so no two live instances mint ids with the same one. With
// idgen.node unset an instance leases a number; set, it registers exactly
// that one, pinned, which leasing never picks. A lease is renewed every few
// seconds. Once it could have expired it is lapsed: no id is minted, and the
// rest of the server refuses its work (Lapsed), until a renewal lands, which
// only the number's last holder's can. Every time in the table is the
// database's; the deadline is measured locally, from just before the last
// renewal that landed.
package nodelease

import (
	"context"
	"crypto/rand"
	"fmt"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	leaserepo "github.com/agentrq/agentrq/backend/internal/repository/nodelease"
	"github.com/agentrq/agentrq/backend/internal/service/bootclock"
	"github.com/agentrq/agentrq/backend/internal/service/idgen"
	zlog "github.com/rs/zerolog/log"
)

// The numbers a lease may hold: monoflake keeps 10 bits, and 0 is unset.
const (
	MinNode = 1
	MaxNode = idgen.MaxNodes - 1
)

const (
	// ErrLeaseExpired is NextID refusing: the lease could have lapsed.
	ErrLeaseExpired err = "idgen: this instance's node lease could have expired: refusing to mint an id"
	// ErrConfiguredNode is an idgen.node past what a lease may hold.
	ErrConfiguredNode err = "cluster: idgen.node (AGENTRQ_NODE_ID) must be 1-1023, or unset to lease one"
	// ErrNodeOutOfRange is a number outside 1-1023 about to reach idgen.
	ErrNodeOutOfRange err = "cluster: the node number is out of range: it must be 1-1023"
	// ErrNoHolder is a host with no name and no cluster.instanceId.
	ErrNoHolder err = "cluster: name this host for its node lease: set cluster.instanceId (AGENTRQ_INSTANCE_ID)"
	// ErrHeldBySibling is a configured number held live under this
	// instance's own name, by another instance on the same host.
	ErrHeldBySibling err = "cluster: idgen.node (AGENTRQ_NODE_ID) is held by another live instance with this instance's name: give each instance on this host its own cluster.instanceId (AGENTRQ_INSTANCE_ID)"
	// ErrHeld is a configured number another live instance holds.
	ErrHeld err = "cluster: idgen.node (AGENTRQ_NODE_ID) is held by a live instance: give every instance its own number, or leave it unset to lease one"
	// ErrInQuarantine is a configured number another instance held until
	// less than the quarantine ago.
	ErrInQuarantine err = "cluster: idgen.node (AGENTRQ_NODE_ID) was held by another instance until recently: give this instance another number, or leave it unset to lease one"
	// ErrNoFreeNode is every number held, pinned or in quarantine.
	ErrNoFreeNode err = "cluster: no node number is free: all of 1-1023 are held, pinned by a configured idgen.node, or released within the quarantine. Stop an instance, or wait for a released number"
	// ErrRefusedWhileClaimed is a free number the claim's own write refused,
	// which the claim lock rules out.
	ErrRefusedWhileClaimed err = "cluster: a node number was refused while claimed"
)

// Timings are a lease's periods; tests shorten them.
type Timings struct {
	// TTL is how long a claim or renewal holds the number, by the
	// database's clock.
	TTL time.Duration
	// Renew is how often the holder renews, and each try's timeout.
	Renew time.Duration
	// Margin is taken off the TTL locally: the instance stops minting that
	// long before the database lets the lease lapse.
	Margin time.Duration
	// GiveUp is how long without a renewal that landed before a failed one
	// exits the instance, so one cut off for good is replaced. Zero is the
	// default's.
	GiveUp time.Duration
	// Quarantine is how long after a lease lapses another holder may take
	// its number.
	Quarantine time.Duration
}

// DefaultTimings: 30 s held, renewed every 3 s, and lapsed 25 s after the
// last renewal was sent: about 22 s of Postgres unreachable cost nothing.
// Ten minutes without one, and the instance exits. The quarantine covers a
// process frozen past its deadline and the clock skew between hosts many
// times over.
var DefaultTimings = Timings{
	TTL:        30 * time.Second,
	Renew:      3 * time.Second,
	Margin:     5 * time.Second,
	GiveUp:     10 * time.Minute,
	Quarantine: 10 * time.Minute,
}

// Clock reads the monotonic clock, which stops while the machine is
// suspended, the wall clock, which does not but can be stepped, and the time
// since the machine started, which counts a suspend. Elapsed time is the
// largest of the three, so a process paused with its VM, or a clock stepped
// back, never reads as earlier than it is.
type Clock struct {
	Mono func() time.Duration
	Wall func() time.Time
	// Boot is 0 throughout where the machine has no such clock.
	Boot func() time.Duration
}

// SystemClock is the process's clocks.
func SystemClock() Clock {
	start := time.Now()
	return Clock{
		Mono: func() time.Duration { return time.Since(start) },
		Wall: func() time.Time { return time.Now().Round(0) },
		Boot: bootclock.Since,
	}
}

// stamp is a moment read on every clock.
type stamp struct {
	mono time.Duration
	wall time.Time
	boot time.Duration
}

func (c Clock) stamp() stamp {
	return stamp{mono: c.Mono(), wall: c.Wall(), boot: c.Boot()}
}

func (c Clock) since(s stamp) time.Duration {
	return max(c.Mono()-s.mono, c.Wall().Sub(s.wall), c.Boot()-s.boot)
}

// Controller is this instance's hold on its node number.
type Controller interface {
	// Claim takes configured, when set, else a leased number. This holder's
	// own live number is waited for up to TTL plus the margin; after that
	// it belongs to a live sibling on the same host.
	Claim(ctx context.Context, configured uint16) (entity.ClusterNodeLease, error)
	// Lease is the number Claim took.
	Lease() entity.ClusterNodeLease
	// Mint wraps ids, which must be for the claimed node, so it mints only
	// while the lease is sure.
	Mint(ids idgen.Service) idgen.Service
	// Lapsed is whether the lease could have expired, so another instance
	// may be given the number: this one must then write nothing and serve
	// nobody. False once released.
	Lapsed() bool
	// Start renews every Renew until Release, through a lapse too. It exits
	// the process when the lease is no longer this instance's, or when
	// renewals still fail and none landed for GiveUp.
	Start()
	// Release stops renewing, marks the lease released, so this host gets
	// it back at once, and stops minting. Other holders still wait the
	// quarantine.
	Release(ctx context.Context)
	// Failures is how many renewals failed.
	Failures() int64
}

// Params sets up a lease.
type Params struct {
	Repository leaserepo.Repository
	// Holder names this host in the table: see Holder.
	Holder string
	// Timings are DefaultTimings when zero.
	Timings Timings
	// Clock is SystemClock when zero.
	Clock Clock
	// Exit ends the process: os.Exit when nil.
	Exit func(code int)
}

type lease struct {
	repo   leaserepo.Repository
	t      Timings
	clock  Clock
	holder string
	token  string
	node   uint16
	pinned bool
	exit   func(code int)
	ids    idgen.Service

	mu sync.Mutex
	// sent is when the last renewal that landed was sent, or the claim.
	sent     stamp
	released bool
	// saidLapsed is whether the lapse under way was logged. The renewal
	// loop's alone.
	saidLapsed bool
	// renewed is closed, and replaced, by every renewal that lands.
	renewed chan struct{}

	failures atomic.Int64
	cancel   context.CancelFunc
	done     sync.WaitGroup
}

// New returns p's lease, holding nothing before Claim.
func New(p Params) Controller {
	if p.Timings == (Timings{}) {
		p.Timings = DefaultTimings
	}
	if p.Timings.GiveUp == 0 {
		p.Timings.GiveUp = DefaultTimings.GiveUp
	}
	if p.Clock.Mono == nil || p.Clock.Wall == nil {
		p.Clock = SystemClock()
	}
	if p.Clock.Boot == nil {
		p.Clock.Boot = func() time.Duration { return 0 }
	}
	if p.Exit == nil {
		p.Exit = os.Exit
	}
	return &lease{repo: p.Repository, t: p.Timings, clock: p.Clock, holder: p.Holder, token: rand.Text(), exit: p.Exit, renewed: make(chan struct{})}
}

// Holder names this host in the table, so a restart gets its number back:
// instanceID when set, else the host name.
func Holder(instanceID string, hostname func() (string, error)) (string, error) {
	if id := strings.TrimSpace(instanceID); id != "" {
		return id, nil
	}
	host, err := hostname()
	if err != nil {
		return "", fmt.Errorf("%w: %w", ErrNoHolder, err)
	}
	if host = strings.TrimSpace(host); host == "" {
		return "", fmt.Errorf("%w: the host name is empty", ErrNoHolder)
	}
	return host, nil
}

// CheckNode is the last word on a number before idgen gets it.
func CheckNode(n int64) (uint16, error) {
	if n < MinNode || n > MaxNode {
		return 0, fmt.Errorf("%w: %d", ErrNodeOutOfRange, n)
	}
	return uint16(n), nil
}

// claimOutcome is one claim try's result.
type claimOutcome int

const (
	claimed claimOutcome = iota
	// claimWait: this holder's own number is still live under another
	// token, as after a kill -9 restart within the TTL: try again.
	claimWait
)

func (l *lease) Claim(ctx context.Context, configured uint16) (entity.ClusterNodeLease, error) {
	if configured != 0 {
		if _, err := CheckNode(int64(configured)); err != nil {
			return entity.ClusterNodeLease{}, err
		}
	}
	start := l.clock.stamp()
	for {
		waiting := l.clock.since(start) < l.t.TTL+l.t.Margin
		sent := l.clock.stamp()
		node, outcome, err := l.try(ctx, configured, waiting)
		if err != nil {
			return entity.ClusterNodeLease{}, err
		}
		if outcome == claimed {
			n, err := CheckNode(node)
			if err != nil {
				return entity.ClusterNodeLease{}, err
			}
			l.mu.Lock()
			l.node, l.pinned, l.sent = n, configured != 0, sent
			l.mu.Unlock()
			zlog.Info().Uint16("node", n).Str("holder", l.holder).Bool("configured", l.pinned).Msg("[cluster] holding a node number")
			return l.Lease(), nil
		}
		zlog.Info().Str("holder", l.holder).Msg("[cluster] this host's node number is still live: waiting for it to expire")
		select {
		case <-ctx.Done():
			return entity.ClusterNodeLease{}, ctx.Err()
		case <-time.After(l.t.Renew):
		}
	}
}

func (l *lease) Lease() entity.ClusterNodeLease {
	l.mu.Lock()
	defer l.mu.Unlock()
	return entity.ClusterNodeLease{Node: l.node, Holder: l.holder, Pinned: l.pinned}
}

// try is one claim, in one transaction under the claim lock.
func (l *lease) try(ctx context.Context, configured uint16, waiting bool) (int64, claimOutcome, error) {
	var (
		node    int64
		outcome claimOutcome
	)
	err := l.repo.Claim(ctx, func(tx leaserepo.Tx) error {
		var err error
		if configured != 0 {
			node, outcome, err = l.tryConfigured(ctx, tx, int64(configured), waiting)
		} else {
			node, outcome, err = l.tryLeased(ctx, tx, waiting)
		}
		return err
	})
	if err != nil {
		return 0, 0, err
	}
	return node, outcome, nil
}

// tryConfigured registers the configured number, refused while another
// holder has it live or in quarantine.
func (l *lease) tryConfigured(ctx context.Context, tx leaserepo.Tx, node int64, waiting bool) (int64, claimOutcome, error) {
	got, err := tx.Take(ctx, l.row(node, true), l.t.TTL, l.t.Quarantine)
	if err != nil || got {
		return node, claimed, err
	}
	s, err := tx.State(ctx, node, l.t.Quarantine)
	if err != nil {
		return 0, 0, err
	}
	switch {
	case s.Holder == l.holder && waiting:
		return 0, claimWait, nil
	case s.Holder == l.holder:
		return 0, 0, fmt.Errorf("%w: node %d, name %q", ErrHeldBySibling, node, s.Holder)
	case s.Live:
		return 0, 0, fmt.Errorf("%w: node %d, held by %q", ErrHeld, node, s.Holder)
	}
	return 0, 0, fmt.Errorf("%w: node %d, held by %q, free for another instance from %s", ErrInQuarantine, node, s.Holder, s.FreeAt.UTC().Format(time.RFC3339))
}

// tryLeased takes this holder's own number back when it lapsed, else
// waits for it while waiting, else takes a free one.
func (l *lease) tryLeased(ctx context.Context, tx leaserepo.Tx, waiting bool) (int64, claimOutcome, error) {
	c, err := tx.Candidates(ctx, l.holder, l.t.Quarantine)
	if err != nil {
		return 0, 0, err
	}
	switch {
	case c.Own != nil && !c.OwnLive:
		return *c.Own, claimed, l.take(ctx, tx, *c.Own)
	case c.Own != nil && waiting:
		return 0, claimWait, nil
	case c.Free == nil:
		return 0, 0, fmt.Errorf("%w: the quarantine is %s", ErrNoFreeNode, l.t.Quarantine)
	}
	return *c.Free, claimed, l.take(ctx, tx, *c.Free)
}

// take is Take for a number the candidates found free, which the lock
// keeps so: a refusal is an error.
func (l *lease) take(ctx context.Context, tx leaserepo.Tx, node int64) error {
	got, err := tx.Take(ctx, l.row(node, false), l.t.TTL, l.t.Quarantine)
	if err == nil && !got {
		err = fmt.Errorf("%w: node %d", ErrRefusedWhileClaimed, node)
	}
	return err
}

func (l *lease) row(node int64, pinned bool) model.ClusterNodeLease {
	return model.ClusterNodeLease{Node: node, Holder: l.holder, Token: l.token, Pinned: pinned}
}

func (l *lease) Mint(ids idgen.Service) idgen.Service {
	l.ids = ids
	return l
}

// NextID mints an id, before the deadline only. Past it, it waits one
// renewal period for a renewal, which a process waking from a pause sends
// at once, and then refuses: a panic, which a request's recover turns into
// an error, as an id it might share with another instance is worse.
//
// The check is made again after minting: a process paused between the first
// check and the mint wakes past its deadline, and its id is thrown away.
func (l *lease) NextID() int64 {
	if !l.valid() {
		l.awaitRenewal()
		if !l.valid() {
			panic(ErrLeaseExpired)
		}
	}
	id := l.ids.NextID()
	if !l.valid() {
		panic(ErrLeaseExpired)
	}
	return id
}

// valid is whether the lease is surely still this instance's.
func (l *lease) valid() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return !l.released && !l.pastDeadline()
}

// Lapsed is not valid's opposite: a released lease is neither.
func (l *lease) Lapsed() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return !l.released && l.pastDeadline()
}

// pastDeadline is whether the lease could have expired; mu is held.
func (l *lease) pastDeadline() bool {
	return l.clock.since(l.sent) >= l.t.TTL-l.t.Margin
}

// age is how long ago the last renewal that landed was sent.
func (l *lease) age() time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.clock.since(l.sent)
}

func (l *lease) awaitRenewal() {
	l.mu.Lock()
	renewed := l.renewed
	l.mu.Unlock()
	timer := time.NewTimer(l.t.Renew)
	defer timer.Stop()
	select {
	case <-renewed:
	case <-timer.C:
	}
}

func (l *lease) Start() {
	ctx, cancel := context.WithCancel(context.Background())
	l.cancel = cancel
	l.done.Add(1)
	go func() {
		defer l.done.Done()
		ticker := time.NewTicker(l.t.Renew)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
			if !l.renew(ctx) {
				return
			}
		}
	}()
}

// renew extends the lease, and reports whether to go on. Only the number's
// last holder's renewal lands, as whoever takes it writes a token of its own:
// one that lands after a lapse, however long, proves nobody had the number in
// between. So the instance gives up only on a renewal that failed: a clock
// stepped forward must not stop a server whose database is there.
func (l *lease) renew(ctx context.Context) bool {
	sent := l.clock.stamp()
	tryCtx, cancel := context.WithTimeout(ctx, l.t.Renew)
	defer cancel()
	renewed, err := l.repo.Renew(tryCtx, int64(l.node), l.token, l.t.TTL)
	switch {
	case ctx.Err() != nil:
		return false
	case err == nil && !renewed:
		l.exit1("[cluster] this instance's node number is no longer its own: another instance holds it, so this one stops before minting an id it would share")
		return false
	case err == nil:
		l.landed(sent)
		return true
	}
	l.failures.Add(1)
	zlog.Warn().Err(err).Uint16("node", l.node).Msg("[cluster] a node lease renewal failed")
	if l.age() >= l.t.GiveUp {
		l.exit1("[cluster] no node lease renewal landed for too long: this server stops, so another takes its place")
		return false
	}
	if l.Lapsed() && !l.saidLapsed {
		l.saidLapsed = true
		zlog.Error().Uint16("node", l.node).Dur("givesUpAfter", l.t.GiveUp).Msg("[cluster] the node number lease lapsed, as the database has not renewed it: this server makes no ids, leaves the database alone and answers 503 until it holds the number again")
	}
	return true
}

// landed records a renewal sent at sent.
func (l *lease) landed(sent stamp) {
	l.mu.Lock()
	gap := l.clock.since(l.sent)
	l.sent = sent
	close(l.renewed)
	l.renewed = make(chan struct{})
	l.mu.Unlock()
	// A process that slept past its deadline was lapsed without saying so.
	if l.saidLapsed || gap >= l.t.TTL-l.t.Margin {
		l.saidLapsed = false
		zlog.Info().Uint16("node", l.node).Dur("without", gap).Msg("[cluster] holding the node number again: this server goes on")
	}
}

func (l *lease) exit1(msg string) {
	zlog.Error().Uint16("node", l.node).Str("holder", l.holder).Msg(msg)
	l.exit(1)
}

func (l *lease) Release(ctx context.Context) {
	if l.cancel != nil {
		l.cancel()
		l.done.Wait()
	}
	l.mu.Lock()
	l.released = true
	l.mu.Unlock()
	ctx, cancel := context.WithTimeout(ctx, l.t.Renew)
	defer cancel()
	if err := l.repo.Release(ctx, int64(l.node), l.token); err != nil {
		zlog.Warn().Err(err).Uint16("node", l.node).Msg("[cluster] release the node number: it lapses by itself")
		return
	}
	zlog.Info().Uint16("node", l.node).Msg("[cluster] released the node number")
}

func (l *lease) Failures() int64 { return l.failures.Load() }
