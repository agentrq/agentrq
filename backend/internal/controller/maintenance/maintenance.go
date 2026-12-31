// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Package maintenance is maintenance mode: an admin switches it on, every
// server on the database follows within seconds, and nothing but an admin's
// own work is written until it is switched off, on this database or on a copy.
//
// It begins in two steps. While closing, each server refuses new requests,
// starts no job and finishes what it runs, for DrainLimit at most. Then the
// guards go on every table (repository/maintenance), and what is left waits,
// if it is a job, or is refused.
package maintenance

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	zlog "github.com/rs/zerolog/log"

	"github.com/agentrq/agentrq/backend/audit"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/writepass"
	mapper "github.com/agentrq/agentrq/backend/internal/mapper/model"
	repo "github.com/agentrq/agentrq/backend/internal/repository/maintenance"
	"github.com/agentrq/agentrq/backend/internal/service/recovery"
)

// MaxMessage is how many characters an admin's text may have.
const MaxMessage = 500

// The defaults of Params' times.
const (
	defaultPoll       = time.Second
	defaultSettle     = 4 * time.Second
	defaultDrainLimit = 30 * time.Second
	defaultGuardEvery = 10 * time.Second
	// A dump may hold the tables for hours, and each try holds up a table.
	defaultCleanEvery = time.Minute
	drainPoll         = 20 * time.Millisecond
)

type (
	// Controller is maintenance mode as this server has it.
	Controller interface {
		// Now is where it stands, as last read.
		Now() entity.Maintenance
		// Status is what an admin sees, read afresh.
		Status(ctx context.Context) (entity.MaintenanceStatus, error)
		// Start switches it on, Update changes what people are told and End
		// switches it off.
		Start(ctx context.Context, rq entity.MaintenanceRequest) error
		Update(ctx context.Context, rq entity.MaintenanceRequest) error
		End(ctx context.Context) error

		// Admit counts a request in until leave, or refuses it.
		Admit() (leave func(), ok bool)
		// Allow is dbconn.Gate: an admin's write passes, a request's is refused
		// once it is on, and a job's waits until it is over.
		Allow(ctx context.Context) (pass bool, done func(), err error)
		// Build runs a step of a server's start whose writes carry no mark and
		// cannot wait: they pass as an admin's. An earlier start of this same
		// release has made them, so they change nothing.
		Build(step func() error) error
		// Begin is writepass.Rounds: it waits until it is over.
		Begin(ctx context.Context) (end func(), ok bool)

		// Wait returns once it is over, this server stops or ctx ends.
		Wait(ctx context.Context)

		// Load reads where it stands, for a server that starts.
		Load(ctx context.Context) error
		// Follow keeps this server in step until ctx ends.
		Follow(ctx context.Context) <-chan struct{}
		// Stop refuses what waits, for a server that stops.
		Stop()
	}

	// Params are the controller's dependencies.
	Params struct {
		Repository repo.Repository
		// ID and Name are this server's.
		ID, Name string
		// Release names this release and its tables: see MayStart.
		Release string
		// Closing is called as it begins, on every server, and Ended once it
		// is over.
		Closing, Ended func()
		// Idle is whether nothing queued is left to do, and Flush writes what
		// is only in memory. Both only as it begins.
		Idle  func() bool
		Flush func()

		// How often the database is read, how long every server surely has
		// read it after, how long what runs may take, and how often a guard
		// that is missing is looked for, or one left over tried again. The
		// defaults when zero.
		Poll, Settle, DrainLimit, GuardEvery, CleanEvery time.Duration
	}

	controller struct {
		p    Params
		poke chan struct{}

		stop     chan struct{}
		stopOnce sync.Once

		mu  sync.Mutex
		now entity.Maintenance
		// held is whether writes with no pass are held here: from the moment
		// this server has finished what it ran.
		held bool
		// building is whether Build runs.
		building bool
		// over is closed when it ends; made when it begins.
		over chan struct{}
		// seen is when this server learned of the round.
		seen             time.Time
		requests, rounds int
		// writes are those let go that are not over.
		writes     int
		waitingFor string
		// problem is why the guards could not be put on, last time.
		problem string
		// left is whether guards may be left on the tables, which let
		// everything through, and cleaned when it was last tried to take them
		// off.
		left    bool
		cleaned time.Time
	}
)

// New returns the controller, for which it is off until Load.
func New(p Params) Controller {
	for d, or := range map[*time.Duration]time.Duration{&p.Poll: defaultPoll, &p.Settle: defaultSettle, &p.DrainLimit: defaultDrainLimit, &p.GuardEvery: defaultGuardEvery, &p.CleanEvery: defaultCleanEvery} {
		if *d == 0 {
			*d = or
		}
	}
	return &controller{p: p, poke: make(chan struct{}, 1), stop: make(chan struct{}), now: entity.Maintenance{Phase: entity.MaintenanceOff}, left: true}
}

