// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package accountimport

type err string

func (e err) Error() string { return string(e) }

// errGivenUp is a job claimed past its attempts.
const errGivenUp err = "none of its attempts came to an end"

// errNotTheFile is a stored file somebody changed.
const errNotTheFile err = "the stored file is not the one that was approved"
