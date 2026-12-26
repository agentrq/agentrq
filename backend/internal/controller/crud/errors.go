// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

type err string

func (e err) Error() string { return string(e) }

// errStorageTooSlow is why an id reset that skips files left one untried.
const errStorageTooSlow err = "not tried: the storage took too long on the files before it"
