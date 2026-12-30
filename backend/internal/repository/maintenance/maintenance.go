// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Package maintenance keeps maintenance mode in the database: its one row,
// the servers that have seen it begin, and the guards, a trigger on every
// table that refuses each write whose transaction does not carry an admin's
// pass (dbconn.Guard gives it).
//
// The refusal never reads the row: a transaction with an older snapshot would
// read "off" there. It lies in the trigger, and putting one on waits for every
// write to that table still open, so once all are on nothing can still land.
package maintenance

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/logger"

	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/data/writepass"
	"github.com/agentrq/agentrq/backend/internal/repository/dbconn"
)

// The phases of model.ServerMaintenance.
const (
	PhaseOff     = "off"
	PhaseClosing = "closing"
	PhaseOn      = "on"
)

const (
	// ErrPhase is a step that does not follow from where maintenance stands.
	ErrPhase err = "maintenance: it was switched on or off meanwhile"
	// ErrBusy is a table whose guard waits for a write still open.
	ErrBusy err = "maintenance: a write to the table is still open"
)

// Open are the tables with no guard: a cluster's servers prove in them, every
// second, that they are alive, and would stop without them. They hold nothing
// of anybody's, and a server makes them anew.
var Open = []string{"cluster_instances", "cluster_node_leases", "cluster_member_lists", "cluster_notices"}

const (
	rowID = 1
	guard = "agentrq_maintenance_guard"

	// A lock is asked for this long at a time: while it is waited for, every
	// other statement on the table waits behind it.
	sqlLockTimeout = "SET LOCAL lock_timeout = '2s'"
	// Reads wait behind this one too, and nobody waits for a guard to go.
	pgCleanTimeout = "SET LOCAL lock_timeout = '100ms'"

	pgRefuse = `CREATE OR REPLACE FUNCTION ` + guard + `() RETURNS trigger LANGUAGE plpgsql AS $guard$
BEGIN
	IF current_setting('` + dbconn.PassSetting + `', true) = 'on' THEN
		RETURN NULL;
	END IF;
	RAISE EXCEPTION '` + dbconn.RefusalMark + `, nothing was saved' USING ERRCODE = 'AR503';
END $guard$`
	// The same function let through: switching off waits for no table, though
	// a dump that still reads them would hold up every DROP TRIGGER.
	pgLetThrough = `CREATE OR REPLACE FUNCTION ` + guard + `() RETURNS trigger LANGUAGE plpgsql AS $guard$
BEGIN
	RETURN NULL;
END $guard$`

	pgTables = `SELECT c.relname AS name,
	EXISTS (SELECT 1 FROM pg_trigger t WHERE t.tgrelid = c.oid AND t.tgname = '` + guard + `') AS placed,
	EXISTS (SELECT 1 FROM pg_trigger t JOIN pg_proc p ON p.oid = t.tgfoid
		WHERE t.tgrelid = c.oid AND t.tgname = '` + guard + `' AND t.tgenabled IN ('O', 'A') AND p.prosrc LIKE '%RAISE EXCEPTION%') AS guarded
FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
WHERE n.nspname = current_schema() AND c.relkind IN ('r', 'p')
	AND NOT EXISTS (SELECT 1 FROM pg_depend d WHERE d.classid = 'pg_class'::regclass AND d.objid = c.oid AND d.deptype = 'e')
ORDER BY c.relname`
	pgLock  = "LOCK TABLE ? IN SHARE ROW EXCLUSIVE MODE"
	pgPlace = "CREATE TRIGGER " + guard + " BEFORE INSERT OR UPDATE OR DELETE OR TRUNCATE ON ? FOR EACH STATEMENT EXECUTE FUNCTION " + guard + "()"
	// Enabled, whatever switched it off.
	pgEnable = "ALTER TABLE ? ENABLE TRIGGER " + guard
	pgRemove = "DROP TRIGGER IF EXISTS " + guard + " ON ?"

	liteTables = `SELECT m.name AS name,
	(SELECT count(*) FROM sqlite_master t WHERE t.type = 'trigger' AND t.tbl_name = m.name AND t.name LIKE '` + guard + `%') > 0 AS placed,
	(SELECT count(*) FROM sqlite_master t WHERE t.type = 'trigger' AND t.tbl_name = m.name AND t.name LIKE '` + guard + `%') = 3 AS guarded
FROM sqlite_master m
WHERE m.type = 'table' AND m.name NOT LIKE 'sqlite_%' AND m.name <> '` + dbconn.PassTable + `' AND m.sql NOT LIKE 'CREATE VIRTUAL%'
ORDER BY m.name`
	litePassTable  = "CREATE TABLE IF NOT EXISTS " + dbconn.PassTable + " (id INTEGER PRIMARY KEY)"
	litePassRemove = "DROP TABLE IF EXISTS " + dbconn.PassTable
	liteRefuse     = " FOR EACH ROW WHEN NOT EXISTS (SELECT 1 FROM " + dbconn.PassTable + ") BEGIN SELECT RAISE(ABORT, '" + dbconn.RefusalMark + ", nothing was saved'); END"
	liteInsert     = "CREATE TRIGGER IF NOT EXISTS ? BEFORE INSERT ON ?" + liteRefuse
	liteUpdate     = "CREATE TRIGGER IF NOT EXISTS ? BEFORE UPDATE ON ?" + liteRefuse
	liteDelete     = "CREATE TRIGGER IF NOT EXISTS ? BEFORE DELETE ON ?" + liteRefuse
	liteRemove     = "DROP TRIGGER IF EXISTS ?"
)

