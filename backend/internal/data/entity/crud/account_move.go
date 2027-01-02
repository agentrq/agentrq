// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"github.com/agentrq/agentrq/backend/internal/data/dataerr"
)

// ErrAccountMoving is a change of an account that is on its way to another.
const ErrAccountMoving = dataerr.ErrAccountMoving

// Why everything of an account cannot be moved to another.
var (
	ErrMoveRoot          = &MoveError{Message: "The root account belongs to the server and cannot be moved"}
	ErrMoveToItself      = &MoveError{Message: "Everything is there already"}
	ErrMoveImportRunning = &MoveError{Message: "An import is still running in one of the two accounts. Wait for it to end, then move"}
	ErrMoveExportRunning = &MoveError{Message: "An export is still being written in one of the two accounts. Wait for it to end, then move"}
	ErrMoveOlderServer   = &MoveError{Message: "AgentRQ is being updated. Try again in a few minutes"}
	ErrMoveAgentStarted  = &MoveError{Message: "An agent was started while the others were being stopped, so nothing was moved. Try again"}
	ErrMergesChanged     = &MoveError{Message: "The workspaces that would be merged have changed since you looked. Look at the new list, then move"}
	ErrMergeNotKnown     = &MoveError{Message: "Something on this server cannot merge workspaces yet, so nothing can be moved. Ask whoever runs it to update AgentRQ"}
	ErrMoveInterrupted   = &MoveError{Message: "The move was interrupted before anything was moved. Start it again"}
)

// MoveAccountRequest is everything of the account UserID to be given to the
// account ToUserID. SupervisorName is what the supervisor that one has is
// called from then on, if it was ever used.
type MoveAccountRequest struct {
	UserID, ToUserID int64
	SupervisorName   string
	// OnePerson is whether nobody else works on either account: the browsers
	// that are told of its tasks come along then, and are forgotten otherwise.
	OnePerson bool
	// By is the add-on that asks.
	By string
	// Merges are the workspaces the person agreed to have merged.
	Merges []WorkspaceMerge
}

// WorkspaceMerge is two workspaces of one name that an account's move makes
// one: WorkspaceID, which moves, takes in OtherID.
type WorkspaceMerge struct {
	WorkspaceID, OtherID int64
	Name                 string
	// ForkOfID is the WorkspaceID of the merge these two are forks in.
	ForkOfID int64
	// AllowsAll is whether allow-all then holds for the other's tasks too.
	AllowsAll bool
}

// MovedAccount is what moved of an account, for what is not in the database.
type MovedAccount struct {
	WorkspaceIDs, MachineIDs []int64
	// DeletedWorkspaceID is the other account's supervisor nobody had used, and
	// RenamedWorkspaceID the one that was; 0 for none.
	DeletedWorkspaceID, RenamedWorkspaceID int64
	// Merged are the workspaces that took another in.
	Merged []WorkspaceMerge
	// Forks are those of a workspace taken in, which have another parent now.
	Forks []int64
	// Renamed is how many things go by another name, as both had one of it.
	Renamed int
}

// AccountMoveState is how far an account's move is.
type AccountMoveState string

const (
	// AccountMoveNone is no move, or one that ended.
	AccountMoveNone AccountMoveState = ""
	// AccountMoveStopping is its agents being stopped; nothing has moved.
	AccountMoveStopping AccountMoveState = "stopping"
	// AccountMoveMoved is all moved, while its older statistics follow.
	AccountMoveMoved AccountMoveState = "moved"
	// AccountMoveFailed is nothing moved, for the reason given.
	AccountMoveFailed AccountMoveState = "failed"
)

// AccountMove is an account's latest move.
type AccountMove struct {
	State    AccountMoveState
	ToUserID int64
	// Why is the sentence a person reads, of one that failed.
	Why string
}

// MovedSkill is a skill that came with an account's move to UserID, whose files
// may still name the skills that came too as they were called before.
type MovedSkill struct {
	SkillID, UserID int64
	Name            string
	// FormerName is what it was called before; "" for one that kept its name.
	FormerName string
}

// MovedSkillFile is a file of one. Its content is in storage.
type MovedSkillFile struct {
	ID, SkillID, Version    int64
	Path, StorageID, SHA256 string
	SizeBytes               int
}
