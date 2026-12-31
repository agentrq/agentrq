// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"time"

	"github.com/agentrq/agentrq/backend/internal/data/dataerr"
)

// ErrMaintenance is a write refused as the server is in maintenance mode: see
// dataerr.ErrMaintenance.
const ErrMaintenance = dataerr.ErrMaintenance

// The phases of maintenance mode. While closing, the servers finish what they
// run and take nothing new; once on, the database refuses every write but an
// admin's.
const (
	MaintenanceOff     = "off"
	MaintenanceClosing = "closing"
	MaintenanceOn      = "on"
)

type (
	// Maintenance is maintenance mode as every server on the database has it.
	Maintenance struct {
		Phase string
		// Round counts the times it was switched on.
		Round int64
		// Message is the admin's, empty for none, and EndsAt when they expect
		// it to end, nil when they did not say.
		Message         string
		EndsAt          *time.Time
		StartedAt, OnAt *time.Time
		// Release is the one that switched it on.
		Release string
	}

	// MaintenanceStatus is what an admin sees of it.
	MaintenanceStatus struct {
		Maintenance
		// Quiet is proved by the database: it refuses every write, and none
		// from before is still open.
		Quiet bool
		// Unguarded are the tables a write could still land in while it is on.
		Unguarded []string
		// WaitingFor is the table whose last open write is waited for.
		WaitingFor string
		// Problem is why the guards could not be put on; it is tried again.
		Problem string
		Servers []MaintenanceServer
		// Open are the tables a cluster's servers go on writing, by design.
		Open []string
	}

	// MaintenanceServer is a server that has seen it begin, and whether what
	// it ran has finished.
	MaintenanceServer struct {
		Name    string
		Drained bool
	}

	// MaintenanceRequest is what an admin says about it.
	MaintenanceRequest struct {
		Message string
		EndsAt  *time.Time
	}

	// MaintenanceError is a request of an admin's that cannot be done, in
	// words for them.
	MaintenanceError struct{ Message string }
)

func (e *MaintenanceError) Error() string { return e.Message }

// Active is whether anybody but an admin is refused.
func (m Maintenance) Active() bool { return m.Phase != MaintenanceOff && m.Phase != "" }
