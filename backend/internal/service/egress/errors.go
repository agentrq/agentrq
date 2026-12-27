// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package egress

type err string

func (e err) Error() string { return string(e) }

// errNoAttempt is a dial that ended without an answer, as by a panic.
const errNoAttempt err = "egress: a connection attempt gave no answer"
