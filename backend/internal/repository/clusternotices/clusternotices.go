// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Package clusternotices owns the statements cluster mode's notifications
// run on Postgres: the channel every instance listens on, the notice table a
// body too large to notify waits in until its owner takes it, the sweep of
// what nobody took, and the notify itself.
package clusternotices

import (
	"context"
	"time"

	"gorm.io/gorm"

	"github.com/agentrq/agentrq/backend/internal/data/writepass"
	"github.com/agentrq/agentrq/backend/internal/repository/dbconn"
)

// Channel is the one channel every instance listens on.
const Channel = "agentrq_cluster"

// ListenSQL sets a listener's connection up in one simple-protocol round
// trip: the notice table, then LISTEN.
const ListenSQL = sqlTable + "; LISTEN " + Channel

// The statements: constant text, values through placeholders.
const (
	// The notice table only holds a body until its owner reads it: unlogged,
	// it costs no WAL, and a crash may empty it, which loses only what was
	// in flight.
	sqlTable  = "CREATE UNLOGGED TABLE IF NOT EXISTS cluster_notices (id bigserial PRIMARY KEY, body text NOT NULL, created_at timestamptz NOT NULL DEFAULT now())"
	sqlInsert = "INSERT INTO cluster_notices (body) VALUES (?) RETURNING id"
	sqlTake   = "DELETE FROM cluster_notices WHERE id = ? RETURNING body"
	sqlSweep  = "DELETE FROM cluster_notices WHERE created_at < now() - make_interval(secs => ?)"
	sqlSend   = "SELECT pg_notify(?, ?)"
)

// Repository runs the notifier's statements on the pool, in no transaction
// of a caller's.
type Repository interface {
	// Insert writes body to the notice table and returns its row: 0 when
	// none came back.
	Insert(ctx context.Context, body string) (int64, error)
	// Take deletes row and returns the body it held: "" when it is gone.
	Take(ctx context.Context, row int64) (string, error)
	// Sweep deletes the notices older than age, and returns how many.
	Sweep(ctx context.Context, age time.Duration) (int64, error)
	// Notify sends payload on Channel.
	Notify(ctx context.Context, payload string) error
}

type repository struct {
	db dbconn.DBConn
}

// New returns the repository on db.
func New(db dbconn.DBConn) Repository {
	return &repository{db: db}
}

// conn runs on in maintenance: its table has no guard.
func (r *repository) conn(ctx context.Context) *gorm.DB {
	return r.db.Conn(ctx).WithContext(writepass.WithServer(ctx))
}

func (r *repository) Insert(ctx context.Context, body string) (int64, error) {
	var row int64
	err := r.conn(ctx).Raw(sqlInsert, body).Scan(&row).Error
	return row, err
}

func (r *repository) Take(ctx context.Context, row int64) (string, error) {
	var body string
	err := r.conn(ctx).Raw(sqlTake, row).Scan(&body).Error
	return body, err
}

func (r *repository) Sweep(ctx context.Context, age time.Duration) (int64, error) {
	res := r.conn(ctx).Exec(sqlSweep, age.Seconds())
	return res.RowsAffected, res.Error
}

func (r *repository) Notify(ctx context.Context, payload string) error {
	return r.conn(ctx).Exec(sqlSend, Channel, payload).Error
}
