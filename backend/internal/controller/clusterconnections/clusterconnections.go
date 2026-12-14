// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Package clusterconnections counts the agent streams open on every
// instance, in cluster mode: each instance writes its own count to the
// shared database, and a count sums the fresh ones.
package clusterconnections

import (
	"context"
	"sync"
	"time"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	mapper "github.com/agentrq/agentrq/backend/internal/mapper/model"
	zlog "github.com/rs/zerolog/log"
)

const (
	// WriteEvery is how often an instance writes its count, unless
	// Params.Every says otherwise.
	WriteEvery = 15 * time.Second
	// FreshFor is how long a count is summed after it was written: three
	// writes, so one late or failed write does not leave an instance out.
	FreshFor = 45 * time.Second
	// ForgetAfter is when a count is no longer listed as missing, and is
	// pruned: its instance is gone without a clean shutdown.
	ForgetAfter = 10 * time.Minute
	// writeTimeout bounds one write, or the delete at Stop, so a hung
	// database delays the next tick rather than stopping them.
	writeTimeout = 10 * time.Second
)

// The operations and results counts are observed under.
const (
	OpWrite  = "write"
	OpRead   = "read"
	OpDelete = "delete"
	OpPrune  = "prune"

	ResultOK    = "ok"
	ResultError = "error"
)

// Controller counts across the cluster.
type Controller interface {
	Count(ctx context.Context) entity.ClusterConnections
}

// Store is where every instance's count is kept: base.Repository.
type Store interface {
	SaveClusterStreamCount(ctx context.Context, row model.ClusterStreamCount) error
	DeleteClusterStreamCount(ctx context.Context, instanceID string) error
	DeleteClusterStreamCountsOlderThan(ctx context.Context, age time.Duration) error
	// ListClusterStreamCounts answers the database's clock with the rows:
	// updated_at is that clock, as instances' may disagree.
	ListClusterStreamCounts(ctx context.Context) ([]model.ClusterStreamCount, time.Time, error)
}

// Params sets up Counts.
type Params struct {
	InstanceID string
	Store      Store
	// Local is this instance's own count, by base62 user id: what it writes,
	// and what Count answers when the database cannot be read.
	Local func() map[string]int
	// Observe, if set, is told of every write, prune, read and delete, and
	// its result.
	Observe func(op, result string)
	// Every is how often the count is written; WriteEvery when 0.
	Every time.Duration
}

// Counts writes this instance's count, from Start until Stop, and sums
// every instance's.
type Counts struct {
	p       Params
	stop    chan struct{}
	stopped sync.Once
	wg      sync.WaitGroup
}

// New returns the Counts of p; nothing is written before Start.
func New(p Params) *Counts {
	if p.Observe == nil {
		p.Observe = func(string, string) {}
	}
	if p.Every == 0 {
		p.Every = WriteEvery
	}
	return &Counts{p: p, stop: make(chan struct{})}
}

// Start writes this instance's count now, then every Every until Stop,
// off any request. A failed write is counted and logged, and the next tick
// writes again.
func (c *Counts) Start() {
	c.write()
	ticker := time.NewTicker(c.p.Every)
	c.wg.Add(1)
	go func() {
		defer c.wg.Done()
		defer ticker.Stop()
		for {
			select {
			case <-c.stop:
				return
			case <-ticker.C:
				c.write()
			}
		}
	}()
}

func (c *Counts) write() {
	ctx, cancel := context.WithTimeout(context.Background(), writeTimeout)
	defer cancel()
	row := mapper.FromConnectionsByUserToClusterStreamCountModel(c.p.InstanceID, c.p.Local())
	c.observe(OpWrite, c.p.Store.SaveClusterStreamCount(ctx, row))
	c.observe(OpPrune, c.p.Store.DeleteClusterStreamCountsOlderThan(ctx, ForgetAfter))
}

// Stop ends the writes, waiting for one in flight, then deletes this
// instance's count, so it is not listed as missing once it is gone. The
// delete has a timeout of its own: shutdown may have spent ctx draining.
// Only the first call does anything.
func (c *Counts) Stop(ctx context.Context) {
	c.stopped.Do(func() {
		close(c.stop)
		c.wg.Wait()
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), writeTimeout)
		defer cancel()
		c.observe(OpDelete, c.p.Store.DeleteClusterStreamCount(ctx, c.p.InstanceID))
	})
}

// Count never fails: it sums the counts written within FreshFor, by the
// database's clock, and lists the instances whose count is older, or
// unreadable, as missing; one older than ForgetAfter is gone, and left out.
// If the database cannot be read, it is this instance's own count, marked
// partial.
func (c *Counts) Count(ctx context.Context) entity.ClusterConnections {
	rows, now, err := c.p.Store.ListClusterStreamCounts(ctx)
	c.observe(OpRead, err)
	if err != nil {
		return entity.ClusterConnections{ByUser: c.p.Local(), Instances: []string{c.p.InstanceID}, Missing: []string{}, Partial: true}
	}
	out := entity.ClusterConnections{ByUser: map[string]int{}, Instances: []string{}, Missing: []string{}}
	oldest, gone := now.Add(-FreshFor), now.Add(-ForgetAfter)
	for _, row := range rows {
		if row.UpdatedAt.Before(gone) {
			continue
		}
		byUser, ok := mapper.FromClusterStreamCountModelToConnectionsByUser(row)
		if !ok || row.UpdatedAt.Before(oldest) {
			out.Missing = append(out.Missing, row.InstanceID)
			continue
		}
		out.Instances = append(out.Instances, row.InstanceID)
		for userID, n := range byUser {
			out.ByUser[userID] += n
		}
	}
	out.Partial = len(out.Missing) > 0
	return out
}

func (c *Counts) observe(op string, err error) {
	if err != nil {
		zlog.Warn().Err(err).Str("op", op).Msg("[cluster] agent stream counts")
		c.p.Observe(op, ResultError)
		return
	}
	c.p.Observe(op, ResultOK)
}
