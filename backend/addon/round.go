// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package addon

import (
	"context"

	"github.com/agentrq/agentrq/backend/internal/repository/rounds"
)

// Round begins a round of an add-on's background work: one look of a timer,
// one item of a queue. ctx is the one Start got, or made from it. In
// maintenance mode it waits until that is over, so a job pauses before it
// reads what it will write; ok is false once ctx or the server ends first.
// Call end when the round is done: maintenance waits for it to begin.
//
// Never begin a round within a round. A write outside any round is no harm to
// the database: it waits too, there.
func Round(ctx context.Context) (end func(), ok bool) { return rounds.Begin(ctx) }
