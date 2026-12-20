// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Package teamrepo stores the Teams add-on's rows: teams, their members,
// invitations and activity, and the workspaces shared with them. It reads
// the server's database through the add-on API's DB, and is given what it
// needs of the server's own code in Deps.
package teamrepo

import (
	"context"
	"time"

	"gorm.io/gorm"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/addons/teams/teammodel"
)

// Deps is what the team rows' changes need of the server: a lock on an
// account, the team skills' rows, and the team hooks, which every add-on
// registered hears.
type Deps struct {
	// LockUser holds an account's row until the transaction ends.
	LockUser func(tx *gorm.DB, userID int64) error
	// DeleteTeamSkills deletes a team's skills, giving back their files' blob
	// keys, deleted once the change commits.
	DeleteTeamSkills func(tx *gorm.DB, teamID int64) ([]string, error)
	// DropSkillChoices deletes the workspaces' team skill choices in a team.
	DropSkillChoices func(tx *gorm.DB, teamID int64, workspaceIDs []int64) error
	// OptInSkillsOnNow opts a share's workspace into the team skills its
	// agent uses now, as its auto opt-in turns off.
	OptInSkillsOnNow func(tx *gorm.DB, s teammodel.WorkspaceShare, newID func() int64, at time.Time) error
	// TeamDeleting runs the TeamDeleting hooks.
	TeamDeleting func(tx *gorm.DB, teamID int64) error
	// MemberLeaving runs the MemberLeaving hooks.
	MemberLeaving func(tx *gorm.DB, teamID, callerID, userID int64, at time.Time) error
	// WorkspaceUnshared runs the WorkspaceUnshared hooks.
	WorkspaceUnshared func(tx *gorm.DB, teamID, workspaceID, userID int64, at time.Time) error
}

// Repo is the team rows' store.
type Repo struct {
	db   func(ctx context.Context) *gorm.DB
	deps Deps
}

// New is a store reading and writing through db, a connection for the
// request's context.
func New(db func(ctx context.Context) *gorm.DB, deps Deps) *Repo {
	return &Repo{db: db, deps: deps}
}

func (r *Repo) conn(ctx context.Context) *gorm.DB { return r.db(ctx) }

// change runs fn in a transaction whose hooks may queue work with
// addon.AfterCommit: it runs once the transaction commits, never if it rolls
// back.
func (r *Repo) change(ctx context.Context, fn func(tx *gorm.DB) error) error {
	ctx, done := addon.WithAfterCommit(ctx)
	err := r.conn(ctx).Transaction(fn)
	done(err)
	return err
}

// workspaceRow is a server workspace, as the team rows' reads join it.
type workspaceRow struct{}

func (workspaceRow) TableName() string { return "workspaces" }

type err string

func (e err) Error() string { return string(e) }
