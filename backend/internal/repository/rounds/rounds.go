// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Package rounds hands the add-ons' public package the rounds of a job's work.
// It is apart from repository/maintenance, whose errors import that package.
package rounds

import (
	"context"

	"github.com/agentrq/agentrq/backend/internal/data/writepass"
)

// Begin is writepass.Begin.
func Begin(ctx context.Context) (end func(), ok bool) { return writepass.Begin(ctx) }
