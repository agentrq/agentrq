// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"path"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/audit"
	"github.com/agentrq/agentrq/backend/internal/data/column"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/data/writepass"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/agentrq/agentrq/backend/internal/service/githubapp"
	"github.com/agentrq/agentrq/backend/internal/service/gitsync"
	"github.com/agentrq/agentrq/backend/internal/service/recovery"
	"github.com/agentrq/agentrq/backend/internal/service/skill"
	"github.com/mustafaturan/fq"
	"github.com/mustafaturan/monoflake"
	zlog "github.com/rs/zerolog/log"
)

const (
	// DefaultGitSyncBranch is the branch a git sync pushes to when none is
	// named.
	DefaultGitSyncBranch = "agentrq"
	// gitSyncWorkers push the queued accounts, each waiting gitSyncDelay
	// first so that a burst of saves is one commit. An idle worker looks
	// at the queue again every gitSyncPoll, or when an account is queued.
	gitSyncWorkers = 8
	gitSyncDelay   = 3 * time.Second
	gitSyncPoll    = time.Second
	gitSyncQueueID = uint8(1)
	// gitSyncHeldQueueID holds the accounts whose push waits until they are
	// open, on disk so that a restart loses none.
	gitSyncHeldQueueID = uint8(3)
	// gitSyncHeldLook is how often those are looked at again.
	gitSyncHeldLook = time.Minute
	// A host's rate limit holds an account's pushes to it back for what
	// the host asked, or else gitBreakerFirst, doubling to gitBreakerMax.
	gitBreakerFirst = time.Minute
	gitBreakerMax   = time.Hour
	// maxGitSyncError is the most of a push's error kept.
	maxGitSyncError = 512
)

// GitSyncController pushes a workspace's skills and memory to a branch of a
// GitHub repository or GitLab project, with the owner's own connection.
type GitSyncController interface {
	GetGitSync(ctx context.Context, req entity.GitSyncRequest) (*entity.GitSyncResponse, error)
	SaveGitSync(ctx context.Context, req entity.SaveGitSyncRequest) (*entity.GitSyncResponse, error)
	DeleteGitSync(ctx context.Context, req entity.GitSyncRequest) error
	// GitRepositories are the repositories userID's own connections can
	// push to; one that cannot be listed is left out.
	GitRepositories(ctx context.Context, userID int64) []entity.GitRepository
	// StartGitSync starts the workers GitSyncChanged queues work for, until
	// ctx ends, and queues again the accounts whose last push failed, so a
	// restart loses no push. Without a queue, or a push service, changes
	// queue nothing.
	StartGitSync(ctx context.Context) error
	// GitSyncJoined queues the account again if its last push failed, and
	// reports whether it did: in cluster mode, when the account is routed
	// to this instance, in place of StartGitSync's retry of every account.
	// Like that retry, it checks an account once a process: an account
	// routed back here later is not checked again, unless the read failed.
	GitSyncJoined(ctx context.Context, userID int64) (bool, error)
	// GitSyncChanged queues a push of the synced workspaces the account's
	// skills or memory reach, its own and its teams', after they changed.
	// Only the workspaces whose skills or memory differ from their last push
	// are pushed.
	GitSyncChanged(ctx context.Context, userID int64)
}

// Queues are the queues the controller keeps on disk, for the fq.FileQueue
// it is given: the accounts a git sync is to push, and those just deleted.
var Queues = []fq.QueueConfig{{ID: gitSyncQueueID, Name: "git-sync"}, {ID: accountDeletionQueueID, Name: "account-deletion"}, {ID: gitSyncHeldQueueID, Name: "git-sync-held"}}

// gitBreaker holds an account's pushes to a host back until a time, after
// the host rate limited them; wait is how long it held them last.
type gitBreaker struct {
	until time.Time
	wait  time.Duration
}

// GitSyncAddOn is an add-on's part in Git Sync, under its name, which a
// push's claim lists what it gave under.
type GitSyncAddOn struct {
	Name string
	*addon.GitSync
}

// gitSyncJob is a sync to push: a workspace's, or, with addOn, one of an
// add-on's own, whose WorkspaceID is then 0. The row is the target and how
// its last push went.
type gitSyncJob struct {
	model.WorkspaceGitSync
	addOn  *GitSyncAddOn
	target addon.GitTarget
}

// addOnGitJob is a push of an add-on's own target t.
func addOnGitJob(a *GitSyncAddOn, t addon.GitTarget) gitSyncJob {
	return gitSyncJob{
		WorkspaceGitSync: model.WorkspaceGitSync{
			ID: t.ID, UserID: t.UserID, Provider: t.Provider, Repo: t.Repo, Branch: t.Branch, Digest: t.Digest,
			LastSyncedAt: t.LastSyncedAt, LastCommit: t.LastCommit, LastURL: t.LastURL, LastError: t.LastError,
		},
		addOn: a, target: t,
	}
}

