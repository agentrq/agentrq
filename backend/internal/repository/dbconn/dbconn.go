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

// closePoll is how often CloseAndWait looks for connections still in use.
const closePoll = 10 * time.Millisecond

// closeLimit ends CloseAndWait's wait for a caller that gives no deadline, or
// a longer one: more than a server's stop has left by the time it closes its
// database. A variable for tests.
var closeLimit = time.Minute

// CloseAndWait waits for the connections in use to be returned, closes db,
// then waits for them to close: sql.DB.Close closes only idle ones, so without
// the wait shutdown returns while a background job still holds one. ctx, or
// closeLimit, ends the wait.
//
// The first wait is before Close because Close stops the goroutine that dials
// for requests waiting on a full pool: a dial still queued then is counted as
// an open connection for good, and nothing ever closes it.
func CloseAndWait(ctx context.Context, db *sql.DB) {
	ctx, cancel := context.WithTimeout(ctx, closeLimit)
	defer cancel()
	await(ctx, func() bool { return db.Stats().InUse == 0 })
	db.Close()
	await(ctx, func() bool { return db.Stats().OpenConnections == 0 })
}

// await returns when done is true or ctx ends.
func await(ctx context.Context, done func() bool) {
	for !done() {
		select {
		case <-ctx.Done():
			return
		case <-time.After(closePoll):
		}
	}
}
