// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

// AccountClosed is what a closed account is told: what a refusal says, and the
// web app's pages it can use, the first where its person is sent.
type AccountClosed struct {
	Message string
	Pages   []string
}
