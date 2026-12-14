// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

// ClusterConnections are the agent streams open across the cluster, by
// base62 user id as mcp.Manager.ConnectionsByUser keys them, and the
// instances they were counted on.
type ClusterConnections struct {
	ByUser    map[string]int
	Instances []string
	Missing   []string
	// Partial is true when an instance or the proxy did not answer: ByUser
	// then leaves out what they hold.
	Partial bool
}
