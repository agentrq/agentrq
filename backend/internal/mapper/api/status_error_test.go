// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"fmt"
	"net/http"
	"testing"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
)

// A refused status change says why, to a person as to an agent.
func TestARefusedStatusChangeSaysWhy(t *testing.T) {
	for _, tc := range []struct {
		err  error
		code int
		msg  string
	}{
		{fmt.Errorf("%w: %s", entity.ErrInvalidTaskStatus, "done"), http.StatusUnprocessableEntity, "invalid task status: done"},
		{entity.ErrTaskScheduled, http.StatusConflict, "cannot update status of a chronic task template; it must remain in 'cron' state"},
	} {
		if code, msg := FromErrorToStatus(tc.err); code != tc.code || msg != tc.msg {
			t.Errorf("%v: %d %q", tc.err, code, msg)
		}
	}
}