type (
	// Repository reads and changes maintenance mode. Its writes carry the
	// admin's pass themselves.
	Repository interface {
		// State is the row, off when there is none yet, nor its table.
		State(ctx context.Context) (model.ServerMaintenance, error)
		// Begin has it closing, in the next round: ErrPhase unless it is off.
		Begin(ctx context.Context, m model.ServerMaintenance) (model.ServerMaintenance, error)
		// Describe changes what people are told while it lasts.
		Describe(ctx context.Context, message string, endsAt *time.Time) error
		// Shut puts the guards on every table and has it on. What it could
		// not guard yet, as a write is open there, is ErrBusy, with the
		// table's name: call it again.
		Shut(ctx context.Context, round int64) error
		// Reguard puts on the guards a table made meanwhile lacks.
		Reguard(ctx context.Context) error
		// End switches it off, at once.
		End(ctx context.Context) (model.ServerMaintenance, error)
		// Clean takes off the guards End left, which let everything through,
		// and is false while some are held.
		Clean(ctx context.Context) (bool, error)
		// Unguarded are the tables a write could still land in.
		Unguarded(ctx context.Context) ([]string, error)

		// Arrive notes a server that has seen the round begin, and Drained
		// that it has finished what it ran.
		Arrive(ctx context.Context, i model.ServerMaintenanceInstance) error
		Drained(ctx context.Context, id string, round int64) error
		Instances(ctx context.Context, round int64) ([]model.ServerMaintenanceInstance, error)
	}

	repository struct {
		db dbconn.DBConn
	}

	table struct {
		Name string
		// Placed is whether a guard is there, Guarded whether it refuses.
		Placed, Guarded bool
	}
)

// New returns the repository on db.
func New(db dbconn.DBConn) Repository { return &repository{db: db} }

func (r *repository) conn(ctx context.Context) *gorm.DB {
	return r.db.Conn(ctx).WithContext(writepass.WithAdmin(ctx))
}

func (r *repository) postgres(ctx context.Context) bool {
	return r.db.Conn(ctx).Dialector.Name() == "postgres"
}

func read(tx *gorm.DB) (model.ServerMaintenance, error) {
	rows := []model.ServerMaintenance{}
	if err := tx.Where("id = ?", rowID).Find(&rows).Error; err != nil {
		return model.ServerMaintenance{}, fmt.Errorf("maintenance: read it: %w", err)
	}
	if len(rows) == 0 {
		return model.ServerMaintenance{ID: rowID, Phase: PhaseOff}, nil
	}
	return rows[0], nil
}

func (r *repository) State(ctx context.Context) (model.ServerMaintenance, error) {
	// Not logged: a database not migrated yet has no such table. Only its own
	// word for that is taken: one that is away must never pass for off.
	m, err := read(r.conn(ctx).Session(&gorm.Session{Logger: logger.Discard}))
	if err != nil && (strings.Contains(err.Error(), "no such table") || strings.Contains(err.Error(), "SQLSTATE 42P01")) {
		return model.ServerMaintenance{ID: rowID, Phase: PhaseOff}, nil
	}
	return m, err
}

// step runs f in a transaction that holds the row, so no two steps cross.
func (r *repository) step(ctx context.Context, f func(tx *gorm.DB, m model.ServerMaintenance) error) error {
	return r.conn(ctx).Transaction(func(tx *gorm.DB) error {
		if r.postgres(ctx) {
			if err := tx.Exec(sqlLockTimeout).Error; err != nil {
				return err
			}
		}
		m, err := read(tx.Clauses(clause.Locking{Strength: clause.LockingStrengthUpdate}))
		if err != nil {
			return err
		}
		return f(tx, m)
	})
}

