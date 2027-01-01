// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package maintenance

import "fmt"

// otherRelease is a start refused.
type otherRelease struct{ was, is string }

func (e *otherRelease) Error() string {
	return fmt.Sprintf("the database is in maintenance mode, switched on by release %s, and this is %s, which could change its tables: "+
		"start the same release, or end it first with \"agentrq maintenance off\"", e.was, e.is)
}

// ErrCommand is a command line Command does not know.
const ErrCommand err = "say one of: agentrq maintenance status, agentrq maintenance on [--message TEXT] [--until 2026-01-02T15:04:05Z], agentrq maintenance off"

const errEndedMeanwhile err = "somebody switched maintenance mode off meanwhile"

// err is an error that never changes.
type err string

func (e err) Error() string { return string(e) }
