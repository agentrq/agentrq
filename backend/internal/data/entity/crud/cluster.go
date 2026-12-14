// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

// ClusterDeliverRequest is a live event one instance forwards, through the
// cluster proxy, to the instance that owns the account.
type ClusterDeliverRequest struct {
	// Account is the user whose account stream it is for.
	Account int64
	// WorkspaceID is the workspace stream it is also for; zero for none.
	WorkspaceID int64
	// Event is the event's JSON, compact, as the bus sends it.
	Event []byte
}