func gitSyncView(row model.WorkspaceGitSync) *entity.GitSyncResponse {
	return &entity.GitSyncResponse{
		Enabled: true, Provider: row.Provider, Repo: row.Repo, Branch: row.Branch,
		LastSyncedAt: row.LastSyncedAt, LastCommit: row.LastCommit, LastURL: row.LastURL, LastError: row.LastError,
	}
}

func (c *controller) GetGitSync(ctx context.Context, req entity.GitSyncRequest) (*entity.GitSyncResponse, error) {
	uid, scope, err := c.memoryOwner(ctx, req.WorkspaceID, req.UserID)
	if err != nil {
		return nil, err
	}
	row, err := c.repository.GetWorkspaceGitSync(ctx, uid, scope)
	out := &entity.GitSyncResponse{}
	switch {
	case err == nil:
		out = gitSyncView(row)
	case !errors.Is(err, base.ErrNotFound):
		return nil, err
	}
	if req.Repositories {
		out.Repositories = c.GitRepositories(ctx, uid)
	}
	return out, nil
}

// GitRepositories are the repositories uid's connections can push to: each
// GitHub repository the account's installations of the GitHub App were
// given, then each GitLab project its write connection may push to. A host
// that cannot list them is left out, so the person can still type one.
func (c *controller) GitRepositories(ctx context.Context, uid int64) []entity.GitRepository {
	out := []entity.GitRepository{}
	if c.githubEnabled() {
		rows, err := c.repository.ListGitHubInstallations(ctx, uid)
		if err != nil {
			zlog.Warn().Err(err).Int64("user", uid).Msg("[git sync] list GitHub installations")
		}
		for _, r := range rows {
			repos, err := c.githubApp.Repositories(ctx, r.InstallationID)
			if errors.Is(err, githubapp.ErrInstallationGone) {
				_ = c.repository.DeleteGitHubInstallation(ctx, uid, r.InstallationID)
			} else if err != nil {
				zlog.Warn().Err(err).Int64("installation", r.InstallationID).Msg("[git sync] list GitHub repositories")
			}
			for _, repo := range repos {
				out = append(out, entity.GitRepository{Provider: gitsync.ProviderGitHub, Repo: repo})
			}
		}
	}
	if token, err := c.gitlabWriteToken(ctx, uid); err == nil {
		projects, err := c.gitlabApp.Projects(ctx, token)
		if err != nil {
			zlog.Warn().Err(err).Int64("user", uid).Msg("[git sync] list GitLab projects")
		}
		for _, p := range projects {
			out = append(out, entity.GitRepository{Provider: gitsync.ProviderGitLab, Repo: p})
		}
	}
	return out
}

// SaveGitSync sets the workspace's target and queues its first push, as a
// change does; how it went, or why the connection cannot write there, shows
// on the next read. Every push after it follows a change of skills or
// memory.
func (c *controller) SaveGitSync(ctx context.Context, req entity.SaveGitSyncRequest) (*entity.GitSyncResponse, error) {
	uid, scope, err := c.memoryOwner(ctx, req.WorkspaceID, req.UserID)
	if err != nil {
		return nil, err
	}
	repo, branch, err := gitTarget(req.Provider, req.Repo, req.Branch)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	row := model.WorkspaceGitSync{ID: c.idgen.NextID(), CreatedAt: now, UpdatedAt: now, UserID: uid, WorkspaceID: scope, Provider: req.Provider, Repo: repo, Branch: branch}
	if err := c.repository.SaveWorkspaceGitSync(ctx, row); err != nil {
		return nil, err
	}
	auditedFor(ctx, audit.WorkspaceGitSyncSave, uid).Str("workspace_id", monoflake.ID(scope).String()).Str("provider", row.Provider).Msg("git sync set")
	c.emitEvent(ctx, entity.CRUDEvent{Action: entity.ActionGitSyncSave, UserID: uid, WorkspaceID: scope, ResourceType: entity.ResourceWorkspace, ResourceID: scope, Actor: entity.ActorHuman})
	c.GitSyncChanged(ctx, uid)
	return gitSyncView(row), nil
}

// gitTarget is the repository and branch a sync pushes to, as given,
// trimmed, the branch "agentrq" when none is named; a SkillError when they
// are not ones a push can reach.
func gitTarget(provider, repo, branch string) (string, string, error) {
	given := repo
	repo = strings.TrimSuffix(strings.Trim(strings.TrimSpace(repo), "/"), ".git")
	branch = strings.TrimSpace(branch)
	if branch == "" {
		branch = DefaultGitSyncBranch
	}
	switch {
	case provider != gitsync.ProviderGitHub && provider != gitsync.ProviderGitLab:
		return "", "", skillErr(SkillInvalid, "choose GitHub or GitLab")
	case provider == gitsync.ProviderGitHub && strings.Count(repo, "/") != 1, !gitsync.ValidRepo(repo):
		return "", "", skillErr(SkillInvalid, "%q is not a repository: give it as owner/name", given)
	case !gitsync.ValidBranch(branch):
		return "", "", skillErr(SkillInvalid, "%q is not a branch name a sync can push to", branch)
	}
	return repo, branch, nil
}

