// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"context"
	"errors"
	"time"

	"github.com/mustafaturan/monoflake"
	zlog "github.com/rs/zerolog/log"

	"github.com/agentrq/agentrq/backend/audit"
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
	// deletedFilesPage is how many files are read at a time.
	deletedFilesPage = 500
	// deletedFilesGiveUp is how many removals may fail in a row before the
	// rest wait for the next day: the store itself is failing.
	deletedFilesGiveUp = 20
)

// AccountDeletionController deletes an account with everything it owns.
type AccountDeletionController interface {
	DeleteAccount(ctx context.Context, req entity.DeleteAccountRequest) (*entity.DeleteAccountResponse, error)
	ClearDeletedAccount(ctx context.Context, userID int64) error
	RemoveDeletedFiles(ctx context.Context) error
}

// DeleteAccount deletes every row and file of the account, once its owner
// typed AccountDeletionPhrase. Only its row in users stays, with the email
// marked as deleted, until the daily purge removes that too.
func (c *controller) DeleteAccount(ctx context.Context, req entity.DeleteAccountRequest) (*entity.DeleteAccountResponse, error) {
	uid := monoflake.IDFromBase62(req.UserID).Int64()
	if uid <= 0 {
		return nil, errInvalidAccount
	}
	if req.Confirmation != entity.AccountDeletionPhrase {
		return nil, &entity.AccountDeletionError{Message: "Type " + entity.AccountDeletionPhrase + " to delete your account"}
	}
	gone, err := c.repository.DeleteAccount(ctx, uid, time.Now().UTC())
	if err != nil {
		return nil, err
	}
	if c.accountDeleted != nil {
		c.accountDeleted(uid)
	}
	auditedFor(ctx, audit.AccountDelete, uid).Int("workspaces", gone.Workspaces).Int("machines", len(gone.MachineIDs)).
		Msg("account deleted")
	c.emitEvent(ctx, entity.CRUDEvent{
		Action:       entity.ActionAccountDelete,
		UserID:       uid,
		ResourceType: entity.ResourceUser,
		ResourceID:   uid,
		Actor:        entity.ActorHuman,
	})
	// An account may have thousands of files, each a call to the bucket: the
	// person does not wait, and their request ending does not stop it. What a
	// restart or a failure leaves, the daily job removes.
	c.detach(func() {
		ctx := context.WithoutCancel(ctx)
		c.forgetGitLab(ctx, gone)
		if err := c.RemoveDeletedFiles(ctx); err != nil {
			zlog.Warn().Err(err).Msg("Could not remove every file of a deleted account; tried again daily")
		}
	})
	rs := &entity.DeleteAccountResponse{MachineIDs: gone.MachineIDs}
	for _, s := range gone.Sessions {
		rs.Sessions = append(rs.Sessions, entity.MachineSession{MachineID: s.MachineID, ID: monoflake.ID(s.ID).String()})
	}
	return rs, nil
}

// ClearDeletedAccount deletes what was written for an account after its
// deletion, leaving its files to RemoveDeletedFiles. One that is not deleted,
// or whose row is purged, has nothing.
func (c *controller) ClearDeletedAccount(ctx context.Context, userID int64) error {
	gone, err := c.repository.ClearDeletedAccount(ctx, userID, time.Now().UTC())
	if errors.Is(err, entity.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	c.forgetGitLab(ctx, gone)
	return nil
}

func (c *controller) forgetGitLab(ctx context.Context, gone model.DeletedAccount) {
	if gone.GitLab != nil {
		c.revokeGitLab(ctx, *gone.GitLab)
	}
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
