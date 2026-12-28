// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package dberr

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"path/filepath"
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
	// A connection cut mid-query, as pgx wraps it.
	cut := &net.OpError{Op: "read", Net: "tcp", Err: own("connection reset")}
	for _, err := range []error{cut, io.ErrUnexpectedEOF} {
		if !Is(fmt.Errorf("reading: %w", err)) {
			t.Errorf("%v is not taken for the database's", err)
		}
	}
	// A repository host that cannot be reached is not the database.
	host := &url.Error{Op: "Get", URL: "https://example.com", Err: cut}
	for _, err := range []error{nil, own("not found"), context.Canceled, gorm.ErrRecordNotFound, host} {
		if Is(err) {
			t.Errorf("%v is taken for the database's", err)
		}
	}
}

func TestRefused(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file::memory:"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("CREATE TABLE names (name TEXT UNIQUE)").Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("INSERT INTO names VALUES ('a')").Error; err != nil {
		t.Fatal(err)
	}
	taken := db.Exec("INSERT INTO names VALUES ('a')").Error
	missing := db.Exec("SELECT nothing FROM nowhere").Error
	for _, c := range []struct {
		err  error
		want bool
	}{
		{taken, true}, {&pgconn.PgError{Code: "22001"}, true}, {&pgconn.PgError{Code: "23505"}, true},
		{missing, false}, {&pgconn.PgError{Code: "57P01"}, false}, {sql.ErrConnDone, false},
	} {
		if got := Refused(fmt.Errorf("writing: %w", c.err)); got != c.want {
			t.Errorf("Refused(%v) = %v", c.err, got)
		}
	}
}

func TestPublicKeepsTheDatabasesWordsToTheLog(t *testing.T) {
	refused := fmt.Errorf("save: %w", &pgconn.PgError{Code: "23505", Message: `duplicate key in "tasks"`})
	broken := fmt.Errorf("read: %w", driver.ErrBadConn)
	other := errors.New("title is required")
	for err, want := range map[error]error{refused: ErrRefused, broken: ErrFailed, other: other} {
		if got := Public(err, "a call failed"); got != want {
			t.Errorf("%v is read as %v", err, got)
		}
	}
}

// As the drivers themselves say it: a server that does not answer, a file
// another process holds, and one that cannot be opened.
func TestAway(t *testing.T) {
	_, connect := pgconn.Connect(context.Background(), "host=127.0.0.1 port=1 sslmode=disable connect_timeout=1")
	file := filepath.Join(t.TempDir(), "a.db")
	open := func(dsn string) *gorm.DB {
		db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Discard})
		if err != nil {
			t.Fatal(err)
		}
		pool, err := db.DB()
		if err != nil {
			t.Fatal(err)
		}
		pool.SetMaxOpenConns(1)
		t.Cleanup(func() { pool.Close() })
		return db
	}
	holder, other := open(file), open(file+"?_pragma=busy_timeout(10)")
	if err := holder.Exec("CREATE TABLE names (name TEXT UNIQUE)").Error; err != nil {
		t.Fatal(err)
	}
	missing := other.Exec("SELECT nothing FROM nowhere").Error
	if err := other.Exec("SELECT name FROM names").Error; err != nil {
		t.Fatal(err)
	}
	if err := holder.Exec("BEGIN EXCLUSIVE").Error; err != nil {
		t.Fatal(err)
	}
	locked := other.Exec("INSERT INTO names VALUES ('a')").Error
	_, unopened := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "none", "a.db")), &gorm.Config{Logger: logger.Discard})

	cut := &net.OpError{Op: "read", Net: "tcp", Err: own("connection reset")}
	for _, c := range []struct {
		name string
		err  error
		want bool
	}{
		{"unreachable", connect, true}, {"locked", locked, true}, {"unopened", unopened, true},
		{"cut", cut, true}, {"cut short", io.ErrUnexpectedEOF, true}, {"bad connection", driver.ErrBadConn, true}, {"closed", sql.ErrConnDone, true},
		{"connection failure", &pgconn.PgError{Code: "08006"}, true}, {"full", &pgconn.PgError{Code: "53300"}, true},
		{"stopping", &pgconn.PgError{Code: "57P01"}, true}, {"starting", &pgconn.PgError{Code: "57P03"}, true},
		{"cancelled", &pgconn.PgError{Code: "57014"}, false}, {"no table", missing, false}, {"taken", &pgconn.PgError{Code: "23505"}, false},
		{"finished", sql.ErrTxDone, false}, {"another host", &url.Error{Op: "Get", URL: "https://example.com", Err: cut}, false},
		{"not the database's", own("not found"), false}, {"a caller that left", context.Canceled, false}, {"none", nil, false},
	} {
		err := c.err
		if err != nil {
			err = fmt.Errorf("reading: %w", err)
		} else if c.want {
			t.Errorf("%s: no error to ask about", c.name)
		}
		if got := Away(err); got != c.want {
			t.Errorf("%s: Away(%v) = %v", c.name, c.err, got)
		}
	}
}