func (c *controller) DeleteGitSync(ctx context.Context, req entity.GitSyncRequest) error {
	uid, scope, err := c.memoryOwner(ctx, req.WorkspaceID, req.UserID)
	if err != nil {
		return err
	}
	if err := c.repository.DeleteWorkspaceGitSync(ctx, uid, scope); err != nil {
		return err
	}
	auditedFor(ctx, audit.WorkspaceGitSyncDelete, uid).Str("workspace_id", monoflake.ID(scope).String()).Msg("git sync removed")
	return nil
}

func (c *controller) StartGitSync(ctx context.Context) error {
	if c.queue == nil || c.gitSync == nil {
		return nil
	}
	c.gitSyncStarted.Store(true)
	for range gitSyncWorkers {
		c.workers.Go(func() { c.runGitSync(ctx) })
	}
	if c.closed != nil {
		c.workers.Go(func() {
			defer recovery.Log("git sync: releasing held pushes")
			c.runGitSyncHeld(ctx)
		})
	}
	if c.gitSyncOnJoin {
		return nil
	}
	ids, err := c.repository.ListFailedGitSyncAccounts(ctx)
	if err != nil {
		return err
	}
	for _, a := range c.gitSyncAddOns {
		if a.Failed == nil {
			continue
		}
		more, err := a.Failed(ctx)
		if err != nil {
			return err
		}
		for _, id := range more {
			if !slices.Contains(ids, id) {
				ids = append(ids, id)
			}
		}
	}
	slices.Sort(ids)
	for _, id := range ids {
		c.GitSyncChanged(ctx, id)
	}
	return nil
}

// hasFailedGitSync reports whether the account has a sync, its own or an
// add-on's, whose last push failed.
func (c *controller) hasFailedGitSync(ctx context.Context, userID int64) (bool, error) {
	failed, err := c.repository.HasFailedGitSync(ctx, userID)
	if err != nil || failed {
		return failed, err
	}
	for _, a := range c.gitSyncAddOns {
		if a.HasFailed == nil {
			continue
		}
		if failed, err := a.HasFailed(ctx, userID); err != nil || failed {
			return failed, err
		}
	}
	return false, nil
}

func (c *controller) GitSyncJoined(ctx context.Context, userID int64) (bool, error) {
	if !c.gitSyncStarted.Load() {
		return false, nil
	}
	if _, seen := c.gitSyncJoined.LoadOrStore(userID, struct{}{}); seen {
		return false, nil
	}
	// A check that failed, or that a panic cut short, is made again at the
	// next join.
	checked := false
	defer func() {
		if !checked {
			c.gitSyncJoined.Delete(userID)
		}
	}()
	failed, err := c.hasFailedGitSync(ctx, userID)
	if err != nil {
		return false, err
	}
	checked = true
	if !failed {
		return false, nil
	}
	c.GitSyncChanged(ctx, userID)
	return true, nil
}

// GitSyncChanged queues the account once: while it waits, more changes join
// the push it is already queued for. It fails open: a queue that cannot
// take the account costs that push, never the write that changed it.
func (c *controller) GitSyncChanged(ctx context.Context, userID int64) {
	if !c.gitSyncStarted.Load() || userID == 0 {
		return
	}
	if _, queued := c.gitSyncPending.LoadOrStore(userID, struct{}{}); queued {
		return
	}
	if err := c.queue.Push(ctx, gitSyncQueueID, binary.BigEndian.AppendUint64(nil, uint64(userID))); err != nil {
		c.gitSyncPending.Delete(userID)
		zlog.Warn().Err(err).Int64("user", userID).Msg("[git sync] queue a push")
		return
	}
	select {
	case c.gitSyncNotify <- struct{}{}:
	default:
	}
}

// runGitSync pushes the queued accounts until ctx ends or the queue closes.
// What is still queued then stays on disk, for the next start.
func (c *controller) runGitSync(ctx context.Context) {
	for {
		// Before one leaves the disk, so a stop in maintenance loses none.
		end, ok := writepass.Begin(ctx)
		if !ok {
			return
		}
		data, err := c.queue.Pop(ctx, gitSyncQueueID)
		if err != nil || len(data) != 8 {
			end()
		}
		switch {
		case err == nil && len(data) == 8:
			userID := int64(binary.BigEndian.Uint64(data))
			if c.accountIDs != nil {
				// Queued before a restart that gave the account its id now.
				userID = c.accountIDs.Current(userID)
			}
			if err := c.handleGitSync(ctx, userID); err != nil {
				zlog.Warn().Err(err).Msg("[git sync] list the syncs to push")
			}
			end()
			continue
		case err == nil:
			continue
		case ctx.Err() != nil, errors.Is(err, fq.ErrClosed):
			return
		case !errors.Is(err, fq.ErrEmpty):
			zlog.Warn().Err(err).Msg("[git sync] read the queue")
		}
		select {
		case <-ctx.Done():
			return
		case <-c.gitSyncNotify:
		case <-time.After(gitSyncPoll):
		}
	}
}

