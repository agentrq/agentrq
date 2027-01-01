// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package postgres

import (
	"context"
	"fmt"
	"time"

	"gorm.io/driver/postgres"

	"github.com/agentrq/agentrq/backend/internal/repository/dbconn"
)

// asideLifetime is how long a connection of an aside pool is used for.
const asideLifetime = time.Hour

// Aside opens another pool beside db's, of at most conns connections, to the
// same database: for work that must not wait behind requests for one of
// db's. A db that is not Postgres opened from a DSN, as a test's, has none
// to open: it is answered as it is. The caller closes what Aside answers,
// which leaves db open.
func Aside(db dbconn.DBConn, conns int) (dbconn.DBConn, error) {
	d, ok := dbconn.Dialector(db.Conn(context.Background())).(*postgres.Dialector)
	if !ok || d.DSN == "" {
		return shared{db}, nil
	}
	aside, err := connect(d.DSN)
	if err != nil {
		return nil, fmt.Errorf("a second pool: %w", err)
	}
	pool, err := aside.DB()
	if err != nil {
		return nil, fmt.Errorf(_logPrefix+"failed to get database connection: %w", err)
	}
	pool.SetMaxOpenConns(conns)
	pool.SetMaxIdleConns(conns)
	pool.SetConnMaxLifetime(asideLifetime)
	return &repository{db: aside}, nil
}

// shared is db itself answered by Aside: closing it is left to db's owner.
type shared struct{ dbconn.DBConn }

func (shared) Close(context.Context) {}
