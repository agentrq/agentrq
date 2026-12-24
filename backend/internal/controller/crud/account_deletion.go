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

// AccountDeletionController deletes an account with everything it owns.
type AccountDeletionController interface {
	DeleteAccount(ctx context.Context, req entity.DeleteAccountRequest) (*entity.DeleteAccountResponse, error)
	ClearDeletedAccount(ctx context.Context, userID int64) error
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
	auditedFor(ctx, audit.AccountDelete, uid).Int("workspaces", len(gone.WorkspaceIDs)).Int("machines", len(gone.MachineIDs)).
		Msg("account deleted")
	c.emitEvent(ctx, entity.CRUDEvent{
		Action:       entity.ActionAccountDelete,
		UserID:       uid,
		ResourceType: entity.ResourceUser,
		ResourceID:   uid,
		Actor:        entity.ActorHuman,
	})
	// An account may have thousands of files, each a call to the bucket: the
	// person does not wait, and their request ending does not stop it.
	c.detach(func() { c.purgeAccount(context.WithoutCancel(ctx), uid, gone) })
	return &entity.DeleteAccountResponse{WorkspaceIDs: gone.WorkspaceIDs, MachineIDs: gone.MachineIDs}, nil
}

// ClearDeletedAccount deletes what was written for an account after its
// deletion. One that is not deleted, or whose row is purged, has nothing.
func (c *controller) ClearDeletedAccount(ctx context.Context, userID int64) error {
	gone, err := c.repository.ClearDeletedAccount(ctx, userID, time.Now().UTC())
	if errors.Is(err, entity.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	c.purgeAccount(ctx, userID, gone)
	return nil
}

// purgeAccount removes what a deleted account's rows named outside the
// database, now that nothing there names it any more.
func (c *controller) purgeAccount(ctx context.Context, userID int64, gone model.DeletedAccount) {
	for workspaceID, atts := range gone.Attachments {
		for _, a := range atts {
			storage.DeleteAttachment(c.storage, workspaceID, a.TaskID, a.ID)
		}
	}
	c.purge(gone.SkillFiles)
	c.purgePano(gone.PanoFiles)
	if c.hookStorage != nil {
		for _, key := range gone.HookModules {
			_ = c.hookStorage.Delete(key)
		}
	}
	if c.avatars != nil && gone.Picture != "" {
		if err := c.avatars.Remove(ctx, userID, gone.Picture); err != nil {
			zlog.Warn().Err(err).Msg("Could not remove a deleted account's sign-in picture")
		}
	}
	if gone.GitLab != nil {
		c.revokeGitLab(ctx, *gone.GitLab)
	}
}