func (r *repository) Begin(ctx context.Context, next model.ServerMaintenance) (model.ServerMaintenance, error) {
	err := r.step(ctx, func(tx *gorm.DB, m model.ServerMaintenance) error {
		if m.Phase != PhaseOff {
			return ErrPhase
		}
		next.ID, next.Phase, next.Round, next.OnAt = rowID, PhaseClosing, m.Round+1, nil
		if err := tx.Where("round <= ?", m.Round).Delete(&model.ServerMaintenanceInstance{}).Error; err != nil {
			return err
		}
		return tx.Clauses(clause.OnConflict{UpdateAll: true}).Create(&next).Error
	})
	return next, err
}

func (r *repository) Describe(ctx context.Context, message string, endsAt *time.Time) error {
	return r.step(ctx, func(tx *gorm.DB, m model.ServerMaintenance) error {
		if m.Phase == PhaseOff {
			return ErrPhase
		}
		return tx.Model(&m).Select("Message", "EndsAt").Updates(model.ServerMaintenance{Message: message, EndsAt: endsAt}).Error
	})
}

// tables are the database's, but those left open.
func (r *repository) tables(tx *gorm.DB) ([]table, error) {
	query := liteTables
	if tx.Dialector.Name() == "postgres" {
		query = pgTables
	}
	all := []table{}
	if err := tx.Raw(query).Scan(&all).Error; err != nil {
		return nil, fmt.Errorf("maintenance: list the tables: %w", err)
	}
	return slices.DeleteFunc(all, func(t table) bool { return slices.Contains(Open, t.Name) }), nil
}

func (r *repository) Shut(ctx context.Context, round int64) error {
	begun := func(m model.ServerMaintenance) error {
		if m.Phase != PhaseClosing || m.Round != round {
			return ErrPhase
		}
		return nil
	}
	if !r.postgres(ctx) {
		// One transaction: SQLite has one writer, so none is open meanwhile.
		return r.step(ctx, func(tx *gorm.DB, m model.ServerMaintenance) error {
			if err := begun(m); err != nil {
				return err
			}
			// First, as the guards refuse it: this transaction has no pass.
			if err := shut(tx, m); err != nil {
				return err
			}
			return r.guardLite(tx)
		})
	}
	if err := r.step(ctx, func(tx *gorm.DB, m model.ServerMaintenance) error {
		if err := begun(m); err != nil {
			return err
		}
		return tx.Exec(pgRefuse).Error
	}); err != nil {
		return err
	}
	tables, err := r.tables(r.conn(ctx))
	if err != nil {
		return err
	}
	for _, t := range tables {
		if err := r.step(ctx, func(tx *gorm.DB, m model.ServerMaintenance) error {
			if err := begun(m); err != nil {
				return err
			}
			return guardTable(tx, t)
		}); err != nil {
			return err
		}
	}
	return r.step(ctx, func(tx *gorm.DB, m model.ServerMaintenance) error {
		if err := begun(m); err != nil {
			return err
		}
		return shut(tx, m)
	})
}

func shut(tx *gorm.DB, m model.ServerMaintenance) error {
	now := time.Now().UTC()
	return tx.Model(&m).Select("Phase", "OnAt").Updates(model.ServerMaintenance{Phase: PhaseOn, OnAt: &now}).Error
}

// guardTable puts the guard on t. The lock, taken though one is there from an
// earlier round, waits for every write to t still open.
func guardTable(tx *gorm.DB, t table) error {
	name := clause.Table{Name: t.Name}
	if err := tx.Exec(pgLock, name).Error; err != nil {
		if strings.Contains(err.Error(), "55P03") {
			return fmt.Errorf("%w: %s", ErrBusy, t.Name)
		}
		return fmt.Errorf("maintenance: guard %s: %w", t.Name, err)
	}
	put := pgPlace
	if t.Placed {
		put = pgEnable
	}
	if err := tx.Exec(put, name).Error; err != nil {
		return fmt.Errorf("maintenance: guard %s: %w", t.Name, err)
	}
	return nil
}