// MayStart is whether the database is in maintenance, and an error for a
// server of another release than the one that switched it on: it would migrate
// a database that is being copied.
func MayStart(ctx context.Context, r repo.Repository, release string) (bool, error) {
	m, err := r.State(ctx)
	if err != nil || m.Phase == repo.PhaseOff {
		return false, err
	}
	if m.Release != release {
		return true, &otherRelease{was: m.Release, is: release}
	}
	return true, nil
}

func (c *controller) Now() entity.Maintenance {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *controller) Status(ctx context.Context) (entity.MaintenanceStatus, error) {
	m, err := c.p.Repository.State(ctx)
	if err != nil {
		return entity.MaintenanceStatus{}, err
	}
	out := entity.MaintenanceStatus{Maintenance: mapper.FromServerMaintenanceModelToEntity(m), Open: repo.Open}
	if !out.Active() {
		return out, nil
	}
	rows, err := c.p.Repository.Instances(ctx, m.Round)
	if err != nil {
		return out, err
	}
	out.Servers = mapper.FromServerMaintenanceInstanceModelsToEntities(rows)
	if out.Phase == entity.MaintenanceClosing {
		c.mu.Lock()
		out.WaitingFor, out.Problem = c.waitingFor, c.problem
		c.mu.Unlock()
		return out, nil
	}
	out.Unguarded, err = c.p.Repository.Unguarded(ctx)
	out.Quiet = err == nil && len(out.Unguarded) == 0
	return out, err
}

// checked is rq with its text trimmed, refused where it cannot be shown.
func checked(rq entity.MaintenanceRequest) (entity.MaintenanceRequest, error) {
	rq.Message = strings.TrimSpace(rq.Message)
	switch {
	case !utf8.ValidString(rq.Message) || strings.ContainsRune(rq.Message, 0):
		return rq, &entity.MaintenanceError{Message: "The text must be plain text."}
	case utf8.RuneCountInString(rq.Message) > MaxMessage:
		return rq, &entity.MaintenanceError{Message: "The text may have at most 500 characters."}
	}
	if rq.EndsAt != nil {
		at := rq.EndsAt.UTC().Truncate(time.Second)
		rq.EndsAt = &at
	}
	return rq, nil
}

func (c *controller) Start(ctx context.Context, rq entity.MaintenanceRequest) error {
	rq, err := checked(rq)
	if err != nil {
		return err
	}
	now := time.Now().UTC()
	m, err := c.p.Repository.Begin(ctx, mapper.FromMaintenanceEntityToServerMaintenanceModel(entity.Maintenance{
		Message: rq.Message, EndsAt: rq.EndsAt, StartedAt: &now, Release: c.p.Release,
	}))
	if errors.Is(err, repo.ErrPhase) {
		return &entity.MaintenanceError{Message: "Maintenance mode is on already."}
	}
	if err != nil {
		return err
	}
	e := audit.SuccessFromContext(ctx, audit.AdminMaintenanceStart).Int64("round", m.Round)
	if rq.EndsAt != nil {
		e = e.Time("ends_at", *rq.EndsAt)
	}
	e.Msg("maintenance mode switched on")
	c.apply(mapper.FromServerMaintenanceModelToEntity(m))
	return nil
}

func (c *controller) Update(ctx context.Context, rq entity.MaintenanceRequest) error {
	rq, err := checked(rq)
	if err != nil {
		return err
	}
	if err := c.p.Repository.Describe(ctx, rq.Message, rq.EndsAt); err != nil {
		return off(err)
	}
	audit.SuccessFromContext(ctx, audit.AdminMaintenanceUpdate).Msg("maintenance mode's text changed")
	c.look()
	return nil
}

func (c *controller) End(ctx context.Context) error {
	was, err := c.p.Repository.End(ctx)
	if err != nil {
		return off(err)
	}
	audit.SuccessFromContext(ctx, audit.AdminMaintenanceStop).Int64("round", was.Round).Msg("maintenance mode switched off")
	m := mapper.FromServerMaintenanceModelToEntity(was)
	m.Phase = entity.MaintenanceOff
	c.apply(m)
	return nil
}

// off names a change that found it off.
func off(err error) error {
	if errors.Is(err, repo.ErrPhase) {
		return &entity.MaintenanceError{Message: "Maintenance mode is off already."}
	}
	return err
}

func (c *controller) Admit() (func(), bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.now.Active() {
		return nil, false
	}
	c.requests++
	return sync.OnceFunc(func() { c.done(&c.requests) }), true
}

func (c *controller) done(n *int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	*n--
}

