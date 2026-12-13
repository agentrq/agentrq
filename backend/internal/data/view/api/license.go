// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import "time"

type (
	// LicenseStatus is the edition the server runs under and how its key
	// stands, for the admin.
	LicenseStatus struct {
		// Edition is agplv3, polyform-noncommercial or commercial; empty
		// until an admin chose, and SetupRequired says so.
		Edition       string `json:"edition"`
		SetupRequired bool   `json:"setupRequired"`
		// Status is ok, unset, notNeeded, missing, invalid, expired or
		// otherServer; Reason says why, when it is not ok.
		Status string `json:"status"`
		Reason string `json:"reason,omitempty"`
		// Key is what the key grants, when it is genuine.
		Key *LicenseKey `json:"key,omitempty"`
	}

	// LicenseKey is what a genuine key grants; 0 is no limit.
	LicenseKey struct {
		Type                    string     `json:"type"`
		ServerName              string     `json:"serverName"`
		Subject                 string     `json:"subject,omitempty"`
		AddOns                  []string   `json:"addons"`
		MaxUsers                int        `json:"maxUsers"`
		MaxRunningAgentsPerUser int        `json:"maxRunningAgentsPerUser"`
		ExpiresAt               *time.Time `json:"expiresAt,omitempty"`
	}
)
