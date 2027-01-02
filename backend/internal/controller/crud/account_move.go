// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"context"
	"crypto/rand"
	"errors"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/mustafaturan/monoflake"
	zlog "github.com/rs/zerolog/log"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/audit"
	"github.com/agentrq/agentrq/backend/internal/controller/addonread"
	"github.com/agentrq/agentrq/backend/internal/controller/machine"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/rootaccount"
	"github.com/agentrq/agentrq/backend/internal/data/writepass"
	mapper "github.com/agentrq/agentrq/backend/internal/mapper/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/agentrq/agentrq/backend/internal/service/recovery"
)

// AccountMoveController gives everything of an account to another one.
type AccountMoveController interface {
	// MoveAccount begins it, and answers once nothing keeps it from going on:
	// the agents are then stopped, and all moved, in the background.
	MoveAccount(ctx context.Context, req entity.MoveAccountRequest, allowed base.AccountCheck, asks MoveAsks) error
	AccountMove(ctx context.Context, userID int64) (entity.AccountMove, error)
	// AccountMerges are the workspaces that a move of from to to would merge.
	AccountMerges(ctx context.Context, from, to int64, apart base.MergesApart) ([]entity.WorkspaceMerge, error)
	// StartAccountMoves runs them until ctx ends, and what other servers left.
	StartAccountMoves(ctx context.Context)
}

// SupervisorUsed is whether an add-on keeps something on a workspace.
type SupervisorUsed = func(tx base.Tx, workspaceID int64) (bool, error)

// MoveAsks is what a move asks the add-on that began it: whether it keeps
// something on a supervisor, and which workspaces not to merge, nil for none.
type MoveAsks struct {
	Used  SupervisorUsed
	Apart base.MergesApart
}

// moveTimes are how long the steps of a move take; a test has its own.
type moveTimes struct {
	// hold is how long an account stays held by a server that died.
	hold time.Duration
	// stop is how long its agents are waited for, asked every so often.
	stop, ask time.Duration
	// follow is how often a server looks for rows another left.
	follow time.Duration
}

var defaultMoveTimes = moveTimes{hold: time.Minute, stop: 3 * time.Minute, ask: time.Second, follow: 30 * time.Second}

func (c *controller) AccountMerges(ctx context.Context, from, to int64, apart base.MergesApart) ([]entity.WorkspaceMerge, error) {
	if from <= 0 || to <= 0 {
		return nil, errInvalidAccount
	}
	merges, err := c.repository.AccountMerges(ctx, from, to, apart)
	if err != nil {
		return nil, whyNotMoved(err)
	}
	return mapper.FromWorkspaceMergeModelsToWorkspaceMergeEntities(merges), nil
}

func (c *controller) MoveAccount(ctx context.Context, req entity.MoveAccountRequest, allowed base.AccountCheck, asks MoveAsks) error {
	switch {
	case allowed == nil || asks.Used == nil:
		return errNoCheck
	case req.UserID <= 0 || req.ToUserID <= 0:
		return errInvalidAccount
	case req.UserID == rootaccount.ID || req.ToUserID == rootaccount.ID:
		return entity.ErrMoveRoot
	case req.UserID == req.ToUserID:
		return entity.ErrMoveToItself
	}
	req.SupervisorName = strings.TrimSpace(req.SupervisorName)
	if n := utf8.RuneCountInString(req.SupervisorName); n == 0 || n > maxWorkspaceNameRunes || req.SupervisorName == entity.SupervisorWorkspaceName {
		return errSupervisorName
	}
	m := mapper.FromMoveAccountRequestEntityToAccountMoveRequestModel(req, rand.Text(), asks.Apart, c.idgen.NextID)
	if err := c.repository.HoldAccountMove(ctx, m, time.Now().Add(c.moveTimes.hold), allowed); err != nil {
		return whyNotMoved(err)
	}
	auditedFor(ctx, audit.AccountMoveStart, m.UserID).Str("addon", req.By).Str("to_account_id", monoflake.ID(m.ToUserID).String()).Msg("account move started")
	c.detach(func() { c.moveAccount(context.WithoutCancel(ctx), req, m.Holder, allowed, asks) })
	return nil
}

