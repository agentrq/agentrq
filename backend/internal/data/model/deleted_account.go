// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package model

import "github.com/mustafaturan/monoflake"

// DeletedEmail is what a deleted account's email becomes: deleted_<base62
// id>_<email>. It frees the address for a new account while the audit log's
// ids still lead to who it was, until the row is purged.
func DeletedEmail(userID int64, email string) string {
	return "deleted_" + monoflake.ID(userID).String() + "_" + email
}

// DeletedAccount is what deleting an account's rows leaves outside the
// database: the files to delete, the connections to close and the GitLab
// token to revoke.
type DeletedAccount struct {
	WorkspaceIDs []int64
	MachineIDs   []int64
	// Attachments are the tasks' files by the workspace they are kept under:
	// a fork's are under its parent.
	Attachments map[int64][]TaskAttachment
	// SkillFiles, PanoFiles and HookModules are keys in their own stores.
	SkillFiles  []string
	PanoFiles   []string
	HookModules []string
	// Picture is the sign-in picture's link; empty when there was none.
	Picture string
	// GitLab is nil when the account had connected none.
	GitLab *GitLabConnection
}
