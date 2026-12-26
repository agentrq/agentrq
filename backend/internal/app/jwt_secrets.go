// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"strings"

	zlog "github.com/rs/zerolog/log"

	"github.com/agentrq/agentrq/backend/internal/service/security"
)

// warnJWTSecrets tells the operator of a server that has run before which of
// its two secrets to replace. It serves everybody as before until then: a new
// secret signs people out, or agents, so the operator picks the time.
func warnJWTSecrets(cfg Config) {
	var replace []string
	if !security.UsableJWTSecret(cfg.Auth.APIJWTSecret) {
		replace = append(replace, "auth.apiJwtSecret")
	}
	if !security.UsableJWTSecret(cfg.Auth.MCPJWTSecret) {
		replace = append(replace, "auth.mcpJwtSecret")
	}
	if len(replace) == 0 {
		return
	}
	zlog.Error().Strs("settings", replace).Msg("Replace " + strings.Join(replace, " and ") + ": a blank secret, or an example from a guide, does not count as one of your own. " +
		"Use Generate at /admin/config, under Auth, save, and restart the server. If the admin pages are closed, set AGENTRQ_AUTH_ROOT_ACCESS_TOKEN first. " +
		"Who signs in or connects again after that: https://github.com/agentrq/agentrq/blob/main/docs/SETUP_PRODUCTION.md#replace-a-secret")
}
