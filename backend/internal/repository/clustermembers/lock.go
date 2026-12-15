// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package clustermembers

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"time"

	"github.com/agentrq/agentrq/backend/internal/data/model"
)

// Lock is the session holding the members lock. Every write runs on it, so
// it writes only while the session, and so the lock, lives.
type Lock interface {
	// Publish runs fn in one transaction, and commits it when fn returns nil.
	Publish(ctx context.Context, fn func(PublishTx) error) error
	// Cleanup deletes the beats older than stale and the lists before the
	// one in force.
	Cleanup(ctx context.Context, stale time.Duration) error
	// Drop closes the session, which releases the lock.
	Drop()
}

// PublishTx is one publication's transaction.
type PublishTx interface {
	// Newest is the newest list's members, undecoded, and whether it waits
	// for its time; nil members when there is no list.
	Newest(ctx context.Context) (members []byte, waiting bool, err error)
	// Live are the instances that beat within live, by the database's
	// clock, and are not draining, by id.
	Live(ctx context.Context, live time.Duration) ([]model.ClusterStoredMember, error)
	// Insert adds the next list of members, in force lead after now.
	Insert(ctx context.Context, members []model.ClusterStoredMember, lead time.Duration) (epoch int64, effective time.Time, err error)
}

type lock struct {
	conn *sql.Conn
}

func (l *lock) Publish(ctx context.Context, fn func(PublishTx) error) error {
	tx, err := l.conn.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err := fn(&publishTx{tx: tx}); err != nil {
		return err
	}
	return tx.Commit()
}

func (l *lock) Cleanup(ctx context.Context, stale time.Duration) error {
	if _, err := l.conn.ExecContext(ctx, sqlMembersDeleteStale, stale.Seconds()); err != nil {
		return err
	}
	_, err := l.conn.ExecContext(ctx, sqlMembersDeleteOld)
	return err
}

func (l *lock) Drop() { discard(l.conn) }

// discard closes conn instead of handing it back to the pool, where it
// could still hold the lock.
func discard(conn *sql.Conn) {
	_ = conn.Raw(func(any) error { return driver.ErrBadConn })
	_ = conn.Close()
}

type publishTx struct {
	tx *sql.Tx
}

func (p *publishTx) Newest(ctx context.Context) ([]byte, bool, error) {
	var (
		newest  []byte
		waiting bool
	)
	err := p.tx.QueryRowContext(ctx, sqlMembersNewest).Scan(&newest, &waiting)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	}
	return newest, waiting, err
}

func (p *publishTx) Live(ctx context.Context, live time.Duration) ([]model.ClusterStoredMember, error) {
	rows, err := p.tx.QueryContext(ctx, sqlMembersLive, live.Seconds())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.ClusterStoredMember
	for rows.Next() {
		var m model.ClusterStoredMember
		if err := rows.Scan(&m.ID, &m.UpstreamAddr, &m.InternalAddr); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func (p *publishTx) Insert(ctx context.Context, members []model.ClusterStoredMember, lead time.Duration) (int64, time.Time, error) {
	body, _ := json.Marshal(members)
	var (
		epoch     int64
		effective time.Time
	)
	err := p.tx.QueryRowContext(ctx, sqlMembersPublish, string(body), lead.Seconds()).Scan(&epoch, &effective)
	return epoch, effective, err
}