func (c *controller) accountClosed(userID int64) bool {
	return c.closed != nil && c.closed(userID)
}

// heldGitSync is a push put by: the closed account whose sync it is, and the
// account whose change asked for it, which is the one that lists an add-on's
// target.
type heldGitSync struct{ owner, change int64 }

// holdGitSync puts a closed account's push by until it is open. Nothing is
// pushed for it meanwhile. It is written though ctx has ended, or a stop would
// lose it.
func (c *controller) holdGitSync(ctx context.Context, owner, change int64) {
	held := heldGitSync{owner, change}
	if _, already := c.gitSyncHeld.LoadOrStore(held, struct{}{}); already {
		return
	}
	data := binary.BigEndian.AppendUint64(binary.BigEndian.AppendUint64(nil, uint64(owner)), uint64(change))
	if err := c.queue.Push(context.WithoutCancel(ctx), gitSyncHeldQueueID, data); err != nil {
		c.gitSyncHeld.Delete(held)
		zlog.Warn().Err(err).Int64("user", owner).Msg("[git sync] hold a push")
	}
}

// releaseGitSync queues what waited for an account that is open again, and
// puts the rest back. One at a time, so a server killed at any moment has at
// most one off the disk; a marker pushed first ends the round.
func (c *controller) releaseGitSync(ctx context.Context) {
	// What is taken off the disk goes back on it, a stop or not.
	keep := context.WithoutCancel(ctx)
	marker := binary.BigEndian.AppendUint64(nil, uint64(time.Now().UnixNano()))
	if err := c.queue.Push(keep, gitSyncHeldQueueID, marker); err != nil {
		zlog.Warn().Err(err).Msg("[git sync] read the held pushes")
		return
	}
	seen := map[heldGitSync]bool{}
	for ctx.Err() == nil {
		data, err := c.queue.Pop(ctx, gitSyncHeldQueueID)
		if err != nil {
			if !errors.Is(err, fq.ErrEmpty) && !errors.Is(err, fq.ErrClosed) && ctx.Err() == nil {
				zlog.Warn().Err(err).Msg("[git sync] read the held pushes")
			}
			return
		}
		if bytes.Equal(data, marker) {
			return
		}
		if len(data) != 16 { // an earlier round's marker
			continue
		}
		held := heldGitSync{int64(binary.BigEndian.Uint64(data)), int64(binary.BigEndian.Uint64(data[8:]))}
		c.gitSyncHeld.Delete(held)
		if c.accountIDs != nil {
			held = heldGitSync{c.accountIDs.Current(held.owner), c.accountIDs.Current(held.change)}
		}
		switch {
		case seen[held]:
		case c.accountClosed(held.owner):
			c.holdGitSync(keep, held.owner, held.change)
		default:
			c.GitSyncChanged(keep, held.change)
		}
		seen[held] = true
	}
}

// runGitSyncHeld releases the held pushes until ctx ends.
func (c *controller) runGitSyncHeld(ctx context.Context) {
	for {
		c.releaseGitSync(ctx)
		select {
		case <-ctx.Done():
			return
		case <-time.After(gitSyncHeldLook):
		}
	}
}

// handleGitSync pushes every synced workspace, and add-on's sync, the
// account reaches whose skills or memory changed since its last push.
func (c *controller) handleGitSync(ctx context.Context, userID int64) (err error) {
	defer recovery.Into(&err, "git sync: pushing for an account")
	// The account has left the queue: cut short by a stop, it goes back, for
	// the next start to push.
	defer func() {
		if ctx.Err() != nil {
			c.GitSyncChanged(context.WithoutCancel(ctx), userID)
		}
	}()
	select {
	case <-time.After(c.gitSyncDelay):
	case <-ctx.Done():
	}
	c.gitSyncPending.Delete(userID)
	// A closed account's own push is put by before anything is listed, which a
	// stop would fail. What its change reaches of open accounts goes on.
	if c.accountClosed(userID) {
		c.holdGitSync(ctx, userID, userID)
	}
	if ctx.Err() != nil {
		return nil
	}
	var reached []int64
	for _, a := range c.gitSyncAddOns {
		if a.Workspaces == nil {
			continue
		}
		ids, err := a.Workspaces(ctx, userID)
		if err != nil {
			return err
		}
		reached = append(reached, ids...)
	}
	rows, err := c.repository.ListWorkspaceGitSyncs(ctx, userID, reached)
	if err != nil {
		return err
	}
	// Told to stop, no further push starts: the account goes back.
	for _, row := range rows {
		if ctx.Err() != nil {
			return nil
		}
		// Asked of the sync's own account: one reached through an add-on is
		// another's than the change's, and either may be the closed one.
		if c.accountClosed(row.UserID) {
			c.holdGitSync(ctx, row.UserID, userID)
			continue
		}
		pushEach(func() { c.pushGitSync(ctx, row) })
	}
	for _, a := range c.gitSyncAddOns {
		if a.Targets == nil || ctx.Err() != nil {
			continue
		}
		targets, err := a.Targets(ctx, userID)
		if err != nil {
			return err
		}
		for _, t := range targets {
			if ctx.Err() != nil {
				return nil
			}
			if c.accountClosed(t.UserID) {
				c.holdGitSync(ctx, t.UserID, userID)
				continue
			}
			pushEach(func() { c.pushGitJob(ctx, addOnGitJob(a, t)) })
		}
	}
	return nil
}

