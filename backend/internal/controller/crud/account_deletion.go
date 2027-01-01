// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"time"

	"github.com/mustafaturan/fq"
	"github.com/mustafaturan/monoflake"
	zlog "github.com/rs/zerolog/log"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/audit"
	"github.com/agentrq/agentrq/backend/internal/controller/addonread"
	"github.com/agentrq/agentrq/backend/internal/controller/machine"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/data/rootaccount"
	"github.com/agentrq/agentrq/backend/internal/data/writepass"
	modelMapper "github.com/agentrq/agentrq/backend/internal/mapper/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	svclog "github.com/agentrq/agentrq/backend/internal/service/log"
	"github.com/agentrq/agentrq/backend/internal/service/recovery"
	"github.com/agentrq/agentrq/backend/internal/service/storage"
)

// errInvalidAccount is a request naming no account.
const errInvalidAccount err = "invalid account"

// errNoCheck is an account emptied, or a workspace moved, without the check
// that it still may be.
const errNoCheck err = "no check that this may still be done"

// errNoFileStore keeps a deleted account's file for a server that has its
// store: this one runs without it.
const errNoFileStore err = "no storage for a deleted account's file"

const (
	accountDeletionQueueID = uint8(2)
	// deletionPoll is how often the worker looks at the queue, when nothing
	// wakes it.
	deletionPoll = time.Second
	// deletionAttempts is how many times an account is cleared, deletionRetry
	// apart, before it waits for the daily job.
	deletionAttempts = 3
	deletionRetry    = 10 * time.Second
	// reconnectGrace is how long an account queued before a restart waits:
	// its machines come back within a minute, and only one that is
	// connected can be told to stop its agents.
	reconnectGrace = 2 * time.Minute

	// deletedFilesPage is how many files are read at a time.
	deletedFilesPage = 500
	// deletedFilesGiveUp is how many removals may fail in a row before the
	// store is asked whether it is the one failing.
	deletedFilesGiveUp = 20
	// removalProbeKey is removed to ask a store that: no file is ever kept
	// under it, as no id the server gives has a dot.
	removalProbeKey = ".removal-probe"
)

// AccountDeletionController deletes an account with everything it owns, or
// everything it owns alone.
type AccountDeletionController interface {
	// DeleteAccount marks the account deleted and queues the rest.
	DeleteAccount(ctx context.Context, req entity.DeleteAccountRequest) error
	// StartAccountDeletions starts the worker that deletes the rest of the
	// queued accounts, those queued before a restart too, until ctx ends.
	StartAccountDeletions(ctx context.Context)
	// WaitForWorkers returns once the account deletion and Git Sync workers
	// have ended, after the contexts they were started with have.
	WaitForWorkers()
	ClearDeletedAccount(ctx context.Context, userID int64) error
	EmptyAccount(ctx context.Context, userID int64, by string, stillDue base.AccountCheck) error
	CountAccountData(ctx context.Context, userID int64) (map[string]int64, error)
	RemoveDeletedFiles(ctx context.Context) error
}

// DeleteAccount marks the account deleted, once its owner typed
// AccountDeletionPhrase, and queues the rest: its rows, files and agents. Its
// tokens are refused from here on, so nobody reads what is still there.
func (c *controller) DeleteAccount(ctx context.Context, req entity.DeleteAccountRequest) error {
	uid := monoflake.IDFromBase62(req.UserID).Int64()
	if uid <= 0 {
		return errInvalidAccount
	}
	if uid == rootaccount.ID {
		// Its row would keep the id root signs in with, and its tokens
		// refused with it.
		return &entity.AccountDeletionError{Message: "The root account belongs to the server and cannot be deleted"}
	}
	if req.Confirmation != entity.AccountDeletionPhrase {
		return &entity.AccountDeletionError{Message: "Type " + entity.AccountDeletionPhrase + " to delete your account"}
	}
	if err := c.repository.DeleteAccount(ctx, uid, time.Now().UTC()); err != nil {
		return err
	}
	c.headcount.forget()
	if c.accountDeleted != nil {
		c.accountDeleted(uid)
	}
	auditedFor(ctx, audit.AccountDelete, uid).Msg("account deleted")
	c.emitEvent(ctx, entity.CRUDEvent{
		Action:       entity.ActionAccountDelete,
		UserID:       uid,
		ResourceType: entity.ResourceUser,
		ResourceID:   uid,
		Actor:        entity.ActorHuman,
	})
	c.queueAccountDeletion(context.WithoutCancel(ctx), uid)
	return nil
}

