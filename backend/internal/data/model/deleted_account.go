// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package model

import (
	"time"

	"github.com/mustafaturan/monoflake"
)

// DeletedEmailSuffix ends every DeletedEmail, and no address: it has no dot.
const DeletedEmailSuffix = "@deleted"

// DeletedEmail is what the email of a deleted account, or admin, becomes:
// <base62 id>@deleted. It holds nothing of the address, and frees it for a new
// one.
func DeletedEmail(id int64) string { return monoflake.ID(id).String() + DeletedEmailSuffix }

// AccountDeletion records that an account was deleted, whichever store keeps
// its row: what refuses its tokens, and has its data deleted, where that store
// is not read. It holds nothing of the person, and stays.
type AccountDeletion struct {
	UserID    int64     `gorm:"primaryKey;autoIncrement:false"`
	DeletedAt time.Time `gorm:"not null;index:idx_account_deletions_deleted_at"`
	// ClearedAt is User.ClearedAt, for an account whose row cannot be read.
	ClearedAt *time.Time
}

// DeletedAccount is what deleting an account's rows leaves outside the
// database, beside its files (DeletedFile): the agents to stop, the
// connections to close and the GitLab token to revoke.
type DeletedAccount struct {
	MachineIDs []int64
	// Sessions are the terminals still running, agents among them.
	Sessions []MachineSession
	// GitLab is nil when the account had connected none.
	GitLab *GitLabConnection
	// WorkspaceIDs are the workspaces whose rows went, forks first.
	WorkspaceIDs []int64
	// SlackLinks are their Slack links, each with its token.
	SlackLinks []SlackWorkspaceLink
	// Imports are the imports that had not ended.
	Imports []AccountImportJob
	// Counts is what went, by table, with the files; only of an emptied one.
	Counts map[string]int64
}

// MachineSession names a session by the machine it runs on.
type MachineSession struct {
	MachineID int64
	ID        int64
}

// DeletedFile is a file a deleted account left in storage, written with the
// deletion and removed once the file is: a restart, or a bucket that fails,
// would otherwise leave it at its public link with no row that names it. So is
// an import's file that is no longer needed. One whose CreatedAt is yet to come
// is only on its way in: its row goes once another names it, and otherwise the
// file does, from then on.
type DeletedFile struct {
	// Store is one of the FileStore names below.
	Store      string    `gorm:"primaryKey;type:varchar(16)"`
	StorageKey string    `gorm:"primaryKey;type:varchar(1024)"`
	CreatedAt  time.Time `gorm:"not null"`
}

// The stores a DeletedFile may be in.
const (
	FileStoreAttachments = "attachments"
	FileStoreSkills      = "skills"
	FileStorePano        = "pano"
	FileStoreHooks       = "hooks"
	FileStoreAvatars     = "avatars"
	FileStoreImports     = "imports"
)

// FileStores are all of them.
var FileStores = []string{FileStoreAttachments, FileStoreSkills, FileStorePano, FileStoreHooks, FileStoreAvatars, FileStoreImports}