// pushEach runs one workspace's push; a panic in it leaves the others to run.
func pushEach(push func()) {
	defer recovery.Log("git sync: pushing a workspace")
	push()
}

// pushGitSync pushes row's workspace, unless nothing changed since its last
// good push, and records how it went. A push follows a change, almost
// always an agent's, and is counted as one; a new target's first push too.
func (c *controller) pushGitSync(ctx context.Context, row model.WorkspaceGitSync) model.WorkspaceGitSync {
	return c.pushGitJob(ctx, gitSyncJob{WorkspaceGitSync: row}).WorkspaceGitSync
}

// pushGitJob pushes a workspace's sync, or an add-on's, as pushGitSync
// does.
func (c *controller) pushGitJob(ctx context.Context, job gitSyncJob) (out gitSyncJob) {
	row := job.WorkspaceGitSync
	// A push a panic cuts short is recorded as failed: the page would go on
	// showing the last good one, and no join would try it again.
	defer recovery.Log("git sync: pushing a workspace", func() {
		failed, now := job.WorkspaceGitSync, time.Now()
		failed.LastSyncedAt, failed.LastError = &now, gitSyncError(recovery.ErrPanicked)
		out = c.recordGitPush(ctx, job, failed)
		c.emitGitSyncPush(ctx, job, entity.GitSyncPushFailed)
	})
	snapshot, message := c.gitSnapshot, "Sync skills and memory from AgentRQ"
	if job.addOn != nil {
		snapshot = func(ctx context.Context, _ model.WorkspaceGitSync, want func(string) bool) (gitsync.Snapshot, string, error) {
			return c.gitAddOnSnapshot(ctx, job, want)
		}
		message = job.target.Message
	}
	// A push the breaker holds back reads no content.
	var held time.Time
	snap, digest, err := snapshot(ctx, row, func(digest string) bool {
		if digest == row.Digest && row.LastError == "" {
			return false
		}
		held = c.gitBreakerOpen(row)
		return held.IsZero()
	})
	if err == nil && snap.Files == nil && held.IsZero() {
		return job
	}
	if !held.IsZero() {
		err = fmt.Errorf("the host is rate limiting pushes; the next try is at %s", held.UTC().Format(time.RFC3339))
	}
	var res gitsync.Result
	if err == nil {
		res, err = c.pushGitFiles(ctx, row, snap, message)
		var limited *gitsync.RateLimitedError
		switch {
		case errors.As(err, &limited):
			c.tripGitBreaker(row, limited.RetryAfter)
		case err == nil:
			c.closeGitBreaker(row)
		}
	}
	// A push a stop cut short did not fail: nothing is recorded or counted,
	// and the account is queued again.
	if err != nil && ctx.Err() != nil {
		return job
	}
	// One that was made is recorded, whatever has stopped since.
	ctx = context.WithoutCancel(ctx)
	now := time.Now()
	row.LastSyncedAt = &now
	if err != nil {
		row.LastError = gitSyncError(err)
		zlog.Warn().Err(err).Int64("workspace", row.WorkspaceID).Int64("target", job.target.ID).Msg("[git sync] push")
		c.emitGitSyncPush(ctx, job, entity.GitSyncPushFailed)
	} else {
		row.Digest, row.LastError = digest, ""
		if res.Changed {
			row.LastCommit, row.LastURL = res.Commit, res.URL
			c.emitGitSyncPush(ctx, job, entity.GitSyncPushSuccess)
		}
	}
	return c.recordGitPush(ctx, job, row)
}

// recordGitPush stores how job's push went, row, and answers job with it.
func (c *controller) recordGitPush(ctx context.Context, job gitSyncJob, row model.WorkspaceGitSync) gitSyncJob {
	job.WorkspaceGitSync = row
	record := func() error { return c.repository.RecordWorkspaceGitSync(ctx, row) }
	if job.addOn != nil {
		t := job.target
		t.Digest, t.LastSyncedAt, t.LastCommit, t.LastURL, t.LastError = row.Digest, row.LastSyncedAt, row.LastCommit, row.LastURL, row.LastError
		job.target = t
		record = func() error { return job.addOn.Record(ctx, t) }
	}
	if err := record(); err != nil {
		zlog.Warn().Err(err).Int64("workspace", row.WorkspaceID).Int64("target", job.target.ID).Msg("[git sync] record a push")
	}
	return job
}

