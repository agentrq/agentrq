// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package closedaccounts

type err string

func (e err) Error() string { return string(e) }

const (
	// errSlow is a read that did not answer in readWait.
	errSlow       err = "no answer in time"
	errPanicked   err = "the add-on panicked"
	errStopped    err = "the server is stopping"
	errIncomplete err = "ClosedAccounts needs List, Message and Pages"
)
