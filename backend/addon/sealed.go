// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package addon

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
