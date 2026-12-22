// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package addon

type err string

func (e err) Error() string { return string(e) }

// ErrVersionConflict is a write made on a version of a row that has since
// changed: the server's own, which an add-on's store answers too, so a
// handler tells a conflict the same way whoever wrote.
const ErrVersionConflict err = "version conflict"
