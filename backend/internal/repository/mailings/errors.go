// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mailings

type err string

func (e err) Error() string { return string(e) }

const (
	// ErrNotFound is for no such mailing, draft or account.
	ErrNotFound err = "mailing: not found"
	// ErrStarted is for a draft started already.
	ErrStarted err = "mailing: started already"
	// ErrNobody is for a mailing with no account to go to.
	ErrNobody err = "mailing: there is no account to send to"
	// ErrNotReady is for news while the add-on's part in it lacks something.
	ErrNotReady err = "mailing: news lacks something"
)