func (c *controller) Allow(ctx context.Context) (bool, func(), error) {
	if writepass.Admin(ctx) || writepass.Server(ctx) {
		return writepass.Admin(ctx), func() {}, nil
	}
	for {
		c.mu.Lock()
		held, over, building := c.held, c.over, c.building
		if !held {
			c.writes++
		}
		c.mu.Unlock()
		if !held {
			return false, sync.OnceFunc(func() { c.done(&c.writes) }), nil
		}
		if writepass.Request(ctx) {
			return false, nil, entity.ErrMaintenance
		}
		if building {
			return true, func() {}, nil
		}
		select {
		case <-over:
		case <-c.stop:
			return false, nil, entity.ErrMaintenance
		case <-ctx.Done():
			return false, nil, ctx.Err()
		}
	}
}

func (c *controller) Build(step func() error) error {
	c.setBuilding(true)
	defer c.setBuilding(false)
	return step()
}

func (c *controller) setBuilding(on bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.building = on
}

func (c *controller) Begin(ctx context.Context) (func(), bool) {
	for {
		if ctx.Err() != nil {
			return nil, false
		}
		c.mu.Lock()
		if !c.now.Active() {
			c.rounds++
			c.mu.Unlock()
			return sync.OnceFunc(func() { c.done(&c.rounds) }), true
		}
		over := c.over
		c.mu.Unlock()
		if !c.until(ctx, over) {
			return nil, false
		}
	}
}

// until waits for over, and is false where the server stops or ctx ends first.
func (c *controller) until(ctx context.Context, over <-chan struct{}) bool {
	select {
	case <-over:
		return true
	case <-c.stop:
	case <-ctx.Done():
	}
	return false
}

func (c *controller) Wait(ctx context.Context) {
	c.mu.Lock()
	active, over := c.now.Active(), c.over
	c.mu.Unlock()
	if active {
		c.until(ctx, over)
	}
}

func (c *controller) Stop() { c.stopOnce.Do(func() { close(c.stop) }) }

func (c *controller) Load(ctx context.Context) error {
	m, err := c.p.Repository.State(ctx)
	if err != nil {
		return err
	}
	c.apply(mapper.FromServerMaintenanceModelToEntity(m))
	return nil
}

// apply takes this server to where m says it stands.
func (c *controller) apply(m entity.Maintenance) {
	c.mu.Lock()
	was := c.now
	if m.Round < was.Round {
		// Read before a change this server made itself.
		c.mu.Unlock()
		return
	}
	if was.Active() && m.Round == was.Round && m.Phase == entity.MaintenanceClosing && was.Phase == entity.MaintenanceOn ||
		!was.Active() && m.Active() && m.Round == was.Round && was.Round != 0 {
		// The same, within a round, which never goes back.
		c.mu.Unlock()
		return
	}
	c.now = m
	begins := m.Active() && (!was.Active() || m.Round != was.Round)
	ends := was.Active() && (!m.Active() || m.Round != was.Round)
	if ends {
		c.held, c.left, c.waitingFor, c.problem, c.cleaned = false, true, "", "", time.Time{}
		close(c.over)
		c.over = nil
	}
	if begins {
		c.over, c.seen = make(chan struct{}), time.Now()
	}
	if m.Phase == entity.MaintenanceOn {
		c.held = true
	}
	over := c.over
	c.mu.Unlock()

	if ends {
		zlog.Info().Int64("round", was.Round).Msg("maintenance: over, everything goes on")
		if !m.Active() {
			c.p.Ended()
		}
	}
	if begins {
		zlog.Info().Int64("round", m.Round).Str("phase", m.Phase).Msg("maintenance: begun, only admins are served")
		// Beside the rest: a link may take seconds to close, and the others
		// would put the guards on meanwhile, not knowing of this server.
		closed := make(chan struct{})
		recovery.Go("maintenance: closing the links", func() { defer close(closed); c.p.Closing() })
		if m.Phase == entity.MaintenanceClosing {
			recovery.Go("maintenance: finishing what runs", func() { c.drain(m.Round, over, closed) })
		}
	}
	// Never for what did not change: Follow comes here on every look.
	if begins || ends || m.Phase != was.Phase {
		c.look()
	}
}

func (c *controller) look() {
	select {
	case c.poke <- struct{}{}:
	default:
	}
}

