// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"net/http"
	"testing"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
)

func TestTooManyChannelSwitchesIsTheRequestsFault(t *testing.T) {
	code, msg := FromErrorToStatus(entity.ErrChannelSwitches)
	if code != http.StatusUnprocessableEntity || msg != entity.ErrChannelSwitches.Error() {
		t.Errorf("answered %d %q", code, msg)
	}
}
