// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Package appconfigs keeps the server's config, in _app_configurations, and
// the versions of it that were replaced, in _app_configuration_histories.
package appconfigs

import (
	"context"
	"fmt"
	"slices"

	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/accounts"
	"github.com/agentrq/agentrq/backend/internal/repository/dbconn"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/logger"
)

// Repository reads and writes the config and its history.
type Repository interface {
	// List is every block of the config, by key.
	List(ctx context.Context) ([]model.AppConfiguration, error)
	// Unused reports whether the database is a new server's: it holds no
	// config, no account and no workspace. A release from before the config
	// was stored left the last two alone.
	Unused(ctx context.Context) (bool, error)
	// Change writes the blocks change makes of the config as it is, one
	// caller at a time: another instance's waits, and then sees these. It
	// adds no version to the history, so only a start calls it.
	Change(ctx context.Context, change func(current []model.AppConfiguration) ([]model.AppConfiguration, error)) error
	// Replace writes the changed blocks and adds replaced to the history as
	// its next version, keeping the newest keep. It writes nothing and
	// reports false when the config is no longer current, as List gave it.
	Replace(ctx context.Context, current, changed []model.AppConfiguration, replaced model.AppConfigurationHistory, keep int64) (bool, error)
	// Histories is every version kept, newest first, without Val.
	Histories(ctx context.Context) ([]model.AppConfigurationHistory, error)
	// History is one version, or nil when it is not kept.
	History(ctx context.Context, version int64) (*model.AppConfigurationHistory, error)
}

type repository struct {
	db dbconn.DBConn
}

// New returns the repository on db.
func New(db dbconn.DBConn) Repository {
	return &repository{db: db}
}

type quietKey struct{}

// Quiet is ctx whose queries are not logged, nor reported when they fail: for
// a read repeated every few seconds, whose caller warns once of an outage.
func Quiet(ctx context.Context) context.Context {
	return context.WithValue(ctx, quietKey{}, true)
}

func (r *repository) conn(ctx context.Context) *gorm.DB {
	db := r.db.Conn(ctx).WithContext(ctx)
	if ctx.Value(quietKey{}) != nil {
		db = db.Session(&gorm.Session{Logger: logger.Discard})
	}
	return db
}

func list(tx *gorm.DB) ([]model.AppConfiguration, error) {
	var rows []model.AppConfiguration
	err := tx.Order("config_key").Find(&rows).Error
	return rows, err
}

func (r *repository) List(ctx context.Context) ([]model.AppConfiguration, error) {
	return list(r.conn(ctx))
}

func (r *repository) Unused(ctx context.Context) (bool, error) {
	db := r.conn(ctx)
	for _, m := range []any{&model.AppConfiguration{}, &model.Workspace{}} {
		var n int64
		if err := db.Unscoped().Model(m).Count(&n).Error; err != nil || n > 0 {
			return false, err
		}
	}
	any, err := accounts.Any(db)
	return err == nil && !any, err
}

// changeLockKey is the Postgres advisory lock lock takes. It must never
// change: instances of two releases have to agree on it.
const changeLockKey int64 = 0x61707063666773 // "appcfgs"

// Lock keeps every other change to the config waiting until tx ends. Row locks
// alone would miss the rows another instance is adding. On SQLite a write that
// changes nothing takes the one writer's lock: a transaction that reads first
// can't wait for it later.
func Lock(tx *gorm.DB) error {
	take := func() error { return tx.Exec("UPDATE _app_configurations SET nonce = nonce WHERE 1 = 0").Error }
	if tx.Name() == "postgres" {
		take = func() error { return tx.Exec("SELECT pg_advisory_xact_lock(?)", changeLockKey).Error }
	}
	if err := take(); err != nil {
		return fmt.Errorf("take the config lock: %w", err)
	}
	return nil
}

func (r *repository) Change(ctx context.Context, change func(current []model.AppConfiguration) ([]model.AppConfiguration, error)) error {
	return r.conn(ctx).Transaction(func(tx *gorm.DB) error {
		if err := Lock(tx); err != nil {
			return err
		}
		// An older release's save waits for these alone, in Replace.
		rows, err := list(tx.Clauses(clause.Locking{Strength: clause.LockingStrengthUpdate}))
		if err != nil {
			return fmt.Errorf("read config: %w", err)
		}
		changed, err := change(rows)
		if err != nil {
			return err
		}
		for _, row := range changed {
			if err := tx.Clauses(clause.OnConflict{UpdateAll: true}).Create(&row).Error; err != nil {
				return fmt.Errorf("store config %s: %w", row.ConfigKey, err)
			}
		}
		return nil
	})
}

func (r *repository) Replace(ctx context.Context, current, changed []model.AppConfiguration, replaced model.AppConfigurationHistory, keep int64) (bool, error) {
	ok := false
	err := r.conn(ctx).Transaction(func(tx *gorm.DB) error {
		if err := Lock(tx); err != nil {
			return err
		}
		rows, err := list(tx.Clauses(clause.Locking{Strength: clause.LockingStrengthUpdate}))
		if err != nil || !slices.Equal(rows, current) {
			return err
		}
		if err := tx.Clauses(clause.OnConflict{UpdateAll: true}).Create(&changed).Error; err != nil {
			return err
		}
		if err := tx.Create(&replaced).Error; err != nil {
			return err
		}
		ok = true
		return tx.Where("version <= ?", replaced.Version-keep).Delete(&model.AppConfigurationHistory{}).Error
	})
	return ok && err == nil, err
}

func (r *repository) Histories(ctx context.Context) ([]model.AppConfigurationHistory, error) {
	var rows []model.AppConfigurationHistory
	err := r.conn(ctx).Omit("val").Order("version DESC").Find(&rows).Error
	return rows, err
}

func (r *repository) History(ctx context.Context, version int64) (*model.AppConfigurationHistory, error) {
	var rows []model.AppConfigurationHistory
	if err := r.conn(ctx).Where("version = ?", version).Find(&rows).Error; err != nil || len(rows) == 0 {
		return nil, err
	}
	return &rows[0], nil
}
