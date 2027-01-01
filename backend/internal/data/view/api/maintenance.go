// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import "time"

type (
	// MaintenanceNotice is what anybody is told of maintenance mode.
	MaintenanceNotice struct {
		Active  bool       `json:"active"`
		Message string     `json:"message,omitempty"`
		EndsAt  *time.Time `json:"endsAt,omitempty"`
	}

	// MaintenanceStatus is what an admin is.
	MaintenanceStatus struct {
		Phase     string     `json:"phase"`
		Message   string     `json:"message"`
		EndsAt    *time.Time `json:"endsAt,omitempty"`
		StartedAt *time.Time `json:"startedAt,omitempty"`
		OnAt      *time.Time `json:"onAt,omitempty"`
		// Quiet is whether the database is proved to take no write but an
		// admin's; Unguarded are the tables it is not proved for.
		Quiet      bool                `json:"quiet"`
		Unguarded  []string            `json:"unguarded"`
		WaitingFor string              `json:"waitingFor,omitempty"`
		Problem    string              `json:"problem,omitempty"`
		Servers    []MaintenanceServer `json:"servers"`
		// OpenTables are those the servers of a cluster go on writing.
		OpenTables []string `json:"openTables"`
	}

	// MaintenanceServer is a server that has seen it begin.
	MaintenanceServer struct {
		Name    string `json:"name"`
		Drained bool   `json:"drained"`
	}

	// MaintenanceChange is what an admin sends.
	MaintenanceChange struct {
		Message string     `json:"message"`
		EndsAt  *time.Time `json:"endsAt"`
	}
)
