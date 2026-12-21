// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package teams

import (
	"gorm.io/gorm"

	"github.com/agentrq/agentrq/backend/addons/teams/teammodel"
	"github.com/agentrq/agentrq/backend/addons/teams/teamrepo"
)

// What another add-on reads and writes of Teams' rows, in its own
// transaction, tx, so it takes Teams' locks in the order its own changes
// need. Its SQL names none of Teams' tables: it reads them through the
// queries below, each selecting the columns it names, which it may filter
// on, select from, or join as a derived table, (?) AS name.

// Member is the user's membership of the team, read in tx; addon.ErrNotFound
// when they are not in it.
func Member(tx *gorm.DB, teamID, userID int64) (teammodel.TeamMember, error) {
	return teamrepo.Member(tx, teamID, userID)
}

// LockTeam holds the team's row until tx ends, as every team change does,
// without moving the team's version: a membership read after it sees every
// change committed before, and a team change waits for tx. addon.ErrNotFound
// when the team is gone.
func LockTeam(tx *gorm.DB, teamID int64) error { return teamrepo.LockTeam(tx, teamID) }

// SharePanoDoc shares s.DocID, a Pano doc of s.UserID's, with s.TeamID, and
// records it as act, at s.CreatedAt, as Teams' own share does: the caller
// holds the team's row (LockTeam) and has read the owner's membership in tx.
// made is false when the doc was shared there already, which changes nothing
// and records nothing.
func SharePanoDoc(tx *gorm.DB, s teammodel.PanoDocShare, act teammodel.TeamManagementActivity) (made bool, err error) {
	return teamrepo.SharePanoDoc(tx, s, act)
}

// Members selects every team's members: team_id and user_id.
func Members(tx *gorm.DB) *gorm.DB {
	return tx.Model(&teammodel.TeamMember{}).Select("team_id, user_id")
}

// Teams selects every team: id and name.
func Teams(tx *gorm.DB) *gorm.DB {
	return tx.Model(&teammodel.Team{}).Select("id, name")
}

// WorkspaceShares selects every workspace shared with a team, as its owner
// shared it (a fork is never shared: it follows its parent): team_id,
// workspace_id, user_id (the owner), hide_tasks (its tasks held back from
// the team) and team_workspace_id (the team workspace it shows in).
func WorkspaceShares(tx *gorm.DB) *gorm.DB {
	return tx.Model(&teammodel.WorkspaceShare{}).Select("team_id, workspace_id, user_id, hide_tasks, team_workspace_id")
}

// TeamWorkspaces selects every team workspace: id, team_id, name, and
// name_key, which orders them as the team lists them.
func TeamWorkspaces(tx *gorm.DB) *gorm.DB {
	return tx.Model(&teammodel.TeamWorkspace{}).Select("id, team_id, name, name_key")
}

// PanoDocShares selects every Pano doc shared with a team: team_id, doc_id
// and user_id (its owner).
func PanoDocShares(tx *gorm.DB) *gorm.DB {
	return tx.Model(&teammodel.PanoDocShare{}).Select("team_id, doc_id, user_id")
}
