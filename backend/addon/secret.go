// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package addon

import (
	"regexp"
	"strings"
)

// secretField names a setting that holds a secret: a password, a token, a
// signing secret, a private, API or license key.
var secretField = regexp.MustCompile(`(?i)secret|password|token|privatekey|apikey|licensekey|^key$`)

// IsSecret is a setting whose name says it holds a secret, which the config
// page then never shows; a link is none, such as a sign-in provider's tokenUrl.
func IsSecret(key string) bool {
	return secretField.MatchString(key) && !strings.HasSuffix(key, "Url")
}