// emitGitSyncPush counts a push of job's workspace, or an add-on's sync,
// under its outcome.
func (c *controller) emitGitSyncPush(ctx context.Context, job gitSyncJob, outcome string) {
	if job.addOn != nil {
		if job.addOn.Pushed != nil {
			o := addon.GitPushSuccess
			if outcome == entity.GitSyncPushFailed {
				o = addon.GitPushFailed
			}
			job.addOn.Pushed(ctx, job.target, o)
		}
		return
	}
	c.emitEvent(ctx, entity.CRUDEvent{Action: entity.ActionGitSyncPush, SubAction: outcome, UserID: job.UserID, WorkspaceID: job.WorkspaceID, ResourceType: entity.ResourceWorkspace, ResourceID: job.WorkspaceID, Actor: entity.ActorAgent})
}

// gitBreakerKey is the breaker an account's pushes to row's host share.
func gitBreakerKey(row model.WorkspaceGitSync) string {
	return fmt.Sprintf("%s/%d", row.Provider, row.UserID)
}

// gitBreakerOpen is until when the account's pushes to row's host are held
// back; zero when they are not.
func (c *controller) gitBreakerOpen(row model.WorkspaceGitSync) time.Time {
	c.gitBreakerMu.Lock()
	defer c.gitBreakerMu.Unlock()
	if b, ok := c.gitBreakers[gitBreakerKey(row)]; ok && time.Now().Before(b.until) {
		return b.until
	}
	return time.Time{}
}

// tripGitBreaker holds the account's pushes to row's host back for asked,
// or twice the last wait when the host did not say, and queues the account
// again when it ends. A restart before then tries it again at start.
func (c *controller) tripGitBreaker(row model.WorkspaceGitSync, asked time.Duration) {
	c.gitBreakerMu.Lock()
	b := c.gitBreakers[gitBreakerKey(row)]
	b.wait = min(max(2*b.wait, gitBreakerFirst), gitBreakerMax)
	if asked > 0 {
		b.wait = asked
	}
	b.until = time.Now().Add(b.wait)
	if c.gitBreakers == nil {
		c.gitBreakers = map[string]gitBreaker{}
	}
	c.gitBreakers[gitBreakerKey(row)] = b
	c.gitBreakerMu.Unlock()
	time.AfterFunc(b.wait, func() {
		defer recovery.Log("git sync: queueing after a wait")
		c.GitSyncChanged(context.Background(), row.UserID)
	})
}

func (c *controller) closeGitBreaker(row model.WorkspaceGitSync) {
	c.gitBreakerMu.Lock()
	defer c.gitBreakerMu.Unlock()
	delete(c.gitBreakers, gitBreakerKey(row))
}

// gitSyncError is err as the person reads it on the page, cut to fit.
func gitSyncError(err error) string {
	msg := err.Error()
	var se *SkillError
	var refused *addon.Refusal
	switch {
	case errors.As(err, &se):
		msg = se.Message
	case errors.As(err, &refused):
		msg = refused.Message
	}
	return column.Fit(msg, maxGitSyncError)
}

// pushGitFiles pushes snap with the token row's provider gives its owner.
func (c *controller) pushGitFiles(ctx context.Context, row model.WorkspaceGitSync, snap gitsync.Snapshot, message string) (gitsync.Result, error) {
	if c.gitSync == nil {
		return gitsync.Result{}, skillErr(SkillInvalid, "git sync is not available on this server")
	}
	target := gitsync.Target{Provider: row.Provider, Repo: row.Repo, Branch: row.Branch}
	var err error
	if row.Provider == gitsync.ProviderGitLab {
		target.Host = c.gitlabHost()
		target.Token, err = c.gitlabWriteToken(ctx, row.UserID)
	} else {
		target.Token, err = c.githubWriteToken(ctx, row.UserID, row.Repo)
	}
	if err != nil {
		return gitsync.Result{}, err
	}
	return c.gitSync.Push(ctx, target, snap, message)
}

// githubWriteToken is a token writing repo, from the account's installation
// of the GitHub App on the repository's owner.
func (c *controller) githubWriteToken(ctx context.Context, uid int64, repo string) (string, error) {
	if !c.githubEnabled() {
		return "", skillErr(SkillInvalid, "%v", githubapp.ErrDisabled)
	}
	owner, name, _ := strings.Cut(repo, "/")
	rows, err := c.repository.ListGitHubInstallations(ctx, uid)
	if err != nil {
		return "", err
	}
	for _, r := range rows {
		if !strings.EqualFold(r.Account, owner) {
			continue
		}
		token, err := c.githubApp.RepoWriteToken(ctx, r.InstallationID, name)
		switch {
		case err == nil:
			return token, nil
		case errors.Is(err, githubapp.ErrInstallationGone):
			_ = c.repository.DeleteGitHubInstallation(ctx, uid, r.InstallationID)
		case !errors.Is(err, githubapp.ErrRepoNotCovered):
			return "", err
		}
	}
	return "", skillErr(SkillInvalid, "connect GitHub and give the GitHub App access to %s, with permission to write its contents", repo)
}

