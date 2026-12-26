// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package security

import (
	"slices"
	"strings"
)

// publishedJWTSecrets are the JWT secrets a guide or a script has shown, in
// lower case, beside publishedRootTokens. Never remove one: a server may still
// be set to it.
var publishedJWTSecrets = []string{
	"agentrq-secret-change-me",
	"agentrq-qa-jwt-secret",
	"agentrq-verify-jwt-secret",
	"change-me-to-a-long-random-secret",
	"change-me-to-a-long-random-secret-32-chars-min",
	"change-me-to-a-random-secret-at-least-32-chars",
	"use-a-cryptographically-random-string-here",
}

// UsableJWTSecret reports whether secret is the operator's own, as
// UsableRootToken does a root token.
func UsableJWTSecret(secret string) bool {
	return UsableRootToken(secret) && !slices.Contains(publishedJWTSecrets, strings.ToLower(strings.TrimSpace(secret)))
}
