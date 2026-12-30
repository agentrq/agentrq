// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package dbconn

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"strings"

	"gorm.io/gorm"

	"github.com/agentrq/agentrq/backend/internal/data/dataerr"
	"github.com/agentrq/agentrq/backend/internal/data/writepass"
)

const (
	// RefusalMark is in the text of every refusal by the guards maintenance
	// mode puts on the tables, whichever database makes it.
	RefusalMark = "agentrq: maintenance mode"

	// PassSetting is what an admin's transaction sets on Postgres for the
	// guards to let it through, and PassTable, on SQLite, the table it keeps
	// a row in until it commits: SQLite has one writer, and no other
	// connection sees a row not committed.
	PassSetting = "agentrq.maintenance_pass"
	PassTable   = "_server_maintenance_pass"

	sqlPass           = "SELECT set_config('" + PassSetting + "', 'on', true)"
	sqlPassTable      = "SELECT count(*) FROM sqlite_master WHERE type = 'table' AND name = '" + PassTable + "'"
	sqlPassRow        = "INSERT INTO " + PassTable + " (id) VALUES (1)"
	sqlPassRowRemoved = "DELETE FROM " + PassTable
)

// Gate says whether a write may go to the database now: it returns at once,
// waits, or answers why not. pass is whether the guards on the tables let it
// through too, as an admin's. Unless it answers why not, done says that the
// write is over: the guards wait for those let go before.
type Gate interface {
	Allow(ctx context.Context) (pass bool, done func(), err error)
}

// guard is the pool every write passes: it asks the gate, gives an admin's
// writes their pass.
type guard struct {
	*sql.DB
	postgres bool
	gate     Gate
}

// Guard puts the guard on db, which opens every gate until SetGate.
func Guard(db *gorm.DB) error {
	pool, err := db.DB()
	if err != nil {
		return err
	}
	g := &guard{DB: pool, postgres: db.Dialector.Name() == "postgres"}
	db.ConnPool, db.Statement.ConnPool = g, g
	saves, _ := db.Dialector.(gorm.SavePointerDialectorInterface)
	db.Dialector = dialect{db.Dialector, saves}
	return nil
}

// SetGate has db's writes ask gate, guarding a db that is not yet. Call it
// before anything uses db at once.
func SetGate(db *gorm.DB, gate Gate) error {
	if _, ok := db.ConnPool.(*guard); !ok {
		if err := Guard(db); err != nil {
			return err
		}
	}
	db.ConnPool.(*guard).gate = gate
	return nil
}

// GetDBConn is the pool behind it, for db.DB().
func (g *guard) GetDBConn() (*sql.DB, error) { return g.DB, nil }

func (g *guard) allow(ctx context.Context) (pass bool, done func(), err error) {
	if g.gate == nil {
		return writepass.Admin(ctx), func() {}, nil
	}
	return g.gate.Allow(ctx)
}

// BeginTx is asked for every transaction but a read-only one: gorm makes one
// for each write of its own.
func (g *guard) BeginTx(ctx context.Context, opts *sql.TxOptions) (gorm.ConnPool, error) {
	if opts != nil && opts.ReadOnly {
		return g.DB.BeginTx(ctx, opts)
	}
	pass, done, err := g.allow(ctx)
	if err != nil {
		return nil, err
	}
	tx, err := g.DB.BeginTx(ctx, opts)
	if err != nil {
		done()
		return nil, err
	}
	t := &guardedTx{Tx: tx, done: done}
	if pass {
		if err := t.pass(ctx, g.postgres); err != nil {
			_ = t.Rollback()
			return nil, fmt.Errorf("give an admin's write its pass: %w", err)
		}
	}
	return t, nil
}

// ExecContext is a statement of its own. An admin's write needs a
// transaction for its pass.
func (g *guard) ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error) {
	if !writes(query) {
		return g.DB.ExecContext(ctx, query, args...)
	}
	pass, done, err := g.allow(ctx)
	if err != nil {
		return nil, err
	}
	defer done()
	if !pass {
		return g.DB.ExecContext(ctx, query, args...)
	}
	tx, err := g.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	t := tx.(*guardedTx)
	res, err := t.ExecContext(ctx, query, args...)
	if err != nil {
		_ = t.Rollback()
		return nil, err
	}
	return res, t.Commit()
}

// QueryContext may be a write that answers its rows. An admin's gets no pass
// here, its transaction would have to outlive the call: it is refused in
// maintenance unless its caller opens one.
func (g *guard) QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error) {
	if writes(query) {
		_, done, err := g.allow(ctx)
		if err != nil {
			return nil, err
		}
		defer done()
	}
	rows, err := g.DB.QueryContext(ctx, query, args...)
	return rows, refusal(err)
}

// guardedTx is a transaction of guard's.
type guardedTx struct {
	*sql.Tx
	done func()
	// passed is whether a pass row is to be taken out again.
	passed bool
}

func (t *guardedTx) pass(ctx context.Context, postgres bool) error {
	if postgres {
		_, err := t.Tx.ExecContext(ctx, sqlPass)
		return err
	}
	var tables int
	if err := t.Tx.QueryRowContext(ctx, sqlPassTable).Scan(&tables); err != nil || tables == 0 {
		return err
	}
	_, err := t.Tx.ExecContext(ctx, sqlPassRow)
	t.passed = err == nil
	return err
}

func (t *guardedTx) QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error) {
	rows, err := t.Tx.QueryContext(ctx, query, args...)
	return rows, refusal(err)
}

func (t *guardedTx) Rollback() error {
	defer t.done()
	return t.Tx.Rollback()
}

func (t *guardedTx) Commit() error {
	defer t.done()
	if t.passed {
		// The one that ends maintenance has dropped the table.
		if _, err := t.Exec(sqlPassRowRemoved); err != nil && !strings.Contains(err.Error(), "no such table") {
			_ = t.Rollback()
			return err
		}
	}
	return t.Tx.Commit()
}

// refusal is err, or dataerr.ErrMaintenance for a guard's.
func refusal(err error) error {
	if err != nil && strings.Contains(err.Error(), RefusalMark) {
		return dataerr.ErrMaintenance
	}
	return err
}

// dialect is a database's own, naming the guards' refusal where gorm asks
// it. The pool names it too: gorm asks nobody about a failed query of raw
// SQL, and SQLite fails one only as its rows are read.
type dialect struct {
	gorm.Dialector
	gorm.SavePointerDialectorInterface
}

func (d dialect) Translate(err error) error {
	if named := refusal(err); named != err {
		return named
	}
	if t, ok := d.Dialector.(gorm.ErrorTranslator); ok {
		return t.Translate(err)
	}
	return err
}

// Dialector is the one db was opened with.
func Dialector(db *gorm.DB) gorm.Dialector {
	if d, ok := db.Dialector.(dialect); ok {
		return d.Dialector
	}
	return db.Dialector
}

// writes is whether a statement of its own changes rows. One it misses, such
// as a function that writes, meets the guards on the tables.
func writes(query string) bool {
	fields := strings.Fields(strings.ToUpper(query))
	if len(fields) == 0 {
		return false
	}
	if fields[0] == "WITH" {
		return slices.ContainsFunc(fields, changes)
	}
	return changes(fields[0])
}

func changes(word string) bool {
	switch strings.TrimLeft(word, "(") {
	case "INSERT", "UPDATE", "DELETE", "REPLACE", "TRUNCATE":
		return true
	}
	return false
}
