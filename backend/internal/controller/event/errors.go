// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package event

type err string

func (e err) Error() string { return string(e) }

// ErrUnknown is a publish whose tasks may be stored or not: the database
// answered neither the commit nor the looks for them. Published again, it
// could have every task twice.
const ErrUnknown err = "event: whether its tasks are stored is not known"
