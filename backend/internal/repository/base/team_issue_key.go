// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"context"
	"errors"

	"gorm.io/gorm"

	"github.com/agentrq/agentrq/backend/internal/data/model"
)

// A team's issue key is a column of its own: set once, it never changes.

// ErrIssueKeySet is a team whose issue key is set, to another one.
var ErrIssueKeySet = errors.New("the team's issue key is set and never changes")

// lockTeam holds the team's row until the transaction ends, as lockUser
// holds an account's, without moving its version: a cap on the team's
// projects is counted under it, and a share made without a team version.
// ErrNotFound when the team is gone.
func lockTeam(tx *gorm.DB, teamID int64) error {
	res := tx.Exec("UPDATE teams SET id = id WHERE id = ?", teamID)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrNotFound
	}
	return nil
}

// hasIssueKey locks the team and reports whether it has key already, which
// setting again changes nothing, the team's version included;
// ErrIssueKeySet when it has another, whatever version the caller read.
// ErrNotFound unless the caller is in the team.
func hasIssueKey(tx *gorm.DB, teamID, callerID int64, key string) (bool, error) {
	if err := lockTeam(tx, teamID); err != nil {
		return false, err
	}
	if _, err := member(tx, teamID, callerID); err != nil {
		return false, err
	}
	t, err := first[model.Team](tx.Where("id = ?", teamID))
	if err == nil && t.IssueKey != "" && t.IssueKey != key {
		err = ErrIssueKeySet
	}
	return t.IssueKey == key, err
}

// setIssueKey gives the team, which hasIssueKey found with none, its issue
// key, recording it.
func setIssueKey(tx *gorm.DB, teamID int64, key string, act model.TeamManagementActivity) error {
	if err := tx.Exec("UPDATE teams SET issue_key = ? WHERE id = ?", key, teamID).Error; err != nil {
		return err
	}
	act.TeamID, act.Action = teamID, model.TeamActivityIssueKeySet
	act.Details = TeamActivityDetails(map[string]string{"issueKey": key})
	return record(tx, act)
}

// SetTeamIssueKey sets the team's issue key from version, as a member, and
// returns the new version; 0 when the team has that key already, which
// changes nothing. ErrIssueKeySet when it has another.
func (r *repository) SetTeamIssueKey(ctx context.Context, teamID, callerID, version int64, key string, act model.TeamManagementActivity) (int64, error) {
	var next int64
	err := r.conn(ctx).Transaction(func(tx *gorm.DB) error {
		has, err := hasIssueKey(tx, teamID, callerID, key)
		if err != nil || has {
			return err
		}
		if next, err = changeTeam(tx, teamID, callerID, version, act.CreatedAt); err != nil {
			return err
		}
		act.ActorUserID = callerID
		return setIssueKey(tx, teamID, key, act)
	})
	return next, err
}