// whyNotMoved is err as a person reads it, where it is one of a move.
func whyNotMoved(err error) error {
	for from, to := range map[error]error{
		base.ErrImportRunning: entity.ErrMoveImportRunning, base.ErrExportRunning: entity.ErrMoveExportRunning,
		base.ErrAgentRunning:  entity.ErrMoveAgentStarted,
		base.ErrMergesChanged: entity.ErrMergesChanged, base.ErrMergeNotKnown: entity.ErrMergeNotKnown,
		base.ErrOlderServer: entity.ErrMoveOlderServer, base.ErrMoveLost: entity.ErrMoveInterrupted,
	} {
		if errors.Is(err, from) {
			return to
		}
	}
	return err
}

const (
	errMoveDidNotEnd  err = "the move did not end"
	errSupervisorName err = "the other supervisor needs a name of its own, of at most 128 characters"
)

// moveAccount stops the agents of a held account and moves it. One that fails
// has moved nothing, and its row says why.
func (c *controller) moveAccount(ctx context.Context, req entity.MoveAccountRequest, holder string, allowed base.AccountCheck, asks MoveAsks) {
	m := mapper.FromMoveAccountRequestEntityToAccountMoveRequestModel(req, holder, asks.Apart, c.idgen.NextID)
	defer recovery.Log("accounts: moving an account")
	var failed error = errMoveDidNotEnd // what a panic leaves
	defer func() {
		if failed == nil {
			return
		}
		why := "Something went wrong, and nothing was moved. Try again"
		if said := (*entity.MoveError)(nil); errors.As(whyNotMoved(failed), &said) {
			why = said.Message
		} else {
			zlog.Error().Err(failed).Str("user_id", monoflake.ID(m.UserID).String()).Msg("Could not move an account")
		}
		if err := c.repository.ReleaseAccountMove(ctx, m.UserID, m.Holder, why); err != nil {
			zlog.Warn().Err(err).Str("user_id", monoflake.ID(m.UserID).String()).Msg("Could not say why an account was not moved")
		}
	}()
	if failed = c.stopForMove(ctx, req, holder); failed != nil {
		return
	}
	end, ok := writepass.Begin(c.movesCtx(ctx))
	if !ok {
		failed = base.ErrMoveLost
		return
	}
	moved, err := c.repository.MoveAccount(ctx, m, time.Now().Add(-machine.OnlineThreshold), allowed, asks.Used)
	end()
	if failed = err; err != nil {
		return
	}
	if moved.GitLab != nil {
		c.revokeGitLab(ctx, *moved.GitLab)
	}
	// Once the links are gone, so a token that a link which stays shares is kept.
	if c.slackLinks != nil {
		for _, l := range moved.SlackLinks {
			c.slackLinks.EndReplaced(ctx, mapper.FromSlackWorkspaceLinkModelToSlackLinkEntity(l))
		}
	}
	c.tellAccountMoved(ctx, req, mapper.FromMovedAccountModelToMovedAccountEntity(moved))
	select {
	case c.movesNotify <- struct{}{}:
	default:
	}
}

// movesCtx ends with the server, or when this one runs no jobs never.
func (c *controller) movesCtx(ctx context.Context) context.Context {
	if jobs := c.movesRun.Load(); jobs != nil {
		return *jobs
	}
	return ctx
}

