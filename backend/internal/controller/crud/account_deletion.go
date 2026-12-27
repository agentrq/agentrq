// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io/fs"
	"strings"
	"time"

	"github.com/mustafaturan/fq"
	"github.com/mustafaturan/monoflake"
	zlog "github.com/rs/zerolog/log"

	"github.com/agentrq/agentrq/backend/audit"
	"github.com/agentrq/agentrq/backend/internal/controller/machine"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/data/rootaccount"
	"github.com/agentrq/agentrq/backend/internal/service/recovery"
	"github.com/agentrq/agentrq/backend/internal/service/storage"
)

// errInvalidAccount is a request naming no account.
const errInvalidAccount err = "invalid account"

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

// AccountDeletionController deletes an account with everything it owns.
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
			c.removeDeletedFiles(ctx)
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
		data, err := c.queue.Pop(ctx, accountDeletionQueueID)
		switch {
		case err == nil && len(data) == 8:
			userID := int64(binary.BigEndian.Uint64(data))
			if _, here := c.deletionsHere.LoadAndDelete(userID); !here && held {
				select {
				case <-ctx.Done():
					return
				case <-reconnected:
					held = false
				}
			}
			if c.finishAccountDeletion(ctx, userID) {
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
	// Only once their rows are gone, or a daemon whose socket closed would
	// be let back in.
	machine.StopAll(c.machines, gone.Sessions, gone.MachineIDs)
	if gone.GitLab != nil {
		c.revokeGitLab(ctx, *gone.GitLab)
	}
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

// keyless is a removal's error with the file's key left out: the key is the
// file's public link, and a disk's or a bucket's error can carry it. The row in
// deleted_files holds it.
type keyless struct {
	err error
	key string
}

// withoutKey drops a disk's path whole, as it need not spell the key with
// slashes, and takes the key out of any other error's text.
func withoutKey(err error, key string) error {
	var pe *fs.PathError
	if errors.As(err, &pe) {
		err = pe.Err
	}
	return keyless{err, key}
}

func (k keyless) Error() string { return strings.ReplaceAll(k.err.Error(), k.key, "<key>") }

func (k keyless) Unwrap() error { return k.err }

func (c *controller) removeDeletedFilesIn(ctx context.Context, store string) error {
	remove := c.fileRemover(store)
	var first error
	var firstKey string
	after, inARow, left := "", 0, 0
	failed := func() error {
		if first == nil {
			return nil
		}
		return fmt.Errorf("%d %s removals failed, listed in deleted_files; the first: %w", left, store, withoutKey(first, firstKey))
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
	}[store]
	if svc == nil {
		return nil
	}
	return func(key string) error { return storage.Remove(svc, key) }
}
