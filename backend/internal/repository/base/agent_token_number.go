// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"context"
	"slices"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/agentrq/agentrq/backend/internal/data/model"
)

// RaiseAgentTokenNumber adds one to an account's number and answers it, and lets
// the machines connected now renew their tokens for it: those heard from since
// heardSince, let in until now, and no second socket since calmSince. In one
// transaction, so no server sees the number without them.
func (r *repository) RaiseAgentTokenNumber(ctx context.Context, userID int64, heardSince, calmSince time.Time, ask []int64) (int64, error) {
	var number int64
	err := r.conn(ctx).Transaction(func(tx *gorm.DB) (err error) {
		number, err = RaiseAgentTokenNumberIn(tx, userID, heardSince, calmSince, ask)
		return err
	})
	return number, err
}

// RaiseAgentTokenNumberIn is RaiseAgentTokenNumber as part of tx, a write of
// the caller's: it holds when that is committed, and takes no other connection.
func RaiseAgentTokenNumberIn(tx *gorm.DB, userID int64, heardSince, calmSince time.Time, ask []int64) (int64, error) {
	return raiseIn(tx, userID, heardSince, calmSince, ask, func(machines *gorm.DB) *gorm.DB { return machines })
}

// Connection is one connection of a machine, told by when it was made.
type Connection struct {
	MachineID int64
	Since     time.Time
}

// RaiseAgentTokenNumberSeen is RaiseAgentTokenNumber that renews by itself
// only a machine still on a connection in seen.
func (r *repository) RaiseAgentTokenNumberSeen(ctx context.Context, userID int64, heardSince, calmSince time.Time, ask []int64, seen []Connection) (int64, error) {
	var number int64
	err := r.conn(ctx).Transaction(func(tx *gorm.DB) (err error) {
		number, err = RaiseAgentTokenNumberSeenIn(tx, userID, heardSince, calmSince, ask, seen)
		return err
	})
	return number, err
}

// seenBatch is how many connections one statement names: SQLite refuses an
// expression of about a thousand.
const seenBatch = 200

// RaiseAgentTokenNumberSeenIn is RaiseAgentTokenNumberSeen as part of tx.
func RaiseAgentTokenNumberSeenIn(tx *gorm.DB, userID int64, heardSince, calmSince time.Time, ask []int64, seen []Connection) (int64, error) {
	var among []func(*gorm.DB) *gorm.DB
	for batch := range slices.Chunk(seen, seenBatch) {
		among = append(among, func(machines *gorm.DB) *gorm.DB {
			these := machines.Session(&gorm.Session{NewDB: true})
			for _, c := range batch {
				these = these.Or("id = ? AND connected_at = ?", c.MachineID, c.Since.UTC())
			}
			return machines.Where(these)
		})
	}
	return raiseIn(tx, userID, heardSince, calmSince, ask, among...)
}

// raiseIn raises userID's number and renews those of its machines, not named
// in ask, that one of among narrows to.
func raiseIn(tx *gorm.DB, userID int64, heardSince, calmSince time.Time, ask []int64, among ...func(*gorm.DB) *gorm.DB) (int64, error) {
	// Whatever tx was last asked, none of it applies here.
	tx = tx.Session(&gorm.Session{NewDB: true})
	row := model.AgentTokenNumber{UserID: userID, Number: 1, UpdatedAt: time.Now().UTC()}
	// One statement adds it: two servers raising at once raise it twice.
	err := tx.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "user_id"}},
		DoUpdates: clause.Assignments(map[string]any{"number": gorm.Expr("agent_token_numbers.number + 1"), "updated_at": row.UpdatedAt}),
	}, clause.Returning{Columns: []clause.Column{{Name: "number"}}}).Create(&row).Error
	if err != nil {
		return 0, err
	}
	// A code made before would add a machine taken to be made since.
	if err := tx.Where("user_id = ? AND used_at IS NULL", userID).Delete(&model.EnrolmentCode{}).Error; err != nil {
		return 0, err
	}
	for _, narrow := range among {
		renewed := narrow(tx.Model(&model.Machine{}))
		if len(ask) > 0 {
			renewed = renewed.Where("id NOT IN ?", ask)
		}
		err = renewed.
			Where("user_id = ? AND instance_id <> '' AND last_seen_at >= ?", userID, heardSince).
			Where("contested_at IS NULL OR contested_at < ?", calmSince).
			Where("token_number >= ? OR (renew_number >= ? AND renew_from = connected_from)", row.Number-1, row.Number-1).
			UpdateColumns(map[string]any{"renew_number": row.Number, "renew_from": gorm.Expr("connected_from"), "confirmed_at": nil}).Error
		if err != nil {
			return 0, err
		}
	}
	return row.Number, nil
}

// AgentTokenNumber is an account's number, 0 while nobody has left it.
func (r *repository) AgentTokenNumber(ctx context.Context, userID int64) (int64, error) {
	var row model.AgentTokenNumber
	err := r.conn(ctx).Where("user_id = ?", userID).Limit(1).Find(&row).Error
	return row.Number, err
}

// ListAgentTokenNumbers lists the accounts somebody has left, with their
// numbers.
func (r *repository) ListAgentTokenNumbers(ctx context.Context) (map[int64]int64, error) {
	var rows []model.AgentTokenNumber
	if err := r.conn(ctx).Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make(map[int64]int64, len(rows))
	for _, row := range rows {
		out[row.UserID] = row.Number
	}
	return out, nil
}
