// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package access

import (
	zlog "github.com/rs/zerolog/log"

	"github.com/agentrq/agentrq/backend/internal/service/security"
)

// onlyRootSignsIn is a server where no add-on signs people in: none is there,
// or the one that is on is not running.
func onlyRootSignsIn(addOn, off bool) bool { return off || !addOn }

// RootSignInOn is whether root sign-in is on. The setting, enabled, counts
// only while an add-on signs people in: addOn says one is there, and off that
// it is on but not running.
func RootSignInOn(enabled, addOn, off bool) bool {
	return enabled || onlyRootSignsIn(addOn, off)
}

// WarnRootToken tells the operator what is closed for want of a root access
// token of their own, as the server starts and serves everything else.
func WarnRootToken(token string, addOn, off bool) {
	if security.UsableRootToken(token) {
		return
	}
	if onlyRootSignsIn(addOn, off) {
		zlog.Error().Msg("Nobody can sign in: AGENTRQ_AUTH_ROOT_ACCESS_TOKEN is not set, or is a public example. " +
			"Set it to a secret (openssl rand -hex 24) and restart.")
		return
	}
	zlog.Error().Msg("The admin pages and root sign-in are closed until AGENTRQ_AUTH_ROOT_ACCESS_TOKEN is set to a value of your own. " +
		"Make one with: openssl rand -hex 24")
}
