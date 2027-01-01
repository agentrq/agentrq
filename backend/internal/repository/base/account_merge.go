// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"cmp"
	"context"
	"slices"

	"gorm.io/gorm"

	"github.com/agentrq/agentrq/backend/internal/data/model"
)

// MergesApart is an add-on's say in which workspaces are not merged.
type MergesApart = model.MergesApart

const (
	// ErrMergesChanged is a move whose merges are not those the person saw.
	ErrMergesChanged err = "the workspaces to merge have changed"
	// ErrMergeNotKnown is a merge that an add-on with rows on workspaces knows
	// nothing of.
	ErrMergeNotKnown err = "an add-on with rows on workspaces cannot merge them"
)

// AccountMerges are the workspaces that moving the account from to the account
// to would merge now, each before its forks.
func (r *repository) AccountMerges(ctx context.Context, from, to int64, apart model.MergesApart) ([]model.WorkspaceMerge, error) {
	var out []model.WorkspaceMerge
	err := r.conn(ctx).Transaction(func(tx *gorm.DB) error {
		for _, id := range []int64{from, to} {
			if _, err := r.accounts().Get(tx, id); err != nil {
				return err
			}
		}
		var workspaces []model.Workspace
		if err := tx.Where("user_id IN ?", []int64{from, to}).Order("id").Find(&workspaces).Error; err != nil {
			return err
		}
		var err error
		out, err = mergesOf(tx, workspaces, from, to, apart)
		return err
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// mergesOf pairs the workspaces of from with those of to, without what apart
// leaves as two.
func mergesOf(tx *gorm.DB, workspaces []model.Workspace, from, to int64, apart model.MergesApart) ([]model.WorkspaceMerge, error) {
	all := sameNamed(workspaces, from, to)
	if len(all) == 0 {
		return []model.WorkspaceMerge{}, nil
	}
	if apart != nil {
		// A copy, as it is the add-on's to keep.
		ids, err := apart(tx, slices.Clone(all))
		if err != nil {
			return nil, err
		}
		all = slices.DeleteFunc(all, func(m model.WorkspaceMerge) bool {
			return slices.Contains(ids, m.WorkspaceID) || m.ForkOfID != 0 && slices.Contains(ids, m.ForkOfID)
		})
	}
	if len(all) > 0 && hooks.keepsApart {
		return nil, ErrMergeNotKnown
	}
	return all, nil
}

// agreedMerges refuses a move that would merge other workspaces than the person
// agreed to, or under other terms.
func agreedMerges(tx *gorm.DB, workspaces []model.Workspace, m model.AccountMoveRequest) error {
	now, err := mergesOf(tx, workspaces, m.UserID, m.ToUserID, m.Apart)
	if err != nil {
		return err
	}
	byID := func(a, b model.WorkspaceMerge) int { return cmp.Compare(a.WorkspaceID, b.WorkspaceID) }
	agreed := slices.SortedFunc(slices.Values(m.Merges), byID)
	if !slices.Equal(slices.SortedFunc(slices.Values(now), byID), agreed) {
		return ErrMergesChanged
	}
	return nil
}

// sameNamed is every two workspaces of one name, one of each account, and of
// each two their forks of one name. Of several in one account the first is
// taken: one that is not archived, then the oldest. Two supervisors have one
// name too, by which they are ones.
func sameNamed(workspaces []model.Workspace, from, to int64) []model.WorkspaceMerge {
	pair := func(parent, otherParent int64) (out []model.WorkspaceMerge) {
		of := func(userID, forkOfID int64) []model.Workspace {
			some := slices.DeleteFunc(slices.Clone(workspaces), func(w model.Workspace) bool { return w.UserID != userID || w.ForkOfID != forkOfID })
			slices.SortFunc(some, func(a, b model.Workspace) int {
				return cmp.Or(cmp.Compare(archived(a), archived(b)), cmp.Compare(a.ID, b.ID))
			})
			return some
		}
		others := map[string]model.Workspace{}
		for _, w := range of(to, otherParent) {
			if _, ok := others[w.Name]; !ok {
				others[w.Name] = w
			}
		}
		for _, w := range of(from, parent) {
			other, ok := others[w.Name]
			if !ok {
				continue
			}
			delete(others, w.Name)
			out = append(out, model.WorkspaceMerge{
				WorkspaceID: w.ID, OtherID: other.ID, Name: w.Name, ForkOfID: parent, AllowsAll: w.AllowAllCommands && !other.AllowAllCommands,
			})
		}
		return out
	}
	var out []model.WorkspaceMerge
	for _, m := range pair(0, 0) {
		out = append(append(out, m), pair(m.WorkspaceID, m.OtherID)...)
	}
	return out
}

func archived(w model.Workspace) int {
	if w.ArchivedAt != nil {
		return 1
	}
	return 0
}
