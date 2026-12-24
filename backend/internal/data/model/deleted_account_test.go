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
	if got := DeletedEmail(id); got != "0nPxZG165jR@deleted" {
		t.Errorf("DeletedEmail = %q", got)
	}
}
