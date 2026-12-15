// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

type (
	// AdminStats is the operator's view of the server: in total and per user,
	// busiest first. MCP connections are the streams open on the instance that
	// answered; machines are those online anywhere.
	AdminStats struct {
		MCPConnections int              `json:"mcpConnections"`
		Machines       int              `json:"machines"`
		Users          []UserAdminStats `json:"users"`
		// Cluster is set in cluster mode only: MCP connections are then
		// counted on every instance with a fresh count.
		Cluster *AdminStatsCluster `json:"cluster,omitempty"`
	}

	// AdminStatsCluster says which instances the MCP connections were
	// counted on, and whether any is left out.
	AdminStatsCluster struct {
		Instances []string `json:"instances"`
		Missing   []string `json:"missing"`
		// Partial is true when an instance's count is stale, or the counts
		// could not be read.
		Partial bool `json:"partial"`
	}

	UserAdminStats struct {
		UserID         string `json:"userId"`
		MCPConnections int    `json:"mcpConnections"`
		Machines       int    `json:"machines"`
	}
)
