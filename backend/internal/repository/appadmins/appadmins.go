// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Package appadmins keeps the admins who sign in with OIDC, in _app_admins,
// and the provider they sign in with, in _app_admin_oidc.
package appadmins

import (
	"context"
	"time"

	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/dbconn"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// _oidcID is the provider's one row.
const _oidcID = 1

// Repository reads and writes the admins and their provider.
type Repository interface {
	// List is every admin, the deleted ones too, oldest first.
	List(ctx context.Context) ([]model.AppAdmin, error)
	// Create writes admin unless its email is taken, and reports whether it
	// did.
	Create(ctx context.Context, admin model.AppAdmin) (bool, error)
	// Delete marks an active admin deleted at at, with DeletedEmail for its
	// email, and reports whether there was one: a deleted one never changes.
	Delete(ctx context.Context, id int64, at time.Time) (bool, error)
	// EraseDeleted erases the addresses v0.28.3 kept, after a prefix, in the
	// rows of the admins it deleted.
	EraseDeleted(ctx context.Context) error
	// Active reports whether id is an admin that is not deleted, and the
	// provider is on and still the one of signInID.
	Active(ctx context.Context, id, signInID int64) (bool, error)
	// SignIn stamps the active admin with email as signed in at at, and
	// returns its id, or 0 when there is none.
	SignIn(ctx context.Context, email string, at time.Time) (int64, error)
	// OIDC is the provider; the zero value when none was ever saved.
	OIDC(ctx context.Context) (model.AppAdminOIDC, error)
	SaveOIDC(ctx context.Context, provider model.AppAdminOIDC) error
}

type repository struct {
	db dbconn.DBConn
}

// New returns the repository on db.
func New(db dbconn.DBConn) Repository {
	return &repository{db: db}
}

func (r *repository) conn(ctx context.Context) *gorm.DB {
	return r.db.Conn(ctx).WithContext(ctx)
}

func (r *repository) List(ctx context.Context) ([]model.AppAdmin, error) {
	var admins []model.AppAdmin
	err := r.conn(ctx).Order("id").Find(&admins).Error
	return admins, err
}

func (r *repository) Create(ctx context.Context, admin model.AppAdmin) (bool, error) {
	res := r.conn(ctx).Clauses(clause.OnConflict{DoNothing: true}).Create(&admin)
	return res.RowsAffected == 1, res.Error
}

func (r *repository) Delete(ctx context.Context, id int64, at time.Time) (bool, error) {
	res := r.conn(ctx).Model(&model.AppAdmin{}).Where("id = ? AND deleted_at IS NULL", id).
		UpdateColumns(map[string]any{"email": model.DeletedEmail(id), "deleted_at": at})
	return res.RowsAffected == 1, res.Error
}

func (r *repository) EraseDeleted(ctx context.Context) error {
	var deleted []model.AppAdmin
	if err := r.conn(ctx).Where("deleted_at IS NOT NULL").Find(&deleted).Error; err != nil {
		return err
	}
	for _, a := range deleted {
		if a.Email == model.DeletedEmail(a.ID) {
			continue
		}
		if err := r.conn(ctx).Model(&model.AppAdmin{}).Where("id = ?", a.ID).UpdateColumn("email", model.DeletedEmail(a.ID)).Error; err != nil {
			return err
		}
	}
	return nil
}

func (r *repository) Active(ctx context.Context, id, signInID int64) (bool, error) {
	var n int64
	err := r.conn(ctx).Model(&model.AppAdmin{}).Where("id = ? AND deleted_at IS NULL", id).
		Where("EXISTS (SELECT 1 FROM _app_admin_oidc p WHERE p.id = ? AND p.enabled = ? AND p.sign_in_id = ?)", _oidcID, true, signInID).
		Count(&n).Error
	return n == 1, err
}

func (r *repository) SignIn(ctx context.Context, email string, at time.Time) (int64, error) {
	var admins []model.AppAdmin
	if err := r.conn(ctx).Where("email = ? AND deleted_at IS NULL", email).Find(&admins).Error; err != nil || len(admins) == 0 {
		return 0, err
	}
	// Matched again on deleted_at: one deleted since the read signs in no more.
	res := r.conn(ctx).Model(&model.AppAdmin{}).Where("id = ? AND deleted_at IS NULL", admins[0].ID).UpdateColumn("last_signed_in_at", at)
	if res.Error != nil || res.RowsAffected == 0 {
		return 0, res.Error
	}
	return admins[0].ID, nil
}

func (r *repository) OIDC(ctx context.Context) (model.AppAdminOIDC, error) {
	var rows []model.AppAdminOIDC
	if err := r.conn(ctx).Where("id = ?", _oidcID).Find(&rows).Error; err != nil || len(rows) == 0 {
		return model.AppAdminOIDC{}, err
	}
	return rows[0], nil
}

func (r *repository) SaveOIDC(ctx context.Context, provider model.AppAdminOIDC) error {
	provider.ID = _oidcID
	return r.conn(ctx).Clauses(clause.OnConflict{UpdateAll: true}).Create(&provider).Error
}
