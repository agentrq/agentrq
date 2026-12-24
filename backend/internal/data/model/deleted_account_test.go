// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package model

import (
	"testing"

	"github.com/mustafaturan/monoflake"
)

func TestDeletedEmail(t *testing.T) {
	id := monoflake.IDFromBase62("0nPxZG165jR").Int64()
	if got := DeletedEmail(id, "ada@example.com"); got != "deleted_0nPxZG165jR_ada@example.com" {
		t.Errorf("DeletedEmail = %q", got)
	}
}
