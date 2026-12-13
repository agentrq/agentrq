// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import "errors"

// ErrLicenseUserLimit is a sign-in that would create an account the
// server's license has no room for.
var ErrLicenseUserLimit = errors.New("this server's license has no room for another account")
