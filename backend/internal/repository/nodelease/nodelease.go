// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Package nodelease keeps the idgen node numbers instances hold, in cluster
// mode on Postgres, in cluster_node_leases. Every time in the table is the
// database's, as instances' clocks may disagree.
package nodelease

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/agentrq/agentrq/backend/internal/data/model"
	"gorm.io/gorm"
)

const (
	// ErrNoPool is a database whose pool cannot be had.
	ErrNoPool err = "cluster: the node lease pool"
	// ErrClaim is a claim's transaction or its lock failing.
	ErrClaim err = "cluster: claim a node number"
	// ErrPick is the candidates failing to be read.
	ErrPick err = "cluster: pick a node number"
	// ErrClaimNode is the write that takes a number failing.
	ErrClaimNode err = "cluster: claim node number"
	// ErrReadNode is a number's holder failing to be read.
	ErrReadNode err = "cluster: read node number"
)

// lockKey serializes claims, "agentrqn" in ASCII, taken for the claim's
// transaction. Like the other lock keys, it must never change.
const lockKey int64 = 0x6167656e7472716e

// The statements. Constant text; every value is a parameter.
const (
	// Logged: a Postgres crash must not forget who holds a number.
	sqlTable = `CREATE TABLE IF NOT EXISTS cluster_node_leases (
	node smallint PRIMARY KEY CHECK (node BETWEEN 1 AND 1023),
	holder text NOT NULL,
	token text NOT NULL,
	expires_at timestamptz NOT NULL,
	released_at timestamptz,
	pinned boolean NOT NULL DEFAULT false,
	moves_token text
)`
	// moves_token is the token of a holder that knows of an account's move. An
	// older one leaves the column as it was, and so it differs from its token.
	sqlMovesToken = `ALTER TABLE cluster_node_leases ADD COLUMN IF NOT EXISTS moves_token text`
	sqlLock       = `SELECT pg_advisory_xact_lock($1)`
	// In one row: this holder's own number, not pinned, one that lapsed
	// first, the most recent, and whether it is live; and a free number,
	// one never held first, then the one lapsed longest, past the
	// quarantine, never a pinned one. Either may be NULL.
	sqlCandidates = `WITH own AS (
	SELECT node, released_at IS NULL AND expires_at > now() AS live FROM cluster_node_leases
	WHERE holder = $1 AND NOT pinned ORDER BY live, expires_at DESC, node LIMIT 1
), free AS (
	SELECT s.n FROM generate_series(1, 1023) AS s(n)
	LEFT JOIN cluster_node_leases l ON l.node = s.n
	WHERE l.node IS NULL OR (NOT l.pinned AND l.expires_at <= now() - make_interval(secs => $2))
	ORDER BY l.node IS NOT NULL, l.expires_at, s.n LIMIT 1
)
SELECT (SELECT node FROM own), (SELECT live FROM own), (SELECT n FROM free)`
	// The one write that takes a number, and its guard: never a live lease,
	// and another holder's only after its quarantine.
	sqlTake = `INSERT INTO cluster_node_leases (node, holder, token, expires_at, released_at, pinned, moves_token)
VALUES ($1, $2, $3, now() + make_interval(secs => $4), NULL, $5, $3)
ON CONFLICT (node) DO UPDATE SET holder = EXCLUDED.holder, token = EXCLUDED.token,
	expires_at = EXCLUDED.expires_at, released_at = NULL, pinned = EXCLUDED.pinned,
	moves_token = EXCLUDED.moves_token
WHERE cluster_node_leases.expires_at <= now()
	AND (cluster_node_leases.holder = EXCLUDED.holder OR cluster_node_leases.expires_at <= now() - make_interval(secs => $6))
RETURNING node`
	// Who holds a number, whether live, and from when another may take it.
	sqlState = `SELECT holder, released_at IS NULL AND expires_at > now(), expires_at + make_interval(secs => $2)
FROM cluster_node_leases WHERE node = $1`
	sqlRenew = `UPDATE cluster_node_leases SET expires_at = now() + make_interval(secs => $3)
WHERE node = $1 AND token = $2 AND released_at IS NULL`
	sqlRelease = `UPDATE cluster_node_leases SET released_at = now(), expires_at = LEAST(expires_at, now())
WHERE node = $1 AND token = $2 AND released_at IS NULL`
)

// Repository holds node numbers in the lease table.
type Repository interface {
	// Claim runs fn in one transaction under the claim lock, which
	// serializes every claim, and commits it when fn returns nil.
	Claim(ctx context.Context, fn func(Tx) error) error
	// Renew extends node's lease by ttl, if token still holds it: renewed
	// is false when it does not.
	Renew(ctx context.Context, node int64, token string, ttl time.Duration) (renewed bool, err error)
	// Release marks node's lease released and lapsed, if token holds it.
	Release(ctx context.Context, node int64, token string) error
}

