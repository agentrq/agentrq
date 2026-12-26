// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Package dberr tells the database's own errors, which name the server's
// insides, from the errors written for whoever asked.
package dberr

import (
	"database/sql"
	"database/sql/driver"
	"errors"

	"github.com/glebarez/go-sqlite"
	"github.com/jackc/pgx/v5/pgconn"
)

// Is reports whether err came from the database or its driver.
func Is(err error) bool {
	var postgres *pgconn.PgError
	var connect *pgconn.ConnectError
	var lite *sqlite.Error
	return errors.As(err, &postgres) || errors.As(err, &connect) || errors.As(err, &lite) ||
		errors.Is(err, sql.ErrConnDone) || errors.Is(err, sql.ErrTxDone) || errors.Is(err, driver.ErrBadConn)
}
