// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	zlog "github.com/rs/zerolog/log"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/internal/service/auth"
	"github.com/agentrq/agentrq/backend/internal/service/security"
)

// warnRootToken tells the operator what is closed for want of a root access
// token of their own, as the server starts and serves everything else.
// signsIn and off are addOnAuthn's answer.
func warnRootToken(cfg Config, signsIn *addon.Authn, off bool) {
	if security.UsableRootToken(cfg.Auth.RootAccessToken) {
		return
	}
	// The server's own providers are not served once an add-on signs people in.
	providers := auth.SignInProviders(cfg.Auth.Google.ClientID, cfg.Auth.GitHub.ClientID, cfg.Auth.OAuth2Providers)
	if off || signsIn == nil && len(providers) == 0 {
		zlog.Error().Msg("Nobody can sign in: AGENTRQ_AUTH_ROOT_ACCESS_TOKEN is not set, or is a public example. " +
			"Set it to a secret (openssl rand -hex 24) and restart.")
		return
	}
	zlog.Error().Msg("The admin pages and root sign-in are closed until AGENTRQ_AUTH_ROOT_ACCESS_TOKEN is set to a value of your own. " +
		"Make one with: openssl rand -hex 24")
}
