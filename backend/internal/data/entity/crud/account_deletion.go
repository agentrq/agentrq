// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

// AccountDeletionPhrase is what a person types to delete their account.
const AccountDeletionPhrase = "DELETE ALL MY DATA"

// AccountDeletionError refuses a deletion, with the sentence to show.
type AccountDeletionError struct {
	Message string
}

func (e *AccountDeletionError) Error() string { return e.Message }

type (
	// DeleteAccountRequest deletes the signed-in person's own account.
	// Confirmation is what they typed: AccountDeletionPhrase, exactly.
	DeleteAccountRequest struct {
		UserID       string
		Confirmation string
	}

	// DeleteAccountResponse names what the caller still holds open for the
	// account: its workspaces' MCP servers and its machines' connections.
	DeleteAccountResponse struct {
		WorkspaceIDs []int64
		MachineIDs   []int64
	}
)
