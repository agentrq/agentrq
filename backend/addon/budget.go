// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package addon

import (
	"context"
	"time"

	"github.com/agentrq/agentrq/backend/internal/repository/budget"
)

// Budget is ctx with a planned limit of d, for a read that answers with what
// it has once its time is up, such as a count for a preview. A query that is
// stopped by it is logged as a warning, where any other that times out is an
// error and reported as a fault. Don't use it where running out of time is a
// failure: nobody would hear of it.
func Budget(ctx context.Context, d time.Duration) (context.Context, context.CancelFunc) {
	return budget.With(ctx, d)
}
