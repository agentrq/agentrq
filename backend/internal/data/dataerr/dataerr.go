// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Package dataerr holds the errors a read or a write ends in that a handler
// must tell apart. The repository returns each under its own name, and
// controllers often pass it on as it came, so entity names the same value:
// a handler tests for it there, without importing the repository. It imports
// nothing of ours.
package dataerr

type err string

func (e err) Error() string { return string(e) }

// ErrNotFound is a row that is not there, or not the caller's:
// base.ErrNotFound and entity.ErrNotFound.
const ErrNotFound err = "not found"

// ErrVersionConflict is a write made on a version of a doc or memory that
// has since changed: base.ErrVersionConflict and entity.ErrVersionConflict.
const ErrVersionConflict err = "version conflict"
