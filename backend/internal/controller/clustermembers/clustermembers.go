// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Package clustermembers is this instance's part in the cluster's live list,
// in cluster mode on Postgres. Every instance beats. The one holding the
// members lock publishes numbered lists of the live instances, each in force
// from a time ahead; the cluster proxy reads them through
// GET /internal/v1/members. An instance out of the list in force, or whose
// beats fail, fences itself. Every time is the database's: only durations
// are measured here.
package clustermembers

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	mapper "github.com/agentrq/agentrq/backend/internal/mapper/model"
	membersrepo "github.com/agentrq/agentrq/backend/internal/repository/clustermembers"
)

const (
	// ErrInstanceIDTaken is a beat that changed no row: another live
	// instance beats under this id, at other addresses.
	ErrInstanceIDTaken err = "cluster: another live instance uses this instance id"
	// ErrIDInUse is a start under a live instance's id, with that id.
	ErrIDInUse err = "cluster: another live instance uses the instance id"
	// ErrReadVersion is the server's version failing to be read.
	ErrReadVersion err = "cluster: read the Postgres version"
	// ErrServerTooOld is a Postgres before 14, with its version.
	ErrServerTooOld err = "cluster: cluster mode needs Postgres 14 or later"
	// ErrCreateTables is the tables failing to be made.
	ErrCreateTables err = "cluster: create the membership tables"
	// ErrFirstHeartbeat is the first beat failing otherwise.
	ErrFirstHeartbeat err = "cluster: the first heartbeat"
)

// The reasons a fence is counted by.
const (
	FenceNotListed = "not_listed"
	FenceHeartbeat = "heartbeat"
	// FenceUnread is a list that may leave this instance out, unread by the
	// time it could be in force.
	FenceUnread = "unread"
)

// Timings are membership's periods; tests shorten them.
type Timings struct {
	// Tick is how often an instance beats, reads the lists, and tries the
	// lock or publishes.
	Tick time.Duration
	// Live is how recent a beat must be, by the database's clock, for its
	// instance to be listed.
	Live time.Duration
	// Lead is how far after its publication a list takes effect.
	Lead time.Duration
	// FenceAfter is how long beats may fail before the instance fences.
	FenceAfter time.Duration
	// Cleanup is how often the publisher deletes stale beats and lists.
	Cleanup time.Duration
	// Stale is how old a beat is when the cleanup deletes it.
	Stale time.Duration
}

// DefaultTimings are the periods an instance runs with.
var DefaultTimings = Timings{
	Tick:       time.Second,
	Live:       3 * time.Second,
	Lead:       5 * time.Second,
	FenceAfter: 3 * time.Second,
	Cleanup:    time.Minute,
	Stale:      time.Minute,
}

// Fencer drops what this instance holds for its accounts and stops it
// recording more, on Fence; Unfence lets it record them again.
type Fencer interface {
	Fence()
	Unfence()
}

// Metrics are the counts membership keeps.
type Metrics interface {
	Heartbeat(ok bool)
	LockHeld(held bool)
	Published()
	// Fence counts a fence, and marks the instance fenced.
	Fence(reason string)
	FencedNow(fenced bool)
}

// Controller is this instance's membership.
type Controller interface {
	// Members reads the database's clock, the list in force and the one
	// waiting, in one statement.
	Members(ctx context.Context) (entity.ClusterMembers, error)
	// Instances reads the instances that beat within the live window,
	// draining ones too, and the database's clock.
	Instances(ctx context.Context) (entity.ClusterInstances, error)
	// Start beats, reads the lists and leads until Stop.
	Start()
	// Stop ends the loops and lets go of the lock at once, so another
	// instance takes it over at its next try.
	Stop()
	// Drain marks this instance draining, so the next list leaves it out,
	// and waits until it is fenced, no other instance can take over, or ctx
	// ends.
	Drain(ctx context.Context)
	// Away reports that the beats failed and no list in force names this
	// instance since: it has lost the database, not left the cluster.
	Away() bool
}

// Params sets up a membership.
type Params struct {
	Repository membersrepo.Repository
	// Self is this instance: its id, and where the proxy sends its public
	// traffic and its internal calls.
	Self entity.ClusterMember
	// Timings are DefaultTimings when zero.
	Timings Timings
	Metrics Metrics
	Fencer  Fencer
	// Silent, while it reports true, has the instance neither beat nor hold
	// the members lock, as its node number lease is lapsed: it fences, and
	// the next list leaves it out. Nil is never.
	Silent func() bool
}

