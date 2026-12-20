// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"testing"

	"github.com/agentrq/agentrq/backend/addons/teams"
	"github.com/agentrq/agentrq/backend/internal/service/config"
)

// teamsOn registers the Teams add-on alone for the test, as every server
// built from this repository links it, and turns it on in the app's config
// with no other setting: invitations off, as with no teams block.
func teamsOn(t *testing.T) func(*Config) {
	t.Helper()
	withAddOns(t, teams.AddOn)
	return func(cfg *Config) {
		svc, err := config.Overlay(cfg.ConfigSvc, map[string][]byte{teams.Block: []byte("enabled: true\n")})
		if err != nil {
			t.Fatal(err)
		}
		cfg.ConfigSvc = svc
	}
}
