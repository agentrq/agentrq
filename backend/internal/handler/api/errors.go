// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

type err string

func (e err) Error() string { return string(e) }

// How an export ended without its file taken whole.
const (
	errBrokenOff       err = "the export was broken off"
	errWritingPanicked err = "writing the export panicked"
)