// drain waits for what this server runs, and says when it has finished. Past
// DrainLimit what still runs is held at its next write.
func (c *controller) drain(round int64, over, closed <-chan struct{}) {
	ctx, cancel := context.WithTimeout(context.Background(), c.p.DrainLimit)
	defer cancel()
	if err := c.p.Repository.Arrive(ctx, mapper.ToServerMaintenanceInstanceModel(c.p.ID, c.p.Name, round)); err != nil {
		zlog.Warn().Err(err).Msg("maintenance: could not note that this server has seen it")
	}
	tick := time.NewTicker(drainPoll)
	defer tick.Stop()
	for !c.finished(closed) {
		select {
		case <-over:
			return
		case <-c.stop:
			return
		case <-ctx.Done():
			// Held, its writer would drop what waits to be written.
			c.p.Flush()
			c.mu.Lock()
			zlog.Warn().Int("requests", c.requests).Int("jobs", c.rounds).Msg("maintenance: not everything finished in time; what is left is held at its next write")
			if c.now.Round == round && c.now.Active() {
				c.held = true
			}
			c.mu.Unlock()
			return
		case <-tick.C:
		}
	}
	c.p.Flush()
	c.mu.Lock()
	mine := c.now.Round == round && c.now.Active()
	if mine {
		c.held = true
	}
	c.mu.Unlock()
	if !mine || !c.written(ctx, over) {
		return
	}
	if err := c.p.Repository.Drained(context.WithoutCancel(ctx), c.p.ID, round); err != nil {
		zlog.Warn().Err(err).Msg("maintenance: could not note that this server has finished")
	}
	c.look()
}

// written waits for the writes let go before they were held, which the guards
// would fail: SQLite may have one wait seconds for its lock.
func (c *controller) written(ctx context.Context, over <-chan struct{}) bool {
	tick := time.NewTicker(time.Millisecond)
	defer tick.Stop()
	for {
		c.mu.Lock()
		left := c.writes
		c.mu.Unlock()
		if left == 0 {
			return true
		}
		select {
		case <-tick.C:
		case <-over:
			return false
		case <-c.stop:
			return false
		case <-ctx.Done():
			return false
		}
	}
}

func (c *controller) finished(closed <-chan struct{}) bool {
	select {
	case <-closed:
	default:
		return false
	}
	c.mu.Lock()
	busy := c.requests + c.rounds
	c.mu.Unlock()
	return busy == 0 && c.p.Idle()
}

func (c *controller) Follow(ctx context.Context) <-chan struct{} {
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer recovery.Log("maintenance: following it")
		tick := time.NewTicker(c.p.Poll)
		defer tick.Stop()
		var looked time.Time
		away := false
		for {
			if err := c.step(ctx, &looked); err != nil && ctx.Err() == nil {
				if !away {
					zlog.Warn().Err(err).Msg("maintenance: could not follow it; tried again every second")
				}
				away = true
			} else {
				away = false
			}
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
			case <-c.poke:
			}
		}
	}()
	return done
}

// step reads where it stands and does what is next; any server may, and a
// step made twice is made once.
func (c *controller) step(ctx context.Context, looked *time.Time) (err error) {
	defer recovery.Log("maintenance: following it")
	m, err := c.p.Repository.State(ctx)
	if err != nil {
		return err
	}
	c.apply(mapper.FromServerMaintenanceModelToEntity(m))
	c.mu.Lock()
	since, left := time.Since(c.seen), c.left && time.Since(c.cleaned) >= c.p.CleanEvery
	c.mu.Unlock()
	switch m.Phase {
	case repo.PhaseClosing:
		return c.shut(ctx, m.Round, since)
	case repo.PhaseOn:
		if time.Since(*looked) < c.p.GuardEvery {
			return nil
		}
		*looked = time.Now()
		return quietly(c.p.Repository.Reguard(ctx))
	}
	if !left {
		return nil
	}
	clean, err := c.p.Repository.Clean(ctx)
	c.mu.Lock()
	c.left, c.cleaned = !clean, time.Now()
	c.mu.Unlock()
	return quietly(err)
}

// shut puts the guards on once every server has finished what it ran, or has
// had its time.
func (c *controller) shut(ctx context.Context, round int64, since time.Duration) error {
	if since < c.p.Settle {
		return nil
	}
	if since < c.p.DrainLimit+c.p.Settle {
		rows, err := c.p.Repository.Instances(ctx, round)
		if err != nil {
			return err
		}
		if slices.ContainsFunc(mapper.FromServerMaintenanceInstanceModelsToEntities(rows), func(s entity.MaintenanceServer) bool { return !s.Drained }) {
			return nil
		}
	}
	err := c.p.Repository.Shut(ctx, round)
	busy, problem := "", ""
	switch {
	case errors.Is(err, repo.ErrBusy):
		busy = strings.TrimPrefix(err.Error(), repo.ErrBusy.Error()+": ")
		err = nil
	case quietly(err) != nil:
		problem = strings.TrimPrefix(err.Error(), "maintenance: ")
	}
	c.mu.Lock()
	c.waitingFor, c.problem = busy, problem
	c.mu.Unlock()
	if err == nil {
		c.look()
	}
	return quietly(err)
}

// quietly is err but for a step another server, or an admin, was ahead of.
func quietly(err error) error {
	if errors.Is(err, repo.ErrPhase) {
		return nil
	}
	return err
}