// Tx is one claim's transaction.
type Tx interface {
	// Candidates are the numbers holder may take: its own, and a free one.
	Candidates(ctx context.Context, holder string, quarantine time.Duration) (model.ClusterNodeLeaseCandidates, error)
	// Take writes lease's holder, token and pin on its number, expiring in
	// ttl, unless the number is live or another holder's within the
	// quarantine: got is false then.
	Take(ctx context.Context, lease model.ClusterNodeLease, ttl, quarantine time.Duration) (got bool, err error)
	// State is who holds node.
	State(ctx context.Context, node int64, quarantine time.Duration) (model.ClusterNodeLeaseState, error)
}

// DB is the pool the repository uses: *sql.DB.
type DB interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	BeginTx(ctx context.Context, opts *sql.TxOptions) (*sql.Tx, error)
}

type repository struct {
	db DB
}

// New returns the repository on db.
func New(db DB) Repository {
	return &repository{db: db}
}

// Open returns the repository on conn's pool.
func Open(conn *gorm.DB) (Repository, error) {
	db, err := conn.DB()
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrNoPool, err)
	}
	return New(db), nil
}

// Migrate creates the lease table, or its latest column, when it is missing, as AutoMigrate does:
// CREATE TABLE IF NOT EXISTS needs CREATE on the schema even when the table
// is there.
func Migrate(conn *gorm.DB) error {
	table := model.ClusterNodeLease{}.TableName()
	if !conn.Migrator().HasTable(table) {
		return conn.Exec(sqlTable).Error
	}
	if conn.Migrator().HasColumn(table, "moves_token") {
		return nil
	}
	return conn.Exec(sqlMovesToken).Error
}

func (r *repository) Claim(ctx context.Context, fn func(Tx) error) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrClaim, err)
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, sqlLock, lockKey); err != nil {
		return fmt.Errorf("%w: %w", ErrClaim, err)
	}
	if err := fn(&claimTx{tx: tx}); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("%w: %w", ErrClaim, err)
	}
	return nil
}

func (r *repository) Renew(ctx context.Context, node int64, token string, ttl time.Duration) (bool, error) {
	res, err := r.db.ExecContext(ctx, sqlRenew, node, token, ttl.Seconds())
	if err != nil {
		return false, err
	}
	rows, err := res.RowsAffected()
	return rows > 0, err
}

func (r *repository) Release(ctx context.Context, node int64, token string) error {
	_, err := r.db.ExecContext(ctx, sqlRelease, node, token)
	return err
}

type claimTx struct {
	tx *sql.Tx
}

func (c *claimTx) Candidates(ctx context.Context, holder string, quarantine time.Duration) (model.ClusterNodeLeaseCandidates, error) {
	var (
		own, free sql.NullInt64
		ownLive   sql.NullBool
	)
	if err := c.tx.QueryRowContext(ctx, sqlCandidates, holder, quarantine.Seconds()).Scan(&own, &ownLive, &free); err != nil {
		return model.ClusterNodeLeaseCandidates{}, fmt.Errorf("%w: %w", ErrPick, err)
	}
	got := model.ClusterNodeLeaseCandidates{OwnLive: ownLive.Bool}
	if own.Valid {
		got.Own = &own.Int64
	}
	if free.Valid {
		got.Free = &free.Int64
	}
	return got, nil
}

func (c *claimTx) Take(ctx context.Context, l model.ClusterNodeLease, ttl, quarantine time.Duration) (bool, error) {
	var got int64
	switch err := c.tx.QueryRowContext(ctx, sqlTake, l.Node, l.Holder, l.Token, ttl.Seconds(), l.Pinned, quarantine.Seconds()).Scan(&got); {
	case errors.Is(err, sql.ErrNoRows):
		return false, nil
	case err != nil:
		return false, fmt.Errorf("%w %d: %w", ErrClaimNode, l.Node, err)
	}
	return true, nil
}

func (c *claimTx) State(ctx context.Context, node int64, quarantine time.Duration) (model.ClusterNodeLeaseState, error) {
	var s model.ClusterNodeLeaseState
	if err := c.tx.QueryRowContext(ctx, sqlState, node, quarantine.Seconds()).Scan(&s.Holder, &s.Live, &s.FreeAt); err != nil {
		return s, fmt.Errorf("%w %d: %w", ErrReadNode, node, err)
	}
	return s, nil
}
