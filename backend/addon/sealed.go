// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package addon

import (
	"fmt"
	"sync"

	"gorm.io/gorm/schema"
)

// Sealed says where an add-on keeps what Host.Seal gave it, so that the
// server's rekey command can encrypt it again under a new key.
type Sealed struct {
	Columns []SealedColumn
}

// SealedColumn is a column of one of the add-on's Models that holds what
// Seal answered, or "" for nothing.
type SealedColumn struct {
	// Model is the table's model, as Models has it.
	Model any
	// Column is the column's name in the database.
	Column string
}

// SealedTable is a SealedColumn by the names the database has.
type SealedTable struct {
	Table string
	// Keys are the columns of the table's primary key.
	Keys   []string
	Column string
}

// SealedTables are the columns a.Sealed names; an error for one that is not a
// text column of a table of the add-on's with a primary key.
func SealedTables(a AddOn) ([]SealedTable, error) {
	if a.Sealed == nil {
		return nil, nil
	}
	cache := &sync.Map{}
	parse := func(m any) (*schema.Schema, error) { return schema.Parse(m, cache, schema.NamingStrategy{}) }
	tables := map[string]bool{}
	for _, m := range a.Models {
		s, err := parse(m)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", a.Name, err)
		}
		tables[s.Table] = true
	}
	var out []SealedTable
	for _, c := range a.Sealed.Columns {
		s, err := parse(c.Model)
		if err != nil {
			return nil, fmt.Errorf("%s's sealed column %s: %w", a.Name, c.Column, err)
		}
		if !tables[s.Table] {
			return nil, fmt.Errorf("%s's sealed column %s is in %s, which is not one of its Models", a.Name, c.Column, s.Table)
		}
		f := s.FieldsByDBName[c.Column]
		// GORMDataType is the Go field's: a `type:` tag replaces DataType. A
		// serializer calls any field a string, and stores it its own way.
		if f == nil || f.GORMDataType != schema.String || f.Serializer != nil {
			return nil, fmt.Errorf("%s's table %s has no text column %s to hold what is sealed", a.Name, s.Table, c.Column)
		}
		if len(s.PrimaryFieldDBNames) == 0 {
			return nil, fmt.Errorf("%s's table %s holds sealed values and has no primary key", a.Name, s.Table)
		}
		out = append(out, SealedTable{Table: s.Table, Keys: s.PrimaryFieldDBNames, Column: c.Column})
	}
	return out, nil
}
