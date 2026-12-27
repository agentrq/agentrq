// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"database/sql"
	"database/sql/driver"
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

// A database that cannot be reached is an outage, named so that a page can
// tell; any other error of its own stays a plain failure.
func TestADatabaseThatIsAwayIsAnOutage(t *testing.T) {
	for _, tc := range []struct {
		err  error
		want string
	}{
		{fmt.Errorf("read: %w", driver.ErrBadConn), `{"error":{"message":"The server could not reach its database. Try again in a moment.","code":503,"reason":"databaseAway"}}`},
		{fmt.Errorf("read: %w", sql.ErrTxDone), `{"error":{"message":"internal server error","code":500}}`},
		{&entity.LaunchError{Kind: entity.ErrLaunchUnavailable, Message: "no machines"}, `{"error":{"message":"no machines","code":503}}`},
	} {
		if got, _ := FromErrorToHTTPResponse(tc.err); string(got) != tc.want {
			t.Errorf("%v: %s", tc.err, got)
		}
	}
}
