// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package security

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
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

// SecretFingerprint tells one secret from another without holding it, to
// know later which one a token was signed with.
func SecretFingerprint(secret string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte("agentrq token key"))
	return hex.EncodeToString(mac.Sum(nil)[:8])
}
