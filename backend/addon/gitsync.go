// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package addon

import (
	"context"
	"time"
)

// GitSync is what an add-on adds to the server's Git Sync: the workspaces
// whose syncs an account's change pushes besides its own, skills in a
// workspace's snapshot besides the account's, and syncs of its own, such
// as a team workspace's. A push lists what the add-on gave under its name;
// while it is off, a workspace's push keeps what it gave last, so a
// repository never loses its content because the add-on is off or gone.
type GitSync struct {
	// Workspaces are the workspaces, besides the account's own, whose syncs
	// push when userID's skills or memory change, such as the workspaces
	// shared with a team they are in.
	Workspaces func(ctx context.Context, userID int64) ([]int64, error)
	// Skills are skills a workspace's agent sees besides its owner's own,
	// which its sync pushes too.
	Skills func(ctx context.Context, userID, workspaceID int64) ([]GitSkill, error)
	// Targets are the add-on's own syncs that push when userID's skills or
	// memory change, and Snapshot what one of them pushes: its skills, or
	// a *Refusal the person reads on its page.
	Targets  func(ctx context.Context, userID int64) ([]GitTarget, error)
	Snapshot func(ctx context.Context, t GitTarget) ([]GitSkill, error)
	// Record stores how a push of one of its targets went, as t holds it
	// now; Pushed counts a push of one under its outcome, GitPushSuccess or
	// GitPushFailed.
	Record func(ctx context.Context, t GitTarget) error
	Pushed func(ctx context.Context, t GitTarget, outcome string)
	// Failed are the accounts one of whose targets' last push failed, which
	// a start pushes again; HasFailed asks it of one account, as a cluster
	// instance does when the account is routed to it.
	Failed    func(ctx context.Context) ([]int64, error)
	HasFailed func(ctx context.Context, userID int64) (bool, error)
}

// The outcomes GitSync.Pushed counts.
const (
	GitPushSuccess = "success"
	GitPushFailed  = "failed"
)

// The providers a sync pushes to.
const (
	GitProviderGitHub = "github"
	GitProviderGitLab = "gitlab"
)

// GitRepository is a repository a sync can push to, on its provider.
type GitRepository struct {
	Provider string
	Repo     string
}

// GitSkill is a skill a push writes, under Folder/<Name>: Folder is a path
// under the repository's .agentrq/skills/, one id, such as its team
// workspace's. ID, UpdatedAt, FileCount and TotalBytes say whether it
// changed since the last push, before Files reads it. Without Files, the
// server reads the files of the skill of that ID in its own skill store,
// as of one Host.AccountSkills wrote.
type GitSkill struct {
	Folder     string
	Name       string
	ID         int64
	UpdatedAt  time.Time
	FileCount  int
	TotalBytes int
	Files      func(ctx context.Context) ([]SkillFile, error)
}

// GitTarget is one of an add-on's own syncs: where it pushes, as the
// account UserID, and how its last push went. ClaimID names its claim on
// the branch, one id; Description and Message are its plugin description
// and commit message. ID, Group and Scope are the add-on's own, such as
// the sync's id, its team's and its team workspace's.
type GitTarget struct {
	ID           int64
	Group        int64
	Scope        int64
	UserID       int64
	Provider     string
	Repo         string
	Branch       string
	ClaimID      string
	Description  string
	Message      string
	Digest       string
	LastSyncedAt *time.Time
	LastCommit   string
	LastURL      string
	LastError    string
}