// membership is this instance's part in the cluster's live list.
type membership struct {
	repo    membersrepo.Repository
	self    entity.ClusterMember
	t       Timings
	metrics Metrics
	fencer  Fencer
	silent  func() bool

	draining atomic.Bool
	// started is set by the first beat that lands, which set started_at.
	started atomic.Bool
	// fenced is read on every internal call; written under mu.
	fenced atomic.Bool
	// away is set by a lapse and cleared as the instance serves again;
	// written under mu.
	away atomic.Bool

	mu sync.Mutex
	// armed is the epoch of the waiting list whose switch timer will fence
	// this instance, as it leaves it out, or unfence it, as it names it
	// while the list in force does not; 0 for none.
	armed int64
	// armedAt is that list's EffectiveAt, which tells it from another with
	// its epoch, as a failover that lost a list gives it one.
	armedAt time.Time
	// switched is the EffectiveAt of the last list a switch timer acted on,
	// switchedAt when it did, by this process's clock, and early how far
	// ahead of the list's time it may have: a fence's read's own time.
	switched   time.Time
	switchedAt time.Time
	early      time.Duration
	switchAt   *time.Timer
	watchdog   *time.Timer
	// leaving is whether the armed switch fences, armedSent when the read
	// that armed it was sent, armedFor how long after that it is due, and
	// armedEarly its early.
	leaving    bool
	armedSent  stamp
	armedFor   time.Duration
	armedEarly time.Duration

	// last is the last beat that was answered, lastSent when it was sent
	// and lastBack when it was answered.
	last               entity.ClusterBeat
	lastSent, lastBack stamp
	// lapsed is set when the beats failed for FenceAfter, until one lands:
	// a list read before that must not unfence.
	lapsed bool
	// readSent is when the last read judged was sent.
	readSent stamp
	// doubt is whether a list that leaves this instance out may be stored,
	// unread; see doubt.go.
	doubt *doubt
	// boot is the time since the machine started, bootclock.Since when nil.
	boot func() time.Duration
	// wake makes the tick loop tick now, and asking the ask loop ask.
	wake, asking chan struct{}

	// lock is the session holding the members lock, nil when another
	// instance holds it. Only the lead loop uses it.
	lock        membersrepo.Lock
	lastCleanup time.Time
	// holding mirrors lock != nil, for readers outside the lead loop.
	holding atomic.Bool

	cancel context.CancelFunc
	done   sync.WaitGroup
}

// New creates the tables if they are missing and returns the membership,
// fenced: the instance serves once a list in force names it.
func New(ctx context.Context, p Params) (Controller, error) {
	return newMembership(ctx, p)
}

func newMembership(ctx context.Context, p Params) (*membership, error) {
	if p.Timings == (Timings{}) {
		p.Timings = DefaultTimings
	}
	version, err := p.Repository.ServerVersion(ctx)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrReadVersion, err)
	}
	if err := serverSupported(version); err != nil {
		return nil, err
	}
	if err := p.Repository.Migrate(ctx); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrCreateTables, err)
	}
	ms := &membership{repo: p.Repository, self: p.Self, t: p.Timings, metrics: p.Metrics, fencer: p.Fencer, silent: p.Silent, wake: make(chan struct{}, 1), asking: make(chan struct{}, 1)}
	// The first beat, here, so a start under a live instance's id stops.
	sent := ms.now()
	beat, err := ms.write(ctx)
	if err != nil {
		if errors.Is(err, ErrInstanceIDTaken) {
			return nil, fmt.Errorf("%w %q: give every instance its own idgen.node (AGENTRQ_NODE_ID), and its own cluster.instanceId (AGENTRQ_INSTANCE_ID) if one is set", ErrIDInUse, p.Self.ID)
		}
		return nil, fmt.Errorf("%w: %w", ErrFirstHeartbeat, err)
	}
	ms.started.Store(true)
	ms.last, ms.lastSent, ms.lastBack = beat, sent, ms.now()
	// A list without the row this start replaced may be on its way.
	ms.doubtLocked(sent, ms.unseen())
	// Fenced already, so it fires to no effect until a beat lands.
	ms.watchdog = time.AfterFunc(ms.t.FenceAfter, ms.lapse)
	ms.fenced.Store(true)
	ms.fencer.Fence()
	ms.metrics.FencedNow(true)
	return ms, nil
}

// serverSupported refuses a Postgres before 14, which has no
// idle_session_timeout: no instance could ever hold the members lock, and
// every one would stay fenced.
func serverSupported(version int) error {
	if version < 140000 {
		return fmt.Errorf("%w; this server is %d", ErrServerTooOld, version)
	}
	return nil
}

// write upserts this instance's row, unless another live instance holds it.
func (ms *membership) write(ctx context.Context) (entity.ClusterBeat, error) {
	row, err := ms.repo.Beat(ctx, mapper.FromClusterMemberEntityToClusterInstanceRowModel(ms.self, ms.draining.Load()), !ms.started.Load(), ms.t.Live)
	b := mapper.FromClusterBeatModelToClusterBeatEntity(row)
	if err != nil {
		return b, err
	}
	if !b.Changed {
		return b, ErrInstanceIDTaken
	}
	return b, nil
}

func (ms *membership) Members(ctx context.Context) (entity.ClusterMembers, error) {
	return ms.view(ctx, ms.t.Tick)
}

// view is Members, given up after limit.
func (ms *membership) view(ctx context.Context, limit time.Duration) (entity.ClusterMembers, error) {
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	v, err := ms.repo.View(ctx)
	return mapper.FromClusterMemberListsModelToClusterMembersEntity(v), err
}

func (ms *membership) Away() bool { return ms.away.Load() }

func (ms *membership) Instances(ctx context.Context) (entity.ClusterInstances, error) {
	ctx, cancel := context.WithTimeout(ctx, ms.t.Tick)
	defer cancel()
	v, err := ms.repo.Instances(ctx, ms.t.Live)
	return mapper.FromClusterInstancesSeenModelToClusterInstancesEntity(v), err
}
