// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package teams

import (
	"context"
	"fmt"
	"sync"
	"time"

	zlog "github.com/rs/zerolog/log"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/addons/teams/teamentity"
	"github.com/agentrq/agentrq/backend/addons/teams/teamlive"
	"github.com/agentrq/agentrq/backend/addons/teams/teamrepo"
	"github.com/agentrq/agentrq/backend/audit"
)

// invitationSweep is how often expired team invitations are counted.
const invitationSweep = time.Hour

// expiredInvitationCounter counts the invitations that expired since its
// last count.
type expiredInvitationCounter interface {
	CountExpiredInvitations(ctx context.Context) (int, error)
}

// startStore is what a start reads and records of its own.
type startStore interface {
	teamlive.Repository
	LastStart(ctx context.Context) (time.Time, bool, error)
	MarkStart(ctx context.Context, at time.Time) error
	MoveWorkspaceIDs(ctx context.Context, resets []addon.WorkspaceIDReset) error
	SharedWorkspaceOwners(ctx context.Context) ([]int64, error)
}

var _ startStore = (*teamrepo.Repo)(nil)

// worker is the add-on's work while the server runs: its catch-up at start,
// the fan-out of task changes to teammates' open pages, and the invitation
// expiry sweep.
type worker struct {
	h     addon.Host
	store startStore
	teams expiredInvitationCounter
	live  teamlive.Live
	sweep time.Duration
	now   func() time.Time
	wg    sync.WaitGroup
}

// start catches up, then follows the server's events and sweeps the
// invitations until ctx ends.
func (w *worker) start(ctx context.Context) error {
	if err := w.catchUp(ctx); err != nil {
		return err
	}
	events, err := w.h.Events(ctx)
	if err != nil {
		return fmt.Errorf("follow the server's events: %w", err)
	}
	w.wg.Add(2)
	go func() {
		defer w.wg.Done()
		teamlive.Run(ctx, w.store, w.live, events)
	}()
	go func() {
		defer w.wg.Done()
		sweepInvitations(ctx, w.teams, w.sweep)
	}()
	return nil
}

// stop waits for the work start began, which ends with its context, within
// ctx.
func (w *worker) stop(ctx context.Context) error {
	done := make(chan struct{})
	go func() {
		w.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// catchUp brings the team rows up to what the server did while Teams could
// not hear of it, then records the start. Its hooks run while Teams is off
// too, so only a server that ran without Teams linked reset a workspace's id
// without moving its team rows: a start moves them by the reset log, since
// the last start, or the whole log at the first, as Teams' tables may be
// older than its first start; moving a row moved already changes nothing.
// The first start also marks the Git Sync of every account with a shared
// workspace changed, so each push sends what Teams now gives it, as a push
// sends only what changed since the last.
func (w *worker) catchUp(ctx context.Context) error {
	began := w.now()
	since, started, err := w.store.LastStart(ctx)
	if err != nil {
		return fmt.Errorf("read the last start: %w", err)
	}
	resets, err := w.h.WorkspaceIDResets(ctx, since)
	if err != nil {
		return fmt.Errorf("read the workspace id resets: %w", err)
	}
	if err := w.store.MoveWorkspaceIDs(ctx, resets); err != nil {
		return fmt.Errorf("move the team rows by the workspace id resets: %w", err)
	}
	if !started {
		owners, err := w.store.SharedWorkspaceOwners(ctx)
		if err != nil {
			return fmt.Errorf("list the shared workspaces' owners: %w", err)
		}
		for _, uid := range owners {
			w.h.GitSyncChanged(ctx, uid)
		}
	}
	// Recorded last: a start that fails before it does it all again, and
	// neither step minds that.
	if err := w.store.MarkStart(ctx, began); err != nil {
		return fmt.Errorf("record the start: %w", err)
	}
	return nil
}

// sweepInvitations counts expired team invitations every interval until ctx
// is done. An expiry happens to no request, so this is its only telemetry;
// every instance sweeps, and the mark keeps each counted once.
func sweepInvitations(ctx context.Context, c expiredInvitationCounter, interval time.Duration) {
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			n, err := c.CountExpiredInvitations(ctx)
			if err != nil {
				zlog.Warn().Err(err).Int("counted", n).Msg("team invitation expiry sweep failed")
			}
			// What was marked is marked, failed run or not.
			if n > 0 {
				audit.SuccessFromContext(ctx, teamentity.AuditTeamInvitationExpire).Int("expired", n).Msg("team invitations expired")
			}
		}
	}
}
