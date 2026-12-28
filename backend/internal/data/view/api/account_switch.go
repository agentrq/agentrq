// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

// ChangeAccountRequest names the account to work on; "" is the person's own.
type ChangeAccountRequest struct {
	AccountID string `json:"accountId"`
}
