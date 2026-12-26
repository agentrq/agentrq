// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package dbconn

import "testing"

// Without QueryFields a column a newer release adds fails reads on Postgres.
func TestGormConfig(t *testing.T) {
	c := GormConfig()
	if !c.QueryFields || !c.TranslateError || c.Logger != Logger {
		t.Errorf("config = %+v", c)
	}
}
