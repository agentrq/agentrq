// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package model

import "testing"

func TestSlackEventClaimTableName(t *testing.T) {
	if got := (SlackEventClaim{}).TableName(); got != "slack_event_claims" {
		t.Errorf("TableName() = %q", got)
	}
}
