// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package clustermembers

type err string

func (e err) Error() string { return string(e) }

// ErrSilent is a heartbeat not sent, as the node number lease is lapsed.
const ErrSilent err = "cluster: no heartbeat while the node number lease is lapsed"
