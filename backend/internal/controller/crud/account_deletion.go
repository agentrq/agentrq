// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"context"
	"encoding/binary"
	"errors"
	"time"

	"github.com/mustafaturan/fq"
	"github.com/mustafaturan/monoflake"
	zlog "github.com/rs/zerolog/log"

	"github.com/agentrq/agentrq/backend/audit"
	"github.com/agentrq/agentrq/backend/internal/controller/machine"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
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

	// deletedFilesPage is how many files are read at a time.
	deletedFilesPage = 500
	// deletedFilesGiveUp is how many removals may fail in a row before the
	// rest wait for the next day: the store itself is failing.
	deletedFilesGiveUp = 20
)

// AccountDeletionController deletes an account with everything it owns.
type AccountDeletionController interface {
	// DeleteAccount marks the account deleted and queues the rest.
	DeleteAccount(ctx context.Context, req entity.DeleteAccountRequest) error
	// StartAccountDeletions starts the worker that deletes the rest of the
	// queued accounts, those queued before a restart too, until ctx ends.
	StartAccountDeletions(ctx context.Context)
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
	if req.Confirmation != entity.AccountDeletionPhrase {
		return &entity.AccountDeletionError{Message: "Type " + entity.AccountDeletionPhrase + " to delete your account"}
	}
	if err := c.repository.DeleteAccount(ctx, uid, time.Now().UTC()); err != nil {
		return err
	}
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
	c.detach(func() { c.finishAccountDeletion(ctx, userID) })
}

func (c *controller) StartAccountDeletions(ctx context.Context) {
	if c.queue != nil {
		go c.runAccountDeletions(ctx)
	}
}

// runAccountDeletions works the queue one account at a time, until ctx ends
// or the queue closes.
func (c *controller) runAccountDeletions(ctx context.Context) {
	for {
		data, err := c.queue.Pop(ctx, accountDeletionQueueID)
		switch {
		case err == nil && len(data) == 8:
			c.finishAccountDeletion(ctx, int64(binary.BigEndian.Uint64(data)))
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

// finishAccountDeletion deletes what a deleted account left. What still fails
// after deletionAttempts, or a shutdown cuts short, the daily job does, which
// also runs soon after each start.
func (c *controller) finishAccountDeletion(ctx context.Context, userID int64) {
	for attempt := 1; ; attempt++ {
		err := c.ClearDeletedAccount(ctx, userID)
		if err == nil {
			break
		}
		zlog.Error().Err(err).Str("user_id", monoflake.ID(userID).String()).Int("attempt", attempt).Msg("Could not delete a deleted account's data")
		if attempt == deletionAttempts {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(c.deletionRetry):
		}
	}
	if err := c.RemoveDeletedFiles(ctx); err != nil {
		zlog.Warn().Err(err).Msg("Could not remove every file of a deleted account; tried again daily")
	}
}

// ClearDeletedAccount deletes every row a deleted account still has but its
// own, stops the agents on its machines and revokes its GitLab token, leaving
// its files to RemoveDeletedFiles. One that is not deleted, or whose row is
// purged, has nothing.
func (c *controller) ClearDeletedAccount(ctx context.Context, userID int64) error {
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

// RemoveDeletedFiles removes the files deleted accounts left, each with its
// row once it is gone. One that fails keeps its row, and is tried at the next
// call; it answers the first failure. Two at once do the same work twice, and
// no harm.
func (c *controller) RemoveDeletedFiles(ctx context.Context) error {
	var after model.DeletedFile
	var failed error
	inARow := 0
	for {
		files, err := c.repository.ListDeletedFiles(ctx, after, deletedFilesPage)
		if err != nil {
			return err
		}
		if len(files) == 0 {
			return failed
		}
		for _, f := range files {
			err := c.removeDeletedFile(f)
			if err == nil {
				err = c.repository.ForgetDeletedFile(ctx, f)
			}
			if err == nil {
				inARow = 0
				continue
			}
			if failed == nil {
				failed = err
			}
			if inARow++; inARow == deletedFilesGiveUp {
				return failed
			}
		}
		after = files[len(files)-1]
	}
}

func (c *controller) removeDeletedFile(f model.DeletedFile) error {
	if f.Store == model.FileStoreAttachments {
		return storage.RemoveAttachment(c.storage, f.StorageKey)
	}
	store := map[string]storage.Service{
		model.FileStoreSkills:  c.skillStorage,
		model.FileStorePano:    c.panoStorage,
		model.FileStoreHooks:   c.hookStorage,
		model.FileStoreAvatars: c.avatarStorage,
	}[f.Store]
	if store == nil {
		return errNoFileStore
	}
	return storage.Remove(store, f.StorageKey)
}
