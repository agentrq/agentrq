// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package dberr

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"fmt"
	"testing"

	"github.com/glebarez/sqlite"
	"github.com/jackc/pgx/v5/pgconn"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

type own string

func (e own) Error() string { return string(e) }

func TestIs(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file::memory:"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	// As the server's own driver says it.
	lite := db.Exec("SELECT nothing FROM nowhere").Error
	_, connect := pgconn.Connect(context.Background(), "host=127.0.0.1 port=1 sslmode=disable connect_timeout=1")

	for name, err := range map[string]error{
		"sqlite": lite, "postgres": &pgconn.PgError{Code: "42P01"}, "unreachable": connect,
		"closed": sql.ErrConnDone, "finished": sql.ErrTxDone, "bad": driver.ErrBadConn,
	} {
		if err == nil || !Is(fmt.Errorf("reading: %w", err)) {
			t.Errorf("%s: %v is not taken for the database's", name, err)
		}
	}
	for _, err := range []error{nil, own("not found"), context.Canceled, gorm.ErrRecordNotFound} {
		if Is(err) {
			t.Errorf("%v is taken for the database's", err)
		}
	}
}
