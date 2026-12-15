// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Package clustermembers keeps the cluster's live list in Postgres, in
// cluster mode: every instance's beat in cluster_instances, and the
// numbered lists the members lock's holder publishes in
// cluster_member_lists. Every time in them is the database's.
package clustermembers

import (
	"context"
	"database/sql"
	"encoding/json"
	"strconv"
	"time"

	"github.com/agentrq/agentrq/backend/internal/data/model"
)

// ErrList prefixes a list whose members cannot be decoded, with its epoch:
// "list 3: ...".
const ErrList err = "list"

// Pool is the pool the repository uses: *sql.DB.
type Pool interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
	BeginTx(ctx context.Context, opts *sql.TxOptions) (*sql.Tx, error)
	Conn(ctx context.Context) (*sql.Conn, error)
}

// Repository is the live list's tables.
type Repository interface {
	// ServerVersion is the server's server_version_num.
	ServerVersion(ctx context.Context) (int, error)
	// Migrate creates the tables when they are missing, under the migration
	// lock, as two instances creating one table at once can fail.
	Migrate(ctx context.Context) error
	// Beat upserts row at the database's now(); restart, on a process's
	// first beat, restarts started_at. changed is false when another
	// instance beat under row's id, at other addresses, within live.
	Beat(ctx context.Context, row model.ClusterInstanceRow, restart bool, live time.Duration) (changed bool, err error)
	// View reads the database's clock, the list in force and the one
	// waiting, in one statement.
	View(ctx context.Context) (model.ClusterMemberLists, error)
	// Instances reads the instances that beat within live, draining ones
	// too, and the database's clock.
	Instances(ctx context.Context, live time.Duration) (model.ClusterInstancesSeen, error)
	// TryLock tries the members lock on a session of its own, which holds
	// it while it lives, and ends once quiet for quiet. Lock is nil, and the
	// session back in the pool, when another session holds it.
	TryLock(ctx context.Context, quiet time.Duration) (Lock, error)
}

type repository struct {
	db Pool
}

// New returns the repository on db.
func New(db Pool) Repository {
	return &repository{db: db}
}

func (r *repository) ServerVersion(ctx context.Context) (int, error) {
	var version int
	err := r.db.QueryRowContext(ctx, sqlMembersServerVersion).Scan(&version)
	return version, err
}

func (r *repository) Migrate(ctx context.Context) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	for _, q := range []string{sqlMembersSchemaLock, sqlMembersInstancesTable, sqlMembersListsTable} {
		if _, err := tx.ExecContext(ctx, q); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (r *repository) Beat(ctx context.Context, row model.ClusterInstanceRow, restart bool, live time.Duration) (bool, error) {
	res, err := r.db.ExecContext(ctx, sqlMembersBeat, row.InstanceID, row.UpstreamAddr, row.InternalAddr, row.Draining, restart, live.Seconds())
	if err != nil {
		return false, err
	}
	// The driver reads the count from the command tag: it never fails.
	n, _ := res.RowsAffected()
	return n != 0, nil
}

func (r *repository) TryLock(ctx context.Context, quiet time.Duration) (Lock, error) {
	conn, err := r.db.Conn(ctx)
	if err != nil {
		return nil, err
	}
	var got bool
	if err := conn.QueryRowContext(ctx, sqlMembersTryLock, membersLockKey, strconv.FormatInt(quiet.Milliseconds(), 10)).Scan(&got); err != nil {
		// Closed, not pooled: the try may have taken the lock.
		discard(conn)
		return nil, err
	}
	if !got {
		_ = conn.Close()
		return nil, nil
	}
	return &lock{conn: conn}, nil
}

func (r *repository) Instances(ctx context.Context, live time.Duration) (model.ClusterInstancesSeen, error) {
	var (
		v    model.ClusterInstancesSeen
		body []byte
	)
	if err := r.db.QueryRowContext(ctx, sqlMembersInstances, live.Seconds()).Scan(&v.Now, &body); err != nil {
		return v, err
	}
	// Postgres built the body: it always decodes.
	return v, json.Unmarshal(body, &v.Instances)
}
