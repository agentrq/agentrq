// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Package rekey encrypts everything the database keeps sealed with a new key.
package rekey

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/agentrq/agentrq/backend/audit"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/sealed"
	"github.com/agentrq/agentrq/backend/internal/service/security"
)

// maxNamed is how many unreadable values an error names.
const maxNamed = 10

// CoreColumns are the columns the server itself keeps sealed values in. A new
// one is added here, or a change of key leaves it unreadable.
func CoreColumns() []sealed.Column {
	return []sealed.Column{
		{Table: "_app_configurations", Keys: []string{"config_key"}, Name: "val", Nonce: "nonce"},
		{Table: "_app_configuration_histories", Keys: []string{"version"}, Name: "val", Format: sealed.ConfigBlocks},
		{Table: "_app_admin_oidc", Keys: []string{"id"}, Name: "client_secret", Nonce: "nonce"},
		{Table: "slack_workspace_links", Keys: []string{"workspace_id"}, Name: "access_token", Nonce: "token_nonce"},
		{Table: "gitlab_connections", Keys: []string{"id"}, Name: "access_token", Nonce: "access_nonce"},
		{Table: "gitlab_connections", Keys: []string{"id"}, Name: "refresh_token", Nonce: "refresh_nonce"},
		{Table: "hook_registrations", Keys: []string{"id"}, Name: "inputs", Format: sealed.NonceInFront},
	}
}

// Count is one table's sealed values, by the key that opens them.
type Count struct {
	Table string
	// Current is those the current key opens; Other those only the other key
	// does, which a change encrypts with the current one; Unreadable those
	// neither opens.
	Current, Other, Unreadable int
}

// Result is what the database holds, or held before a change.
type Result struct {
	Tables []Count
	// Cleared are the rows whose old, unused values a change emptied.
	Cleared int64
	// Left is how many values only the other key opens once a change is done:
	// some written while it ran.
	Left int
}

// Controller changes the key of what the database keeps sealed.
type Controller interface {
	// Check counts the sealed values, and writes nothing.
	Check(ctx context.Context) (Result, error)
	// Change encrypts with the current key every value only the other one
	// opens, all of them or none. A value neither opens stops it, unless
	// skipUnreadable leaves it as it is; one of the server's settings always
	// does.
	Change(ctx context.Context, skipUnreadable bool) (Result, error)
}

// Params are what New makes a Controller of.
type Params struct {
	Repository sealed.Repository
	Keys       security.Keys
	// Columns are where the sealed values are: CoreColumns and the add-ons'.
	Columns []sealed.Column
	// AddOns are the names of the add-ons the server is built with.
	AddOns []string
}

type controller struct {
	repo    sealed.Repository
	keys    security.Keys
	columns []sealed.Column
	addOns  []string
}

// New returns the Controller.
func New(p Params) Controller {
	return &controller{repo: p.Repository, keys: p.Keys, columns: p.Columns, addOns: p.AddOns}
}

// ready checks what every run needs: keys AES-256 can use, and a server's
// database.
func (c *controller) ready(ctx context.Context) error {
	if len(c.keys.Current) != 32 {
		return ErrNewKey
	}
	if c.keys.Other != "" && len(c.keys.Other) != 32 {
		return ErrNoOtherKey
	}
	ok, err := c.repo.Holds(ctx)
	if err == nil && !ok {
		err = ErrNoConfig
	}
	return err
}

func (c *controller) Check(ctx context.Context) (Result, error) {
	return c.count(ctx, true)
}

// count is Check, which refuses values it has no column for when refuse is set:
// after a change that is made, there is nothing left to refuse.
func (c *controller) count(ctx context.Context, refuse bool) (Result, error) {
	if err := c.ready(ctx); err != nil {
		return Result{}, err
	}
	var w walk
	err := c.repo.Read(ctx, func(tx sealed.Tx) error {
		w = walk{}
		if refuse {
			if err := c.unlisted(tx); err != nil {
				return err
			}
		}
		return c.each(tx, &w, false)
	})
	return Result{Tables: w.tables}, err
}

func (c *controller) Change(ctx context.Context, skipUnreadable bool) (Result, error) {
	switch {
	case security.IsPublishedKey(c.keys.Current):
		return Result{}, ErrPublishedKey
	case c.keys.Other == "":
		return Result{}, ErrNoOtherKey
	case c.keys.Other == c.keys.Current:
		return Result{}, ErrSameKeys
	}
	if err := c.ready(ctx); err != nil {
		return Result{}, err
	}
	var w walk
	var cleared int64
	err := c.repo.Change(ctx, func(tx sealed.Tx) error {
		w = walk{}
		if err := c.unlisted(tx); err != nil {
			return err
		}
		if err := c.each(tx, &w, true); err != nil {
			return err
		}
		if w.count(model.AppConfiguration{}.TableName()).Unreadable > 0 {
			return ErrUnreadableSettings
		}
		if len(w.unreadable) > 0 && !skipUnreadable {
			return fmt.Errorf("%w: %s", ErrUnreadable, named(w.unreadable))
		}
		var err error
		cleared, err = tx.ClearUnused()
		return err
	})
	res := Result{Tables: w.tables, Cleared: cleared}
	if err != nil {
		res.Cleared = 0
		return res, err
	}
	changed := 0
	for _, t := range res.Tables {
		changed += t.Other
	}
	if changed > 0 || cleared > 0 {
		audit.SuccessFromContext(ctx, audit.AdminEncryptionKeyRotate).Int("values", changed).Int64("cleared", cleared).Msg("stored values encrypted with a new key")
	}
	after, err := c.count(ctx, false)
	if err != nil {
		return res, fmt.Errorf("%w (%w)", ErrUncounted, err)
	}
	for _, t := range after.Tables {
		res.Left += t.Other
	}
	return res, nil
}

