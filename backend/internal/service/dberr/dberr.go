// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Package dberr tells the database's own errors, which name the server's
// insides, from the errors written for whoever asked.
package dberr

import (
	"database/sql"
	"database/sql/driver"
	"errors"
	"io"
	"net"
	"net/url"
	"slices"
	"strings"

	"github.com/glebarez/go-sqlite"
	"github.com/jackc/pgx/v5/pgconn"
	zlog "github.com/rs/zerolog/log"
)

type err string

func (e err) Error() string { return string(e) }

// The database's own errors as whoever asked reads them.
const (
	ErrFailed err = "the server's database could not do this"
	// ErrRefused is a value the database turned down: trying the same again
	// cannot work.
	ErrRefused err = "the database refused what was sent: a value may be too long, invalid or already taken"
)

// Public is cause as whoever asked may read it. The database's own error names
// the server's insides: it goes to the log only, in a line saying msg.
func Public(cause error, msg string) error {
	if !Is(cause) {
		return cause
	}
	zlog.Error().Err(cause).Msg(msg)
	if Refused(cause) {
		return ErrRefused
	}
	return ErrFailed
}

// Refused reports whether the database turned down what it was given: a value
// too long or invalid (SQLSTATE class 22, SQLite's too big and mismatch), or
// one that breaks a constraint (class 23). Sending it again cannot work.
func Refused(err error) bool {
	var postgres *pgconn.PgError
	if errors.As(err, &postgres) {
		return strings.HasPrefix(postgres.Code, "22") || strings.HasPrefix(postgres.Code, "23")
	}
	var lite *sqlite.Error
	if errors.As(err, &lite) {
		// The primary code is the low byte.
		code := lite.Code() & 0xff
		return code == sqliteTooBig || code == sqliteConstraint || code == sqliteMismatch
	}
	return false
}

// Away reports whether the database could not be reached or did not take the
// statement, for a reason that passes: it is down, starting, out of
// connections or, for SQLite, locked or its file is out of reach.
func Away(err error) bool {
	if !Is(err) || errors.Is(err, sql.ErrTxDone) {
		return false
	}
	// First, as it may hold the answer of a server that is starting.
	var connect *pgconn.ConnectError
	if errors.As(err, &connect) {
		return true
	}
	var postgres *pgconn.PgError
	if errors.As(err, &postgres) {
		return strings.HasPrefix(postgres.Code, "08") || slices.Contains(postgresAway, postgres.Code)
	}
	var lite *sqlite.Error
	if errors.As(err, &lite) {
		return slices.Contains(sqliteAway, lite.Code()&0xff)
	}
	return true
}

// postgresAway are too many connections, and a server that is stopping, has
// crashed or is starting.
var postgresAway = []string{"53300", "57P01", "57P02", "57P03"}

// sqliteAway are a file that is locked, cannot be read or cannot be opened.
var sqliteAway = []int{5, 10, 14}

// SQLite's primary result codes.
const (
	sqliteTooBig     = 18
	sqliteConstraint = 19
	sqliteMismatch   = 20
)

// Is reports whether err came from the database or its driver.
func Is(err error) bool {
	var postgres *pgconn.PgError
	var connect *pgconn.ConnectError
	var lite *sqlite.Error
	// What pgx wraps when a connection is cut names both ends of it. An HTTP
	// client's failure, such as a repository host's, is a *url.Error.
	var network *net.OpError
	var request *url.Error
	if errors.As(err, &request) {
		return false
	}
	return errors.As(err, &postgres) || errors.As(err, &connect) || errors.As(err, &lite) ||
		errors.As(err, &network) || errors.Is(err, io.ErrUnexpectedEOF) ||
		errors.Is(err, sql.ErrConnDone) || errors.Is(err, sql.ErrTxDone) || errors.Is(err, driver.ErrBadConn)
}
