// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

type err string

func (e err) Error() string { return string(e) }

// MayBeStoredError is the failure of a write that may have been stored all
// the same: it came as the database committed.
type MayBeStoredError struct{ Err error }

func (e MayBeStoredError) Error() string { return e.Err.Error() }

func (e MayBeStoredError) Unwrap() error { return e.Err }
