// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

// ErrRootAccountEmail is a sign-in through a provider that says a person has
// the root account's address, which only the root access token signs in.
const ErrRootAccountEmail err = "this address is the server's root account's, which signs in with the root access token only"
