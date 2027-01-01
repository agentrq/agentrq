// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package coremcp

type err string

func (e err) Error() string { return string(e) }

const errPermissionWaits err = "a permission request waits on this task: " + respondAnswersNone