// stopForMove asks the agents of the account, and of the workspaces it takes
// in, to stop until none runs on a machine that is there, and holds the account
// meanwhile. What one that is away was running is stopped once it is back: its
// row goes along, marked.
func (c *controller) stopForMove(ctx context.Context, req entity.MoveAccountRequest, holder string) error {
	jobs := c.movesCtx(ctx)
	var takenIn []int64
	for _, p := range req.Merges {
		takenIn = append(takenIn, p.OtherID)
	}
	asked := map[int64]bool{}
	for until := time.Now().Add(c.moveTimes.stop); ; {
		end, ok := writepass.Begin(jobs)
		if !ok {
			return base.ErrMoveLost
		}
		if err := c.repository.KeepAccountMove(ctx, req.UserID, holder, time.Now().Add(c.moveTimes.hold)); err != nil {
			end()
			return err
		}
		agents, err := c.repository.StopAccountAgents(ctx, req.UserID, takenIn)
		end()
		if err != nil {
			return err
		}
		there := time.Now().Add(-machine.OnlineThreshold)
		var machines []string
		for _, a := range agents {
			if a.LastSeenAt == nil || !a.LastSeenAt.After(there) {
				continue
			}
			if !slices.Contains(machines, a.MachineName) {
				machines = append(machines, a.MachineName)
			}
			// A machine another server holds is told there, at its next heartbeat.
			if !asked[a.SessionID] && machine.KillSession(c.machines, a.MachineID, monoflake.ID(a.SessionID).String()) == nil {
				asked[a.SessionID] = true
			}
		}
		if len(machines) == 0 {
			return nil
		}
		if time.Now().After(until) {
			slices.Sort(machines)
			return &entity.MoveError{Message: "An agent did not stop on " + strings.Join(machines, ", ") + ", so nothing was moved. Stop it there, or turn that machine off, then try again"}
		}
		select {
		case <-jobs.Done():
			return base.ErrMoveLost
		case <-time.After(c.moveTimes.ask):
		}
	}
}

// tellAccountMoved has everything outside the database let go of the account
// that was left. It has moved already.
func (c *controller) tellAccountMoved(ctx context.Context, m entity.MoveAccountRequest, moved entity.MovedAccount) {
	auditedFor(ctx, audit.AccountMove, m.UserID).Str("addon", m.By).Str("to_account_id", monoflake.ID(m.ToUserID).String()).
		Int("workspaces", len(moved.WorkspaceIDs)).Int("machines", len(moved.MachineIDs)).Int("renamed", moved.Renamed).Int("merged", len(moved.Merged)).
		Str("deleted_workspace_id", idOrNone(moved.DeletedWorkspaceID)).Str("renamed_workspace_id", idOrNone(moved.RenamedWorkspaceID)).
		Msg("account moved to another")
	// A connection made for the account that was left ends by itself at its next
	// heartbeat, on whichever server it is; here at once, as its agents have
	// stopped, and a later drop would end the connection made since.
	if c.machines != nil {
		for _, id := range moved.MachineIDs {
			c.machines.Drop(id)
		}
	}
	if c.machineGone != nil {
		for _, id := range moved.MachineIDs {
			c.machineGone(id)
		}
	}
	tell := func(action entity.Action, workspaceID, account int64) {
		c.emitEvent(ctx, entity.CRUDEvent{
			Action: action, WorkspaceID: workspaceID, UserID: account,
			ResourceType: entity.ResourceWorkspace, ResourceID: workspaceID, Actor: entity.ActorHuman, NotStored: true,
		})
	}
	for _, id := range moved.WorkspaceIDs {
		tell(entity.ActionWorkspaceMove, id, m.UserID)
		tell(entity.ActionWorkspaceMove, id, m.ToUserID)
	}
	for _, p := range moved.Merged {
		auditedFor(ctx, audit.WorkspaceMerge, m.ToUserID).Str("addon", m.By).Str("workspace_id", monoflake.ID(p.WorkspaceID).String()).
			Str("merged_workspace_id", monoflake.ID(p.OtherID).String()).Msg("workspace merged into another")
		tell(entity.ActionWorkspaceDelete, p.OtherID, m.ToUserID)
	}
	// What an agent there works with read the parent once, as it connected.
	for _, id := range moved.Forks {
		tell(entity.ActionWorkspaceMove, id, m.ToUserID)
	}
	if moved.DeletedWorkspaceID != 0 {
		tell(entity.ActionWorkspaceDelete, moved.DeletedWorkspaceID, m.ToUserID)
	}
	if moved.RenamedWorkspaceID != 0 {
		// Its agents had the whole account's tools.
		tell(entity.ActionWorkspaceMove, moved.RenamedWorkspaceID, m.ToUserID)
	}
	c.GitSyncChanged(ctx, m.ToUserID)
}

func idOrNone(id int64) string {
	if id == 0 {
		return ""
	}
	return monoflake.ID(id).String()
}

