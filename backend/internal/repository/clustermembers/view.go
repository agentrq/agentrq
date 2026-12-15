// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package clustermembers

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"

	"github.com/agentrq/agentrq/backend/internal/data/model"
)

// View answers what it read before an error too, as callers always had it:
// the clock and the list in force when only the waiting one is broken.
func (r *repository) View(ctx context.Context) (model.ClusterMemberLists, error) {
	var (
		v                          model.ClusterMemberLists
		curEpoch, nxtEpoch         sql.NullInt64
		curMembers, nxtMembers     []byte
		curEffective, nxtEffective sql.NullTime
	)
	if err := r.db.QueryRowContext(ctx, sqlMembersView).Scan(&v.Now, &curEpoch, &curMembers, &curEffective, &nxtEpoch, &nxtMembers, &nxtEffective); err != nil {
		return v, err
	}
	var err error
	if v.Current, err = memberList(curEpoch, curMembers, curEffective); err != nil {
		return v, err
	}
	v.Next, err = memberList(nxtEpoch, nxtMembers, nxtEffective)
	return v, err
}

// memberList is nil for no list.
func memberList(epoch sql.NullInt64, members []byte, effective sql.NullTime) (*model.ClusterMemberListRow, error) {
	if !epoch.Valid {
		return nil, nil
	}
	stored, err := DecodeMembers(members)
	if err != nil {
		return nil, fmt.Errorf("%w %d: %w", ErrList, epoch.Int64, err)
	}
	return &model.ClusterMemberListRow{Epoch: epoch.Int64, EffectiveAt: effective.Time, Members: stored}, nil
}

// DecodeMembers reads a list's members as its jsonb holds them.
func DecodeMembers(b []byte) ([]model.ClusterStoredMember, error) {
	var out []model.ClusterStoredMember
	err := json.Unmarshal(b, &out)
	return out, err
}
