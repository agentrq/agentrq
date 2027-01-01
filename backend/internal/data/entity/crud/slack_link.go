// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

// SlackLink is a workspace's link to Slack, its bot token as stored.
type SlackLink struct {
	WorkspaceID int64
	// UserID is the workspace's account, 0 when the workspace is gone.
	UserID    int64
	ChannelID string
	TeamID    string
	// EnterpriseID is nil where the organisation is not known, and empty
	// where there is none.
	EnterpriseID *string
	// Token is encrypted, with TokenNonce.
	Token      string
	TokenNonce string
}
