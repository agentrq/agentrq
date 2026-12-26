// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	zlog "github.com/rs/zerolog/log"

	"github.com/agentrq/agentrq/backend/internal/service/security"
)

// warnRootToken tells the operator that what the root access token opens is
// closed, as the server starts and serves everything else without one.
func warnRootToken(cfg Config) {
	if !security.UsableRootToken(cfg.Auth.RootAccessToken) {
		zlog.Error().Msg("The admin pages and root sign-in are closed until AGENTRQ_AUTH_ROOT_ACCESS_TOKEN is set to a value of your own. " +
			"Make one with: openssl rand -hex 24")
	}
}