// queueAccountDeletion fails open: an account the queue cannot take is
// deleted from memory, and by the daily job should a restart lose it.
func (c *controller) queueAccountDeletion(ctx context.Context, userID int64) {
	if c.queue != nil {
		c.deletionsHere.Store(userID, struct{}{})
		err := c.queue.Push(ctx, accountDeletionQueueID, binary.BigEndian.AppendUint64(nil, uint64(userID)))
		if err == nil {
			select {
			case c.deletionNotify <- struct{}{}:
			default:
			}
			return
		}
		zlog.Warn().Err(err).Msg("Could not queue an account to delete; deleting it now")
	}
	c.detach(func() {
		if c.finishAccountDeletion(ctx, userID) {
			c.removeDeletedFiles(ctx)
		}
	})
}

func (c *controller) StartAccountDeletions(ctx context.Context) {
	if c.queue != nil {
		c.workers.Go(func() { c.runAccountDeletions(ctx) })
		c.workers.Go(func() { c.runFileRemovals(ctx) })
	}
}

func (c *controller) WaitForWorkers() { c.workers.Wait() }

// runFileRemovals removes files whenever the worker cleared an account, apart
// from it: one person's thousands of files must not hold up the next one's
// deletion.
func (c *controller) runFileRemovals(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-c.filesNotify:
			end, ok := writepass.Begin(ctx)
			if !ok {
				return
			}
			c.removeDeletedFiles(ctx)
			end()
		}
	}
}

func (c *controller) removeDeletedFiles(ctx context.Context) {
	defer recovery.Log("accounts: removing a deleted account's files")
	if err := c.RemoveDeletedFiles(ctx); err != nil {
		zlog.Warn().Err(err).Msg("Could not remove every file of a deleted account; tried again daily")
	}
}

// runAccountDeletions works the queue one account at a time, until ctx ends
// or the queue closes.
func (c *controller) runAccountDeletions(ctx context.Context) {
	reconnected := time.After(c.reconnectGrace)
	held := true
	for {
		// Before one leaves the disk, so a stop in maintenance loses none.
		end, ok := writepass.Begin(ctx)
		if !ok {
			return
		}
		data, err := c.queue.Pop(ctx, accountDeletionQueueID)
		if err != nil || len(data) != 8 {
			end()
		}
		switch {
		case err == nil && len(data) == 8:
			userID := int64(binary.BigEndian.Uint64(data))
			if _, here := c.deletionsHere.LoadAndDelete(userID); !here && held {
				// Not in the round, which maintenance waits for. Stopped here, the
				// daily job deletes it.
				end()
				select {
				case <-ctx.Done():
					return
				case <-reconnected:
					held = false
				}
				if end, ok = writepass.Begin(ctx); !ok {
					return
				}
			}
			finished := c.finishAccountDeletion(ctx, userID)
			end()
			if finished {
				select {
				case c.filesNotify <- struct{}{}:
				default:
				}
			}
			continue
		case err == nil:
			continue
		case ctx.Err() != nil, errors.Is(err, fq.ErrClosed):
			return
		case !errors.Is(err, fq.ErrEmpty):
			zlog.Warn().Err(err).Msg("Could not read the queue of accounts to delete")
		}
		select {
		case <-ctx.Done():
			return
		case <-c.deletionNotify:
		case <-time.After(deletionPoll):
		}
	}
}

// finishAccountDeletion deletes what a deleted account left, but its files,
// and reports whether it did. What still fails after deletionAttempts, or a
// shutdown cuts short, the daily job does, which also runs soon after each
// start.
func (c *controller) finishAccountDeletion(ctx context.Context, userID int64) bool {
	defer recovery.Log("accounts: deleting an account's data")
	for attempt := 1; ; attempt++ {
		err := c.ClearDeletedAccount(ctx, userID)
		if err == nil {
			return true
		}
		zlog.Error().Err(err).Str("user_id", monoflake.ID(userID).String()).Int("attempt", attempt).Msg("Could not delete a deleted account's data")
		if attempt == deletionAttempts {
			return false
		}
		select {
		case <-ctx.Done():
			return false
		case <-time.After(c.deletionRetry):
		}
	}
}

