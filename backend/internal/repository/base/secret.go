// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"context"
	"errors"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/agentrq/agentrq/backend/internal/data/model"
)

// ErrSecretExists is a secret saved under a name the account already has.
var ErrSecretExists = errors.New("secret exists")

// ListSecrets returns an account's secrets, by name.
func (r *repository) ListSecrets(ctx context.Context, userID int64) ([]model.Secret, error) {
	secrets := []model.Secret{}
	err := r.conn(ctx).Where("user_id = ?", userID).Order("name asc").Find(&secrets).Error
	return secrets, err
}

// CountSecrets counts an account's secrets.
func (r *repository) CountSecrets(ctx context.Context, userID int64) (int64, error) {
	var n int64
	err := r.conn(ctx).Model(&model.Secret{}).Where("user_id = ?", userID).Count(&n).Error
	return n, err
}

// GetSecret returns one of an account's secrets, or ErrNotFound.
func (r *repository) GetSecret(ctx context.Context, id, userID int64) (model.Secret, error) {
	var s model.Secret
	err := r.conn(ctx).Where("id = ? AND user_id = ?", id, userID).First(&s).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return model.Secret{}, ErrNotFound
	}
	return s, err
}

// GetSecretByName returns an account's secret of that name, or ErrNotFound.
func (r *repository) GetSecretByName(ctx context.Context, userID int64, name string) (model.Secret, error) {
	var s model.Secret
	err := r.conn(ctx).Where("user_id = ? AND name = ?", userID, name).First(&s).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return model.Secret{}, ErrNotFound
	}
	return s, err
}

// ListSecretsByName returns those of an account's secrets named in names.
func (r *repository) ListSecretsByName(ctx context.Context, userID int64, names []string) ([]model.Secret, error) {
	secrets := []model.Secret{}
	if len(names) == 0 {
		return secrets, nil
	}
	err := r.conn(ctx).Where("user_id = ? AND name IN ?", userID, names).Find(&secrets).Error
	return secrets, err
}

// CreateSecret stores s, or returns ErrSecretExists when the account has a
// secret of that name. The unique index decides, so two saves at once
// cannot both get in.
func (r *repository) CreateSecret(ctx context.Context, s model.Secret) error {
	res := r.conn(ctx).Clauses(clause.OnConflict{DoNothing: true}).Create(&s)
	if res.Error == nil && res.RowsAffected == 0 {
		return ErrSecretExists
	}
	return res.Error
}

// SetSecretValue replaces a secret's value, and returns ErrNotFound when it
// is gone.
func (r *repository) SetSecretValue(ctx context.Context, id, userID int64, value string) error {
	res := r.conn(ctx).Model(&model.Secret{}).Where("id = ? AND user_id = ?", id, userID).
		Updates(map[string]any{"value": value, "updated_at": time.Now()})
	if res.Error == nil && res.RowsAffected == 0 {
		return ErrNotFound
	}
	return res.Error
}

// DeleteSecret removes one of an account's secrets, and returns ErrNotFound
// when there is none.
func (r *repository) DeleteSecret(ctx context.Context, id, userID int64) error {
	res := r.conn(ctx).Where("id = ? AND user_id = ?", id, userID).Delete(&model.Secret{})
	if res.Error == nil && res.RowsAffected == 0 {
		return ErrNotFound
	}
	return res.Error
}

// CreateSecretRequest stores an agent's request for a secret.
func (r *repository) CreateSecretRequest(ctx context.Context, req model.SecretRequest) error {
	return r.conn(ctx).Create(&req).Error
}

// GetSecretRequest returns the open request with that token hash, for that
// account: not used and not expired at now. Anything else is ErrNotFound,
// so another account's link reads as one that never existed.
func (r *repository) GetSecretRequest(ctx context.Context, tokenHash string, userID int64, now time.Time) (model.SecretRequest, error) {
	var req model.SecretRequest
	err := r.conn(ctx).
		Where("token_hash = ? AND user_id = ? AND used_at IS NULL AND expires_at > ?", tokenHash, userID, now).
		First(&req).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return model.SecretRequest{}, ErrNotFound
	}
	return req, err
}

// UseSecretRequest marks an open request used at now, and returns
// ErrNotFound when it is not open: the check is in the UPDATE, so of two
// answers at once only one wins.
func (r *repository) UseSecretRequest(ctx context.Context, id, userID int64, now time.Time) error {
	res := r.conn(ctx).Model(&model.SecretRequest{}).
		Where("id = ? AND user_id = ? AND used_at IS NULL AND expires_at > ?", id, userID, now).
		Update("used_at", now)
	if res.Error == nil && res.RowsAffected == 0 {
		return ErrNotFound
	}
	return res.Error
}

// AnswerSecretRequest claims an open request and keeps s, its answer, under
// its name, replacing the value kept, in one transaction: a request is spent
// only with its value saved, and of two answers at once only one wins.
// ErrNotFound is a request no longer open.
func (r *repository) AnswerSecretRequest(ctx context.Context, id int64, now time.Time, s model.Secret) error {
	return r.conn(ctx).Transaction(func(tx *gorm.DB) error {
		res := tx.Model(&model.SecretRequest{}).
			Where("id = ? AND user_id = ? AND used_at IS NULL AND expires_at > ?", id, s.UserID, now).
			Update("used_at", now)
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return ErrNotFound
		}
		return tx.Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "user_id"}, {Name: "name"}},
			DoUpdates: clause.AssignmentColumns([]string{"value", "updated_at"}),
		}).Create(&s).Error
	})
}

// DeleteSecretRequestsBefore removes the requests that expired before t.
func (r *repository) DeleteSecretRequestsBefore(ctx context.Context, t time.Time) error {
	return r.conn(ctx).Where("expires_at < ?", t).Delete(&model.SecretRequest{}).Error
}
