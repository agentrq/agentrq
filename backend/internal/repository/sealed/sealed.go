// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Package sealed reads and replaces what the database keeps encrypted, for a
// change of the key it is encrypted with.
package sealed

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"strings"

	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/appconfigs"
	"github.com/agentrq/agentrq/backend/internal/repository/dbconn"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Format is how a column holds what is sealed.
type Format int

const (
	// NonceColumn holds the ciphertext, and the column Nonce names its nonce.
	NonceColumn Format = iota
	// NonceInFront holds "nonce:ciphertext", as an add-on's Seal answers.
	NonceInFront
	// ConfigBlocks holds a version of the config: blocks of
	// model.AppConfigurationHistoryBlock, in JSON bytes.
	ConfigBlocks
)

// Column is a column that holds sealed values.
type Column struct {
	Table string
	// Keys are the columns of the table's primary key.
	Keys   []string
	Name   string
	Nonce  string
	Format Format
}

// Row is one row's value of a Column.
type Row struct {
	// Key is the row's primary key, in Column.Keys' order.
	Key   []any
	Value string
	Nonce string
}

// Tx reads and writes within one transaction.
type Tx interface {
	// Rows are the column's values, none where the table or the column is
	// not there. In Change they are held until the transaction ends.
	Rows(c Column) ([]Row, error)
	// Replace writes value and nonce over old, only if the row still holds
	// old: false when it does not.
	Replace(c Column, old Row, value, nonce string) (bool, error)
	// ClearUnused empties the columns no release reads any more that once
	// held a sealed value, and counts the rows that had one.
	ClearUnused() (int64, error)
	// Tables are the database's tables, by name.
	Tables() ([]string, error)
	// Strings calls each with every text value of the table, by column,
	// until it answers false.
	Strings(table string, each func(column, value string) bool) error
}

// Repository is the sealed values of a database.
type Repository interface {
	// Holds reports whether the database has a server's stored config.
	Holds(ctx context.Context) (bool, error)
	// Read runs fn in one transaction, which writes nothing.
	Read(ctx context.Context, fn func(Tx) error) error
	// Change runs fn in one transaction, committed when fn answers nil, while
	// every other change to the config waits.
	Change(ctx context.Context, fn func(Tx) error) error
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

func (r *repository) Holds(ctx context.Context) (bool, error) {
	db := r.conn(ctx)
	// Not HasTable, which answers no for a database it could not read.
	tables, err := db.Migrator().GetTables()
	if err != nil || !slices.Contains(tables, model.AppConfiguration{}.TableName()) {
		return false, err
	}
	var n int64
	err = db.Model(&model.AppConfiguration{}).Count(&n).Error
	return n > 0, err
}

func (r *repository) Read(ctx context.Context, fn func(Tx) error) error {
	return r.conn(ctx).Transaction(func(db *gorm.DB) error {
		return fn(&tx{db: db})
	})
}

func (r *repository) Change(ctx context.Context, fn func(Tx) error) error {
	return r.conn(ctx).Transaction(func(db *gorm.DB) error {
		if err := appconfigs.Lock(db); err != nil {
			return err
		}
		return fn(&tx{db: db, hold: true})
	})
}

type tx struct {
	db   *gorm.DB
	hold bool
}

// columns names a column as SQL, which GORM quotes: a table's or a column's
// name is never put into SQL text by hand.
func columns(names []string) []clause.Column {
	out := make([]clause.Column, len(names))
	for i, n := range names {
		out[i] = clause.Column{Name: n}
	}
	return out
}

func (t *tx) table(name string) *gorm.DB {
	return t.db.Table("?", clause.Table{Name: name})
}

// has asks the table itself. The migrator's HasTable and HasColumn answer no
// when they fail, and on SQLite search the text the table was made with: a
// column missed here is left under the old key.
func (t *tx) has(c Column) (bool, error) {
	tables, err := t.Tables()
	if err != nil || !slices.Contains(tables, c.Table) {
		return false, err
	}
	rows, err := t.table(c.Table).Where("1 = 0").Rows()
	if err != nil {
		return false, fmt.Errorf("read %s: %w", c.Table, err)
	}
	defer rows.Close()
	names, err := rows.Columns()
	return slices.Contains(names, c.Name), err
}

func (t *tx) Rows(c Column) ([]Row, error) {
	if ok, err := t.has(c); !ok {
		return nil, err
	}
	names := append(slices.Clone(c.Keys), c.Name)
	if c.Nonce != "" {
		names = append(names, c.Nonce)
	}
	order := make([]clause.OrderByColumn, len(c.Keys))
	for i, k := range c.Keys {
		order[i] = clause.OrderByColumn{Column: clause.Column{Name: k}}
	}
	q := t.table(c.Table).Clauses(clause.Select{Columns: columns(names)}, clause.OrderBy{Columns: order})
	if t.hold {
		q = q.Clauses(clause.Locking{Strength: clause.LockingStrengthUpdate})
	}
	rows, err := q.Rows()
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", c.Table, err)
	}
	defer rows.Close()
	var out []Row
	for rows.Next() {
		row := Row{Key: make([]any, len(c.Keys))}
		var value, nonce sql.NullString
		dest := make([]any, 0, len(names))
		for i := range row.Key {
			dest = append(dest, &row.Key[i])
		}
		dest = append(dest, &value)
		if c.Nonce != "" {
			dest = append(dest, &nonce)
		}
		if err := rows.Scan(dest...); err != nil {
			return nil, fmt.Errorf("read %s: %w", c.Table, err)
		}
		row.Value, row.Nonce = value.String, nonce.String
		out = append(out, row)
	}
	return out, rows.Err()
}

