// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package model

import (
	"time"

	"gorm.io/gorm"
)

// AccountMove is everything of the account UserID on its way to the account
// ToUserID. Until MovedAt it only holds the account, whose agents are being
// stopped, and ends by itself at HeldUntil. From then on all is the other
// account's, and the row stays until the rows that only repeat the account
// beside a task, such as messages, have followed.
type AccountMove struct {
	UserID    int64     `gorm:"primaryKey;autoIncrement:false"`
	ToUserID  int64     `gorm:"not null;index:idx_account_moves_to_user_id"`
	StartedAt time.Time `gorm:"not null"`
	// Holder is the one run that holds it: another's finds it gone.
	Holder    string    `gorm:"type:varchar(32);not null"`
	HeldUntil time.Time `gorm:"not null"`
	MovedAt   *time.Time
	// Failed is why the last one moved nothing, once it ended.
	Failed string `gorm:"type:text"`
}

// AccountMoveRequest is what a move is asked to do.
type AccountMoveRequest struct {
	UserID, ToUserID int64
	OnePerson        bool
	Holder           string
	// SupervisorName is what the supervisor ToUserID had is called from now
	// on, if it was ever used.
	SupervisorName string
	// EventRenamed is the body of the task taskID once the event it publishes
	// goes by another name.
	EventRenamed func(body, taskID, name, payloadGuidelines string) string
	// RewriteSkill writes a replacement blob only if its text changes.
	RewriteSkill func(s Skill, file *SkillFile, renamed bool, rewrite func(string) string) error
	// FinishSkills discards unused blobs after each attempt, including retries.
	FinishSkills func(committed bool)
	// Merges are the workspaces the person agreed to have merged, and Apart is
	// asked for those that are not to be; nil for none.
	Merges []WorkspaceMerge
	Apart  MergesApart
	// NextID makes the id of a memory.
	NextID func() int64
}

// WorkspaceMerge is two workspaces of one name that an account's move makes
// one: WorkspaceID, which moves, takes in OtherID. ForkOfID is the WorkspaceID
// of the merge these two are forks in, 0 for no forks. AllowsAll is whether
// allow-all then holds for the other's tasks, which it did not.
type WorkspaceMerge struct {
	WorkspaceID, OtherID int64
	Name                 string
	ForkOfID             int64
	AllowsAll            bool
}

// MergesApart answers which of merges are not to be made, by WorkspaceID.
type MergesApart = func(tx *gorm.DB, merges []WorkspaceMerge) ([]int64, error)

// MovedAccount is what an account's move leaves to do outside the database.
type MovedAccount struct {
	WorkspaceIDs, MachineIDs []int64
	// DeletedWorkspaceID is the supervisor nobody had used; 0 for none.
	DeletedWorkspaceID int64
	// RenamedWorkspaceID is the one that was.
	RenamedWorkspaceID int64
	// Renamed are the rows whose name the other account had too.
	Renamed []RenamedRow
	// Merged are the workspaces that took another in, and SlackLinks the links
	// of those taken in that ended.
	Merged []WorkspaceMerge
	// Forks are those of a workspace taken in, which have another parent now.
	Forks      []int64
	SlackLinks []SlackWorkspaceLink
	// GitLab is the connection the account left, where the other has its own.
	GitLab *GitLabConnection
}

// RenamedRow is a row that goes by another name now.
type RenamedRow struct {
	Table    string
	ID       int64
	From, To string
}

// AccountAgent is an agent that may still run on a machine of an account.
type AccountAgent struct {
	SessionID, MachineID int64
	MachineName          string
	LastSeenAt           *time.Time
}