// gitlabWriteToken is the account's GitLab connection's token, when it was
// granted the write scope.
func (c *controller) gitlabWriteToken(ctx context.Context, uid int64) (string, error) {
	row, err := c.repository.GetGitLabConnection(ctx, uid)
	if err != nil && !errors.Is(err, base.ErrNotFound) {
		return "", err
	}
	if err != nil || !c.gitlabEnabled() || row.Host != c.gitlabHost() || !gitlabCanWrite(row) {
		return "", skillErr(SkillInvalid, "connect GitLab with write access to push to %s", c.gitlabHost())
	}
	token := c.gitlabToken(ctx, uid)
	if token == "" {
		return "", skillErr(SkillInvalid, "the GitLab connection no longer works; connect GitLab with write access again")
	}
	return token, nil
}

// gitMemory and gitSkill are a memory and a skill as a push writes them,
// under dir.
type gitMemory struct {
	dir string
	// by is the add-on that gave it, a peer's; empty for the workspace's
	// own.
	by string
	model.Memory
}

type gitSkill struct {
	dir string
	model.Skill
	// by is the add-on that gave it, and files reads its files; neither is
	// set for the account's own.
	by    string
	files func(ctx context.Context) ([]addon.SkillFile, error)
}

// gitSnapshot is the files of row's workspace a push sends, and their
// digest: the memory its agent reads, under memories/<user id>/<workspace
// id>, its owner's and its memory peers' (a team workspace's members'); and
// the skills its agent sees, under skills/<user id> for the owner's on in
// it and skills/<folder> for those add-ons give (a team workspace's). The
// digest is made from what the database says of them, so want can turn the
// push down, its files then nil, before any content is read.
func (c *controller) gitSnapshot(ctx context.Context, row model.WorkspaceGitSync, want func(digest string) bool) (gitsync.Snapshot, string, error) {
	var peers []addon.MemoryPeer
	if c.memoryPeers != nil {
		var err error
		if peers, err = c.memoryPeers(ctx, row.UserID, row.WorkspaceID); err != nil {
			return gitsync.Snapshot{}, "", err
		}
	}
	if len(peers) == 0 {
		peers = []addon.MemoryPeer{{UserID: row.UserID, WorkspaceID: row.WorkspaceID}}
	}
	mems := []gitMemory{}
	account := c.AccountName(row.UserID)
	ownMemory := gitMemoryDir(account, row.WorkspaceID)
	for _, p := range peers {
		ms, err := c.repository.ListMemoriesByWorkspace(ctx, p.UserID, p.WorkspaceID)
		if err != nil {
			return gitsync.Snapshot{}, "", err
		}
		dir, by := gitMemoryDir(c.AccountName(p.UserID), p.WorkspaceID), ""
		if dir != ownMemory {
			by = c.memoryPeersBy
		}
		for _, m := range ms {
			if strings.ContainsAny(m.Name, "/\\") || m.Name == "" || strings.HasPrefix(m.Name, ".") {
				continue
			}
			mems = append(mems, gitMemory{dir: dir, by: by, Memory: m})
		}
	}
	own, _, err := c.repository.SearchSkills(ctx, row.UserID, "", base.SkillFilter{InWorkspace: row.WorkspaceID, EnabledOnly: true}, 0, 0)
	if err != nil {
		return gitsync.Snapshot{}, "", err
	}
	ownSkills := gitsync.Folder + "/skills/" + account
	skills := make([]gitSkill, 0, len(own))
	for _, s := range own {
		skills = append(skills, gitSkill{dir: ownSkills + "/" + s.Name, Skill: s})
	}
	var on []string
	for _, a := range c.gitSyncAddOns {
		on = append(on, a.Name)
		if a.Skills == nil {
			continue
		}
		more, err := a.Skills(ctx, row.UserID, row.WorkspaceID)
		if err != nil {
			return gitsync.Snapshot{}, "", err
		}
		skills = append(skills, addOnGitSkills(a.Name, more)...)
	}
	// The id, not the name: a rename would rename the plugin.
	snap, digest, err := c.gitFiles(ctx, row, monoflake.ID(row.WorkspaceID).String(), "Skills and memory of an AgentRQ workspace, pushed by its git sync.", mems, skills, want)
	snap.Contributors = on
	// The server's own content is the owner's skills and the workspace's
	// memory. A last claim's entry outside them that names no add-on is
	// gitLegacyBy's, which now gives what the server pushed before add-ons
	// took part.
	snap.Own, snap.Legacy = []string{ownSkills, ownMemory}, c.gitLegacyBy
	if row.FormerUserID != 0 {
		former := c.AccountName(row.FormerUserID)
		snap.Own = append(snap.Own, gitsync.Folder+"/skills/"+former, gitMemoryDir(former, row.WorkspaceID))
	}
	return snap, digest, err
}

