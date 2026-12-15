// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"cmp"
	"encoding/json"
	"slices"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	view "github.com/agentrq/agentrq/backend/internal/data/view/api"
)

// FromAdminStatsToHTTPResponse renders each user's MCP connections and online
// machines, keyed by user id, as one row per user with either. Busiest first
// by connections, then machines, then user id, so two reads of the same state
// agree.
func FromAdminStatsToHTTPResponse(mcpConnections, machines map[string]int) []byte {
	data, _ := json.Marshal(adminStats(mcpConnections, machines))
	return data
}

// FromClusterAdminStatsToHTTPResponse is FromAdminStatsToHTTPResponse in
// cluster mode, with the MCP connections counted on every instance with a
// fresh count, and which those were.
func FromClusterAdminStatsToHTTPResponse(connections entity.ClusterConnections, machines map[string]int) []byte {
	out := adminStats(connections.ByUser, machines)
	out.Cluster = &view.AdminStatsCluster{Instances: connections.Instances, Missing: connections.Missing, Partial: connections.Partial}
	data, _ := json.Marshal(out)
	return data
}

func adminStats(mcpConnections, machines map[string]int) view.AdminStats {
	rows := make(map[string]*view.UserAdminStats, len(mcpConnections)+len(machines))
	row := func(userID string) *view.UserAdminStats {
		if rows[userID] == nil {
			rows[userID] = &view.UserAdminStats{UserID: userID}
		}
		return rows[userID]
	}
	out := view.AdminStats{Users: make([]view.UserAdminStats, 0, len(rows))}
	for userID, n := range mcpConnections {
		row(userID).MCPConnections = n
		out.MCPConnections += n
	}
	for userID, n := range machines {
		row(userID).Machines = n
		out.Machines += n
	}
	for _, r := range rows {
		out.Users = append(out.Users, *r)
	}
	slices.SortFunc(out.Users, func(a, b view.UserAdminStats) int {
		return cmp.Or(
			cmp.Compare(b.MCPConnections, a.MCPConnections),
			cmp.Compare(b.Machines, a.Machines),
			cmp.Compare(a.UserID, b.UserID),
		)
	})
	return out
}
