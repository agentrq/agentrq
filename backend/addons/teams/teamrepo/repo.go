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
	// PanoDocUnshared runs the PanoDocUnshared hooks.
	PanoDocUnshared func(tx *gorm.DB, teamID, docID int64) error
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

// memoryRow is when a server memory of a workspace was last written.
type memoryRow struct {
	WorkspaceID int64
	UpdatedAt   time.Time
}

func (memoryRow) TableName() string { return "memories" }

// PanoDoc is a server Pano doc as a team lists it: every column but its
// markdown.
type PanoDoc struct {
	ID                   int64
	CreatedAt            time.Time
	UpdatedAt            time.Time
	UserID               int64
	Title                string
	Excerpt              string
	SizeBytes            int
	CreatedByWorkspaceID int64
	UpdatedByWorkspaceID int64
	TTLDays              int
	ExpiresAt            time.Time
	Color                uint8
	ChecklistDone        int
	ChecklistTotal       int
	Version              int64
}

func (PanoDoc) TableName() string { return "pano_docs" }

// panoDocExists is addon.ErrNotFound unless the user owns the doc and it
// has not expired by now.
func panoDocExists(tx *gorm.DB, userID, docID int64, now time.Time) error {
	var n int64
	if err := tx.Model(&PanoDoc{}).Where("id = ? AND user_id = ? AND expires_at > ?", docID, userID, now).Count(&n).Error; err != nil {
		return err
	}
	if n == 0 {
		return addon.ErrNotFound
	}
	return nil
}

// failedGitSyncAccounts are the accounts with a sync in m whose last push
// failed.
func failedGitSyncAccounts(db *gorm.DB, m any) ([]int64, error) {
	ids := []int64{}
	err := db.Model(m).Where("last_error <> ?", "").Distinct().Order("user_id").Pluck("user_id", &ids).Error
	return ids, err
}

// hasFailedGitSync is whether the account has a sync in m whose last push
// failed.
func hasFailedGitSync(db *gorm.DB, m any, userID int64) (bool, error) {
	var ids []int64
	if err := db.Model(m).Where("user_id = ? AND last_error <> ?", userID, "").Limit(1).Pluck("id", &ids).Error; err != nil {
		return false, err
	}
	return len(ids) > 0, nil
}

type err string

func (e err) Error() string { return string(e) }