// gitMemoryDir is the folder a push writes the memory of account's
// workspace in; account is AccountName's.
func gitMemoryDir(account string, workspaceID int64) string {
	return gitsync.Folder + "/memories/" + account + "/" + monoflake.ID(workspaceID).String()
}

// addOnGitSkills are an add-on's skills as a push writes them, each under
// skills/<its folder>/<its name>.
func addOnGitSkills(by string, skills []addon.GitSkill) []gitSkill {
	out := make([]gitSkill, len(skills))
	for i, s := range skills {
		out[i] = gitSkill{dir: gitsync.Folder + "/skills/" + s.Folder + "/" + s.Name, by: by, files: s.Files,
			Skill: model.Skill{ID: s.ID, Name: s.Name, UpdatedAt: s.UpdatedAt, FileCount: s.FileCount, TotalBytes: s.TotalBytes}}
	}
	return out
}

// gitAddOnSnapshot is the files of an add-on's sync a push sends, and their
// digest, as gitSnapshot's: the skills the add-on gives it, under their
// folders, which a workspace's sync puts them in too.
func (c *controller) gitAddOnSnapshot(ctx context.Context, job gitSyncJob, want func(digest string) bool) (gitsync.Snapshot, string, error) {
	skills, err := job.addOn.Snapshot(ctx, job.target)
	if err != nil {
		return gitsync.Snapshot{}, "", err
	}
	snap, digest, err := c.gitFiles(ctx, job.WorkspaceGitSync, job.target.ClaimID, job.target.Description, nil, addOnGitSkills(job.addOn.Name, skills), want)
	snap.Contributors = []string{job.addOn.Name}
	return snap, digest, err
}

// gitFiles is the snapshot a push of mems and skills sends under row's
// target, its claim named id, and its digest. The digest is made from what
// the database says of them, so want can turn the push down, its files then
// nil, before any content is read.
func (c *controller) gitFiles(ctx context.Context, row model.WorkspaceGitSync, id, description string, mems []gitMemory, skills []gitSkill, want func(digest string) bool) (gitsync.Snapshot, string, error) {
	sort.Slice(skills, func(i, j int) bool { return skills[i].dir < skills[j].dir })
	sort.Slice(mems, func(i, j int) bool { return mems[i].dir+"/"+mems[i].Name < mems[j].dir+"/"+mems[j].Name })

	h := sha256.New()
	fmt.Fprintf(h, "%s\x00%s\x00%s\n", row.Provider, row.Repo, row.Branch)
	for _, m := range mems {
		fmt.Fprintf(h, "m\x00%s\x00%s\x00%d\n", m.dir, m.Name, m.Version)
	}
	for _, s := range skills {
		fmt.Fprintf(h, "s\x00%s\x00%d\x00%d\x00%d\x00%d\n", s.dir, s.ID, s.UpdatedAt.UnixNano(), s.FileCount, s.TotalBytes)
	}
	digest := hex.EncodeToString(h.Sum(nil))
	if !want(digest) {
		return gitsync.Snapshot{}, digest, nil
	}

	snap := gitsync.Snapshot{ID: id, Description: description, Files: map[string][]byte{}}
	for _, m := range mems {
		p := m.dir + "/" + m.Name
		snap.Files[p] = []byte(m.Content)
		snap.Memory = append(snap.Memory, gitsync.Entry{ID: strings.TrimPrefix(p, gitsync.Folder+"/memories/"), Path: p, By: m.by})
	}
	for _, s := range skills {
		files, err := c.gitSkillFiles(ctx, s)
		if err != nil {
			return gitsync.Snapshot{}, "", err
		}
		for _, f := range files {
			clean, err := skill.CleanPath(f.Path)
			if err != nil {
				continue
			}
			snap.Files[path.Join(s.dir, clean)] = f.Content
		}
		snap.Skills = append(snap.Skills, gitsync.Entry{ID: s.Name, Path: s.dir, By: s.by})
	}
	return snap, digest, nil
}

// gitSkillFiles are a skill's files a push writes: the add-on's that gave
// it, or the account's own from storage.
func (c *controller) gitSkillFiles(ctx context.Context, s gitSkill) ([]addon.SkillFile, error) {
	if s.files != nil {
		return s.files(ctx)
	}
	sf, err := c.repository.ListSkillFiles(ctx, s.ID)
	if err != nil {
		return nil, err
	}
	out := make([]addon.SkillFile, 0, len(sf))
	for _, f := range sf {
		if _, err := skill.CleanPath(f.Path); err != nil {
			continue
		}
		content, err := c.skillStorage.LoadRaw(f.StorageID)
		if err != nil {
			return nil, fmt.Errorf("load %s of skill %s: %w", f.Path, s.Name, err)
		}
		out = append(out, addon.SkillFile{Path: f.Path, Content: content})
	}
	return out, nil
}