// named lists the first of the values, and how many more there are.
func named(values []string) string {
	if n := len(values) - maxNamed; n > 0 {
		values = append(slices.Clone(values[:maxNamed]), fmt.Sprintf("and %d more", n))
	}
	return strings.Join(values, "; ")
}

// walk is what one pass over the columns found.
type walk struct {
	tables []Count
	// unreadable names each value neither key opens: never the value itself.
	unreadable []string
}

// count is the table's Count, added when it is not there.
func (w *walk) count(table string) *Count {
	for i := range w.tables {
		if w.tables[i].Table == table {
			return &w.tables[i]
		}
	}
	w.tables = append(w.tables, Count{Table: table})
	return &w.tables[len(w.tables)-1]
}

// each counts every column's values and, when write, replaces those only the
// other key opens.
func (c *controller) each(tx sealed.Tx, w *walk, write bool) error {
	for _, col := range c.columns {
		rows, err := tx.Rows(col)
		if err != nil {
			return err
		}
		n := w.count(col.Table)
		for _, row := range rows {
			value, nonce, found := c.reseal(col.Format, row)
			n.Current += found.current
			n.Other += found.other
			n.Unreadable += found.unreadable
			if found.unreadable > 0 {
				w.unreadable = append(w.unreadable, fmt.Sprintf("%s %v, column %s", col.Table, row.Key, col.Name))
			}
			if !write || found.other == 0 {
				continue
			}
			ok, err := tx.Replace(col, row, value, nonce)
			if err != nil {
				return err
			}
			if !ok {
				return fmt.Errorf("%w: %s %v", ErrChanged, col.Table, row.Key)
			}
		}
	}
	return nil
}

// found is how the keys took the sealed values of one row.
type found struct{ current, other, unreadable int }

// reseal is a row's value and nonce with everything only the other key opens
// encrypted with the current one, and how each sealed value in it was read.
func (c *controller) reseal(format sealed.Format, row sealed.Row) (string, string, found) {
	var f found
	switch format {
	case sealed.NonceInFront:
		if row.Value == "" {
			return "", "", f
		}
		nonce, val, _ := strings.Cut(row.Value, ":")
		val, nonce = c.one(val, nonce, &f)
		return nonce + ":" + val, "", f
	case sealed.ConfigBlocks:
		var blocks map[string]model.AppConfigurationHistoryBlock
		if err := json.Unmarshal([]byte(row.Value), &blocks); err != nil {
			f.unreadable++
			return row.Value, "", f
		}
		for key, b := range blocks {
			b.Val, b.Nonce = c.one(b.Val, b.Nonce, &f)
			blocks[key] = b
		}
		out, _ := json.Marshal(blocks) // plain data
		return string(out), "", f
	default:
		if row.Value == "" && row.Nonce == "" {
			return "", "", f
		}
		val, nonce := c.one(row.Value, row.Nonce, &f)
		return val, nonce, f
	}
}

// one is a sealed value as the current key has it, counted in f: itself when
// the current key opens it, or neither does.
func (c *controller) one(val, nonce string, f *found) (string, string) {
	if _, err := security.Decrypt(val, c.keys.Current, nonce); err == nil {
		f.current++
		return val, nonce
	}
	plain, err := c.keys.Decrypt(val, nonce)
	if err != nil {
		f.unreadable++
		return val, nonce
	}
	f.other++
	// The current key's length is checked, and Encrypt fails otherwise only
	// when crypto/rand does, which crashes the process.
	next, fresh, _ := c.keys.Encrypt(plain)
	return next, fresh
}

// unlisted refuses a database holding a value the other key opens in a column
// of an add-on's that is not one of c.columns: the add-on forgot to declare
// it, or the server is built without the add-on. It would be left under the
// old key, and nobody could read it once that key is gone.
func (c *controller) unlisted(tx sealed.Tx) error {
	if c.keys.Other == "" {
		return nil
	}
	type place struct{ table, column string }
	listed := make(map[place]bool, len(c.columns))
	for _, col := range c.columns {
		listed[place{col.Table, col.Name}] = true
	}
	tables, err := tx.Tables()
	if err != nil {
		return err
	}
	for _, table := range tables {
		rest, ok := strings.CutPrefix(table, "addon_")
		if !ok {
			continue
		}
		refusal := ErrForeignAddOn
		if name, _, _ := strings.Cut(rest, "_"); slices.Contains(c.addOns, name) {
			refusal = ErrUndeclaredColumn
		}
		where := ""
		err := tx.Strings(table, func(column, value string) bool {
			if listed[place{table, column}] {
				return true
			}
			nonce, val, _ := strings.Cut(value, ":")
			if _, err := security.Decrypt(val, c.keys.Other, nonce); err == nil {
				where = column
			}
			return where == ""
		})
		if err != nil {
			return err
		}
		if where != "" {
			return fmt.Errorf("%w: %s, column %s", refusal, table, where)
		}
	}
	return nil
}
