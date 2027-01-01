// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package avatar

type err string

func (e err) Error() string { return string(e) }

const (
	// ErrRedirectNotHTTPS is a picture link that leads away from https.
	ErrRedirectNotHTTPS err = "picture link redirects to an address that is not https"
	// ErrTooManyRedirects is a picture link that does not end.
	ErrTooManyRedirects err = "picture link redirects too many times"
)
