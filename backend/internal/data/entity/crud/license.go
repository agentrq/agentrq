// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

// ErrLicenseUserLimit is a sign-in that would create an account the
// server's license has no room for.
const ErrLicenseUserLimit err = "this server's license has no room for another account"

// ErrSignUpsOff is a sign-in that would create an account while the admin
// takes no new ones.
const ErrSignUpsOff err = "this server takes no new accounts"
