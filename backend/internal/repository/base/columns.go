// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// No statement answers *: see dbconn.GormConfig. GORM names the columns of a
// read of a model; these are for the statements it does not.

// columnsOf is every column of m's table that this build knows. m is one of
// our models, which parse.
func columnsOf(db *gorm.DB, m any) []string {
	stmt := &gorm.Statement{DB: db}
	_ = stmt.Parse(m)
	return stmt.Schema.DBNames
}

// returning is a RETURNING of those columns.
func returning(db *gorm.DB, m any) clause.Returning {
	var r clause.Returning
	for _, c := range columnsOf(db, m) {
		r.Columns = append(r.Columns, clause.Column{Name: c})
	}
	return r
}