// ClearDeletedAccount deletes every row a deleted account still has but its
// own, stops the agents on its machines and revokes its GitLab token, leaving
// its files to RemoveDeletedFiles. One that is not deleted, or whose row is
// purged, has nothing.
func (c *controller) ClearDeletedAccount(ctx context.Context, userID int64) error {
	c.endAccountSlackTokens(ctx, userID)
	gone, err := c.repository.ClearDeletedAccount(ctx, userID, time.Now().UTC())
	if errors.Is(err, entity.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	c.letGo(ctx, gone, "account_deleted")
	return nil
}

// letGo undoes what an account's cleared rows held outside the database. Only
// once they are gone, or a daemon whose socket closed would be let back in. why
// is the reason in the audit lines of the imports that end with them.
func (c *controller) letGo(ctx context.Context, gone model.DeletedAccount, why string) {
	for _, j := range gone.Imports {
		endedImport(ctx, j, why)
	}
	machine.StopAll(c.machines, gone.Sessions, gone.MachineIDs)
	if gone.GitLab != nil {
		c.revokeGitLab(ctx, *gone.GitLab)
	}
}

// endedImport audits that j was cleared before it ended, as its worker does of
// one it ends: that worker finds j gone, and says nothing.
func endedImport(ctx context.Context, j model.AccountImportJob, why string) {
	ctx = audit.ContextWithClient(ctx, audit.Client{
		Actor: audit.ActorSystem, RequestSource: audit.RequestSourceInternal,
		UserID: monoflake.ID(j.ByUserID).String(), AccountID: monoflake.ID(j.UserID).String(),
	})
	e := audit.EndedFromContext(ctx, audit.AccountImport, why)
	if j.Kind != addon.AccountFileKind {
		e = audit.EndedFromContext(ctx, audit.AccountDataFileImport, why).Str("kind", j.Kind).Str("of", monoflake.ID(j.ThingID).String())
	}
	e.Str("job_id", monoflake.ID(j.ID).String()).Str("sha256", j.FileSum).Msg("import ended")
}

// EmptyAccount deletes everything an account owns, with its files, and stops
// its agents, but keeps the account and its sign-in. by is the add-on that asks,
// for the audit line, and stillDue its check, inside the change. One that fails
// has deleted nothing, and can be called again. Root's is refused, and one
// deleted or not there is ErrNotFound.
func (c *controller) EmptyAccount(ctx context.Context, userID int64, by string, stillDue base.AccountCheck) error {
	if err := emptiable(userID); err != nil {
		return err
	}
	if stillDue == nil {
		return errNoCheck
	}
	gone, err := c.repository.EmptyAccount(ctx, userID, time.Now().UTC(), stillDue)
	if err != nil {
		return err
	}
	auditedFor(ctx, audit.AccountDataDelete, userID).Str("addon", by).Interface("deleted", gone.Counts).Msg("account emptied")
	// Gone already, so what follows is not the caller's to cut short.
	ctx = context.WithoutCancel(ctx)
	c.letGo(ctx, gone, "account_emptied")
	// Once the links are gone, so a token a link that stays shares is kept.
	if c.slackLinks != nil {
		for _, l := range gone.SlackLinks {
			c.slackLinks.EndReplaced(ctx, modelMapper.FromSlackWorkspaceLinkModelToSlackLinkEntity(l))
		}
	}
	// What their terminals showed is kept in memory.
	if c.machineGone != nil {
		for _, id := range gone.MachineIDs {
			c.machineGone(id)
		}
	}
	// Before the events: they remove the servers, with no agent answered.
	if c.accountEmptied != nil {
		c.accountEmptied(userID, gone.WorkspaceIDs)
	}
	// Open pages, other instances and add-ons hear of it as of any deletion.
	for _, id := range gone.WorkspaceIDs {
		c.emitEvent(ctx, entity.CRUDEvent{
			Action:       entity.ActionWorkspaceDelete,
			WorkspaceID:  id,
			UserID:       userID,
			ResourceType: entity.ResourceWorkspace,
			ResourceID:   id,
			Actor:        entity.ActorHuman,
			// Or it is a row under the account just emptied.
			NotStored: true,
		})
	}
	if c.queue != nil {
		select {
		case c.filesNotify <- struct{}{}:
		default:
		}
		return nil
	}
	c.detach(func() { c.removeDeletedFiles(ctx) })
	return nil
}

// endAccountSlackTokens ends the tokens of a deleted account's Slack links,
// before they are cleared with it.
func (c *controller) endAccountSlackTokens(ctx context.Context, userID int64) {
	if c.slackLinks == nil {
		return
	}
	// Never for an account that is there; a read that fails ends none, and
	// the clearing reports it.
	if deleted, err := c.repository.AccountDeleted(ctx, userID); err == nil && deleted {
		c.slackLinks.End(ctx, func(l entity.SlackLink) bool { return l.UserID == userID })
	}
}

// emptiable refuses the accounts that are never emptied.
func emptiable(userID int64) error {
	if userID <= 0 {
		return errInvalidAccount
	}
	if userID == rootaccount.ID {
		return &entity.AccountDeletionError{Message: "The root account belongs to the server and cannot be emptied"}
	}
	return nil
}

// CountAccountData is what EmptyAccount would delete now, by kind.
func (c *controller) CountAccountData(ctx context.Context, userID int64) (map[string]int64, error) {
	if err := emptiable(userID); err != nil {
		return nil, err
	}
	return c.repository.CountAccountData(ctx, userID)
}

// AddOnEmptyAccount is Host.EmptyAccount of the add-on by, of the controller c
// answers.
func AddOnEmptyAccount(c func() AccountDeletionController, by string) func(context.Context, int64, base.AccountCheck) error {
	return func(ctx context.Context, userID int64, stillDue base.AccountCheck) error {
		return asAddOn(stillDue, func(check base.AccountCheck) error { return c().EmptyAccount(ctx, userID, by, check) })
	}
}

// AddOnMoveWorkspace is Host.MoveWorkspace, as AddOnEmptyAccount is the other.
func AddOnMoveWorkspace(c func() WorkspaceController, by string) func(ctx context.Context, workspaceID, from, to int64, allowed base.AccountCheck) error {
	return func(ctx context.Context, workspaceID, from, to int64, allowed base.AccountCheck) error {
		return asAddOn(allowed, func(check base.AccountCheck) error { return c().MoveWorkspace(ctx, workspaceID, from, to, by, check) })
	}
}

// asAddOn runs do with an add-on's check, and answers its error as an add-on
// reads one; the check's own goes back as the add-on gave it.
func asAddOn(asked base.AccountCheck, do func(check base.AccountCheck) error) error {
	var refused error
	check := asked
	if asked != nil {
		check = func(tx base.Tx) error {
			refused = asked(tx)
			return refused
		}
	}
	err := do(check)
	switch {
	case err == nil:
		return nil
	case refused != nil && errors.Is(err, refused):
		return err
	}
	return addonread.Error(err)
}

// AddOnAccountContents is Host.AccountContents, of the controller c answers.
func AddOnAccountContents(c func() AccountDeletionController) func(context.Context, int64) (map[string]int64, error) {
	return func(ctx context.Context, userID int64) (map[string]int64, error) {
		counts, err := c().CountAccountData(ctx, userID)
		if err != nil {
			return nil, addonread.Error(err)
		}
		return counts, nil
	}
}

// RemoveDeletedFiles removes the files deleted accounts left, each with its
// row once it is gone. One that fails keeps its row, and is tried at the next
// call; it answers, for each store, how many removals failed and why. A file its store
// will never remove does not keep the others, nor does a store that is down,
// or not on this server. Two at once do the same work twice, and no harm.
func (c *controller) RemoveDeletedFiles(ctx context.Context) error {
	var failed []error
	for _, store := range model.FileStores {
		failed = append(failed, c.removeDeletedFilesIn(ctx, store))
	}
	return errors.Join(failed...)
}

func (c *controller) removeDeletedFilesIn(ctx context.Context, store string) error {
	remove := c.fileRemover(store)
	var first error
	var firstKey string
	after, inARow, left := "", 0, 0
	failed := func() error {
		if first == nil {
			return nil
		}
		return fmt.Errorf("%d %s removals failed, listed in deleted_files; the first: %w", left, store, storage.Keyless(first, firstKey))
	}
	for {
		files, err := c.repository.ListDeletedFiles(ctx, store, after, deletedFilesPage)
		if err != nil {
			return errors.Join(failed(), err)
		}
		if len(files) == 0 {
			return failed()
		}
		if remove == nil {
			return errNoFileStore
		}
		for _, f := range files {
			after = f.StorageKey
			err := remove(f.StorageKey)
			refused := err != nil
			if err == nil {
				err = c.repository.ForgetDeletedFile(ctx, f)
			}
			if err == nil {
				inARow = 0
				if store == model.FileStoreImports {
					// An upload no import has any more. Its mark joins it to the line
					// that says it was stored.
					audit.SuccessFromContext(ctx, audit.AccountImportFileDelete).Str("file", svclog.Mark(f.StorageKey)).Msg("an import's file deleted")
				}
				continue
			}
			if first == nil {
				first, firstKey = err, f.StorageKey
			}
			left++
			if inARow++; inARow == deletedFilesGiveUp {
				// A store that still removes is refusing these files, not
				// failing: stopping here would keep every file after them. A
				// row that cannot be forgotten is the database failing.
				if !refused || remove(removalProbeKey) != nil {
					return failed()
				}
				inARow = 0
			}
		}
	}
}

// fileRemover removes a file of store by its key; nil when this server has no
// such store.
func (c *controller) fileRemover(store string) func(key string) error {
	svc := map[string]storage.Service{
		model.FileStoreAttachments: c.storage,
		model.FileStoreSkills:      c.skillStorage,
		model.FileStorePano:        c.panoStorage,
		model.FileStoreHooks:       c.hookStorage,
		model.FileStoreAvatars:     c.avatarStorage,
		model.FileStoreImports:     c.importStorage,
	}[store]
	if svc == nil {
		return nil
	}
	return func(key string) error { return storage.Remove(svc, key) }
}
