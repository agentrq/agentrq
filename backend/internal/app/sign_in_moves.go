// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	zlog "github.com/rs/zerolog/log"

	"github.com/agentrq/agentrq/backend/internal/service/auth"
)

// warnSignInMoves tells the operator of a server people sign in to with a
// provider that this sign-in moves to AgentRQ Pro.
func warnSignInMoves(cfg Config) {
	names := auth.SignInProviders(cfg.Auth.Google.ClientID, cfg.Auth.GitHub.ClientID, cfg.Auth.OAuth2Providers)
	if len(names) > 0 {
		zlog.Warn().Strs("providers", names).Msg(auth.SignInMovesNotice)
	}
}
