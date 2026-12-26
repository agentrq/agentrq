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
// know later which one a token was signed with. It is kept in the database, so
// it is keyed with key, which never is: without it no guess at secret can be
// checked against it.
//
// Its first 8 characters name key alone: fingerprints made with another key
// say nothing of whether the secret is the same, and are never compared.
func SecretFingerprint(key, secret string) string {
	sum := func(message string) []byte {
		mac := hmac.New(sha256.New, []byte(key))
		mac.Write([]byte(message))
		return mac.Sum(nil)
	}
	return hex.EncodeToString(sum("agentrq token key id")[:4]) + hex.EncodeToString(sum("agentrq token key\x00" + secret)[:8])
}
