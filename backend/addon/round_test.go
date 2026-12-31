// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package addon

import (
	"context"
	"testing"

	"github.com/agentrq/agentrq/backend/internal/data/writepass"
)

type noRounds struct{}

func (noRounds) Begin(context.Context) (func(), bool) { return nil, false }

func TestRound(t *testing.T) {
	end, ok := Round(t.Context())
	if !ok {
		t.Fatal("no round outside a server")
	}
	end()
	if _, ok := Round(writepass.WithRounds(t.Context(), noRounds{})); ok {
		t.Error("the server's word was not asked")
	}
}
