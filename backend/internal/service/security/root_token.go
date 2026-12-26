// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package security

import (
	"slices"
	"strings"
)

// publishedRootTokens are the root access tokens this repository has shown as a
// default or an example, in lower case. Never remove one: a server may still
// be set to it.
var publishedRootTokens = []string{
	"agentrq",
	"agentrq-qa",
	"agentrq-verify",
	"change-me",
	"change-me-root-token",
	"qa-root-token",
	"...",
	"<a long random string: it opens the admin pages>",
}

// UsableRootToken reports whether token is the operator's own: not blank, and
// not one that anybody can read in this repository, in any case or with spaces
// around it.
func UsableRootToken(token string) bool {
	token = strings.ToLower(strings.TrimSpace(token))
	return token != "" && !slices.Contains(publishedRootTokens, token)
}
