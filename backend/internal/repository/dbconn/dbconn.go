// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package dbconn

import (
	"context"
	"database/sql"
	"time"

	"gorm.io/gorm"
)

// DBConn is the database connection interface.
// It abstracts the underlying database driver (sqlite, postgres, etc.)
// so that the rest of the application can remain database-agnostic.
type DBConn interface {
	Conn(ctx context.Context) *gorm.DB
	Close(ctx context.Context)
}

// GormConfig is how every database is opened.
//
// QueryFields has a read name its columns instead of SELECT *. With *, an
// upgrade that adds a column fails the next such read on every open Postgres
// connection of an instance still on the old build ("cached plan must not
// change result type"), a transaction's reads among them.
func GormConfig() *gorm.Config {
	return &gorm.Config{TranslateError: true, Logger: Logger, QueryFields: true}
}

// closePoll is how often CloseAndWait looks for connections still open.
const closePoll = 10 * time.Millisecond

// CloseAndWait closes db, then waits until ctx ends for the connections still
// in use to close too. sql.DB.Close closes only idle ones, so without the wait
// shutdown returns while a background job still holds one.
func CloseAndWait(ctx context.Context, db *sql.DB) {
	db.Close()
	for db.Stats().OpenConnections > 0 {
		select {
		case <-ctx.Done():
			return
		case <-time.After(closePoll):
		}
	}
}