func (r *repository) guardLite(tx *gorm.DB) error {
	if err := tx.Exec(litePassTable).Error; err != nil {
		return err
	}
	tables, err := r.tables(tx)
	if err != nil {
		return err
	}
	for _, t := range tables {
		for suffix, put := range map[string]string{"_insert_": liteInsert, "_update_": liteUpdate, "_delete_": liteDelete} {
			if err := tx.Exec(put, clause.Column{Name: guard + suffix + t.Name}, clause.Table{Name: t.Name}).Error; err != nil {
				return fmt.Errorf("maintenance: guard %s: %w", t.Name, err)
			}
		}
	}
	return nil
}

func (r *repository) Reguard(ctx context.Context) error {
	missing, err := r.unguarded(ctx)
	if err != nil || len(missing) == 0 {
		return err
	}
	on := func(m model.ServerMaintenance) error {
		if m.Phase != PhaseOn {
			return ErrPhase
		}
		return nil
	}
	if !r.postgres(ctx) {
		return r.step(ctx, func(tx *gorm.DB, m model.ServerMaintenance) error {
			return errors.Join(on(m), r.guardLite(tx))
		})
	}
	for i, t := range missing {
		if err := r.step(ctx, func(tx *gorm.DB, m model.ServerMaintenance) error {
			if err := on(m); err != nil {
				return err
			}
			if i == 0 {
				// A copy may have come without it.
				if err := tx.Exec(pgRefuse).Error; err != nil {
					return err
				}
			}
			return guardTable(tx, t)
		}); err != nil {
			return err
		}
	}
	return nil
}

func (r *repository) End(ctx context.Context) (model.ServerMaintenance, error) {
	var was model.ServerMaintenance
	err := r.step(ctx, func(tx *gorm.DB, m model.ServerMaintenance) error {
		was = m
		if m.Phase == PhaseOff {
			return ErrPhase
		}
		if r.postgres(ctx) {
			if err := tx.Exec(pgLetThrough).Error; err != nil {
				return err
			}
		} else if err := r.cleanLite(tx); err != nil {
			return err
		}
		return tx.Model(&m).Select("Phase").Updates(model.ServerMaintenance{Phase: PhaseOff}).Error
	})
	return was, err
}

func (r *repository) cleanLite(tx *gorm.DB) error {
	tables, err := r.tables(tx)
	if err != nil {
		return err
	}
	for _, t := range tables {
		for _, suffix := range []string{"_insert_", "_update_", "_delete_"} {
			if err := tx.Exec(liteRemove, clause.Column{Name: guard + suffix + t.Name}).Error; err != nil {
				return err
			}
		}
	}
	return tx.Exec(litePassRemove).Error
}

func (r *repository) Clean(ctx context.Context) (bool, error) {
	if !r.postgres(ctx) {
		return true, nil // End took them off
	}
	tables, err := r.tables(r.conn(ctx))
	if err != nil {
		return false, err
	}
	for _, t := range tables {
		if !t.Placed {
			continue
		}
		err := r.step(ctx, func(tx *gorm.DB, m model.ServerMaintenance) error {
			if m.Phase != PhaseOff {
				return ErrPhase
			}
			if err := tx.Exec(pgCleanTimeout).Error; err != nil {
				return err
			}
			return tx.Exec(pgRemove, clause.Table{Name: t.Name}).Error
		})
		if err != nil && strings.Contains(err.Error(), "55P03") {
			return false, nil // what reads this table most likely holds the rest
		}
		if err != nil {
			return false, err
		}
	}
	return true, nil
}

func (r *repository) unguarded(ctx context.Context) ([]table, error) {
	tables, err := r.tables(r.conn(ctx))
	return slices.DeleteFunc(tables, func(t table) bool { return t.Guarded }), err
}

func (r *repository) Unguarded(ctx context.Context) ([]string, error) {
	tables, err := r.unguarded(ctx)
	names := make([]string, len(tables))
	for i, t := range tables {
		names[i] = t.Name
	}
	return names, err
}

func (r *repository) Arrive(ctx context.Context, i model.ServerMaintenanceInstance) error {
	return r.conn(ctx).Clauses(clause.OnConflict{UpdateAll: true}).Create(&i).Error
}

func (r *repository) Drained(ctx context.Context, id string, round int64) error {
	return r.conn(ctx).Model(&model.ServerMaintenanceInstance{}).Where("id = ? AND round = ?", id, round).
		Update("drained_at", time.Now().UTC()).Error
}

func (r *repository) Instances(ctx context.Context, round int64) ([]model.ServerMaintenanceInstance, error) {
	rows := []model.ServerMaintenanceInstance{}
	err := r.conn(ctx).Where("round = ?", round).Order("name, id").Find(&rows).Error
	return rows, err
}