// bound is value as the column's type takes it.
func (c Column) bound(value string) any {
	if c.Format == ConfigBlocks {
		return []byte(value)
	}
	return value
}

func (t *tx) Replace(c Column, old Row, value, nonce string) (bool, error) {
	q := t.table(c.Table)
	for i, k := range c.Keys {
		q = q.Where(clause.Eq{Column: clause.Column{Name: k}, Value: old.Key[i]})
	}
	q = q.Where(clause.Eq{Column: clause.Column{Name: c.Name}, Value: c.bound(old.Value)})
	set := map[string]any{c.Name: c.bound(value)}
	if c.Nonce != "" {
		set[c.Nonce] = nonce
	}
	res := q.UpdateColumns(set)
	if res.Error != nil {
		return false, fmt.Errorf("write %s: %w", c.Table, res.Error)
	}
	return res.RowsAffected == 1, nil
}

// unused are the columns, of releases before August 2026, a workspace's token
// was once sealed in.
var unused = struct {
	table        string
	value, nonce string
}{"workspaces", "token_encrypted", "token_nonce"}

func (t *tx) ClearUnused() (int64, error) {
	m := t.db.Migrator()
	if !m.HasTable(unused.table) || !m.HasColumn(unused.table, unused.value) {
		return 0, nil
	}
	set := map[string]any{unused.value: nil}
	if m.HasColumn(unused.table, unused.nonce) {
		set[unused.nonce] = nil
	}
	res := t.table(unused.table).Where(clause.Neq{Column: clause.Column{Name: unused.value}, Value: nil}).UpdateColumns(set)
	return res.RowsAffected, res.Error
}

func (t *tx) Tables() ([]string, error) {
	return t.db.Migrator().GetTables()
}

func (t *tx) Strings(table string, each func(column, value string) bool) error {
	rows, err := t.table(table).Rows()
	if err != nil {
		return fmt.Errorf("read %s: %w", table, err)
	}
	defer rows.Close()
	names, err := rows.Columns()
	if err != nil {
		return err
	}
	values, dest := make([]any, len(names)), make([]any, len(names))
	for i := range values {
		dest[i] = &values[i]
	}
	for rows.Next() {
		if err := rows.Scan(dest...); err != nil {
			return fmt.Errorf("read %s: %w", table, err)
		}
		for i, v := range values {
			var s string
			switch v := v.(type) {
			case string:
				s = v
			case []byte:
				s = string(v)
			default:
				continue
			}
			if strings.Contains(s, ":") && !each(names[i], s) {
				return nil
			}
		}
	}
	return rows.Err()
}