func (c *controller) AccountMove(ctx context.Context, userID int64) (entity.AccountMove, error) {
	m, err := c.repository.GetAccountMove(ctx, userID)
	if errors.Is(err, base.ErrNotFound) {
		return entity.AccountMove{}, nil
	}
	if err != nil {
		return entity.AccountMove{}, err
	}
	out := entity.AccountMove{State: entity.AccountMoveStopping, ToUserID: m.ToUserID}
	switch {
	case m.MovedAt != nil:
		out.State = entity.AccountMoveMoved
	case m.Failed != "":
		out.State, out.Why = entity.AccountMoveFailed, m.Failed
	case !m.HeldUntil.After(time.Now()):
		out.State, out.Why = entity.AccountMoveFailed, entity.ErrMoveInterrupted.Message
	}
	return out, nil
}

func (c *controller) StartAccountMoves(ctx context.Context) {
	c.movesRun.Store(&ctx)
	c.workers.Go(func() {
		defer recovery.Log("accounts: following the moves")
		for {
			c.followMoves(ctx)
			c.followSkillFiles(ctx)
			select {
			case <-ctx.Done():
				return
			case <-c.movesNotify:
			case <-time.After(c.moveTimes.follow):
			}
		}
	})
}

// followMoves has what moved accounts left behind follow them. One that fails
// is tried again at the next round.
func (c *controller) followMoves(ctx context.Context) {
	defer recovery.Log("accounts: what follows a moved account")
	end, ok := writepass.Begin(ctx)
	if !ok {
		return
	}
	defer end()
	moved, err := c.repository.ListFollowing(ctx)
	if err != nil {
		zlog.Warn().Err(err).Msg("Could not read the accounts that moved")
	}
	for _, id := range moved {
		if _, err := c.repository.FollowAccountMove(ctx, id); err != nil && ctx.Err() == nil {
			zlog.Warn().Err(err).Str("user_id", monoflake.ID(id).String()).Msg("Could not have everything follow a moved account; tried again")
		}
	}
}

// AddOnMoveAccount is Host.MoveAccount of the add-on by, and AddOnAccountMove
// Host.AccountMove, of the controller c answers.
func AddOnMoveAccount(c func() AccountMoveController, by string) func(context.Context, addon.AccountMove, base.AccountCheck) error {
	return func(ctx context.Context, m addon.AccountMove, allowed base.AccountCheck) error {
		used := m.SupervisorUsed
		if used == nil {
			used = func(base.Tx, int64) (bool, error) { return false, nil }
		}
		return asAddOn(allowed, func(check base.AccountCheck) error {
			return c().MoveAccount(ctx, entity.MoveAccountRequest{UserID: m.FromUserID, ToUserID: m.ToUserID, SupervisorName: m.SupervisorName, OnePerson: m.OnePerson, By: by,
				Merges: addonread.FromAddOnMergesToEntities(m.Merges)}, check, MoveAsks{Used: used, Apart: apartOf(m)})
		})
	}
}

// apartOf is the add-on's Apart, asked of the merges as it knows them.
func apartOf(m addon.AccountMove) base.MergesApart {
	if m.Apart == nil {
		return nil
	}
	return mapper.FromMergesApartOfEntitiesToMergesApartModel(func(tx base.Tx, merges []entity.WorkspaceMerge) ([]int64, error) {
		return m.Apart(tx, addonread.FromEntityMergesToAddOn(merges))
	})
}

// AddOnAccountMerges is Host.AccountMerges, of the controller c answers.
func AddOnAccountMerges(c func() AccountMoveController) func(context.Context, addon.AccountMove) ([]addon.WorkspaceMerge, error) {
	return func(ctx context.Context, m addon.AccountMove) ([]addon.WorkspaceMerge, error) {
		merges, err := c().AccountMerges(ctx, m.FromUserID, m.ToUserID, apartOf(m))
		if err != nil {
			return nil, addonread.Error(err)
		}
		return addonread.FromEntityMergesToAddOn(merges), nil
	}
}

func AddOnAccountMove(c func() AccountMoveController) func(context.Context, int64) (addon.AccountMoveStatus, error) {
	return func(ctx context.Context, userID int64) (addon.AccountMoveStatus, error) {
		m, err := c().AccountMove(ctx, userID)
		if err != nil {
			return addon.AccountMoveStatus{}, addonread.Error(err)
		}
		return addon.AccountMoveStatus{State: string(m.State), ToUserID: m.ToUserID, Why: m.Why}, nil
	}
}
