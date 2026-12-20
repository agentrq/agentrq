// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package teamapi

import (
	"errors"
	"fmt"
	"testing"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/addons/teams/teamentity"
)

// teamErrors are the errors the team controllers answer with, and the
// status and body the server answered each with when the team routes were
// its own. That the server answers its own errors the same way is the
// server's to test.
var teamErrors = []struct {
	name   string
	err    error
	status int
	body   string
}{
	{"a refusal", &addon.Refusal{Status: 422, Message: "choose GitHub or GitLab"}, 422,
		`{"error":{"message":"choose GitHub or GitLab","code":422}}`},
	{"a wrapped refusal past 500", fmt.Errorf("import: %w", &addon.Refusal{Status: 502, Message: "GitHub is down"}), 502,
		`{"error":{"message":"GitHub is down","code":502}}`},
	{"a replaced version", &teamentity.TeamVersionError{Version: 7}, 409,
		`{"error":{"message":"someone changed this team: reload it and try again","code":409},"conflict":true,"version":7}`},
	{"not found", addon.ErrNotFound, 404, `{"error":{"message":"not found","code":404}}`},
	{"a wrapped not found", fmt.Errorf("team: %w", addon.ErrNotFound), 404, `{"error":{"message":"not found","code":404}}`},
	{"an invalid value", &teamentity.TeamError{Kind: teamentity.TeamInvalid, Message: "name the team"}, 422,
		`{"error":{"message":"name the team","code":422}}`},
	{"a forbidden change", &teamentity.TeamError{Kind: teamentity.TeamForbidden, Message: "invitations are turned off on this server"}, 403,
		`{"error":{"message":"invitations are turned off on this server","code":403}}`},
	{"a conflict", &teamentity.TeamError{Kind: teamentity.TeamConflict, Message: "already invited"}, 409,
		`{"error":{"message":"already invited","code":409}}`},
	{"the most teams", &teamentity.TeamError{Kind: teamentity.TeamConflict, Message: "you are in 5 teams", Reason: teamentity.TeamLimitReason}, 409,
		`{"error":{"message":"you are in 5 teams","code":409,"reason":"teamLimit"}}`},
	{"a gone invitation", &teamentity.TeamError{Kind: teamentity.TeamGone, Message: "this invitation expired"}, 410,
		`{"error":{"message":"this invitation expired","code":410}}`},
	{"a cap", &teamentity.TeamError{Kind: teamentity.TeamThrottled, Message: "too many invitations today"}, 429,
		`{"error":{"message":"too many invitations today","code":429}}`},
	{"a row's version conflict", addon.ErrVersionConflict, 500, `{"error":{"message":"internal server error","code":500}}`},
	{"anything else", errors.New("database unavailable"), 500, `{"error":{"message":"internal server error","code":500}}`},
}

// The team routes answer each error as the server answered it when they
// were its own.
func TestTeamErrorsAreAnsweredAsTheServerAnswered(t *testing.T) {
	for _, tc := range teamErrors {
		b, status := teamErrorBody(tc.err)
		if status != tc.status || string(b) != tc.body {
			t.Errorf("%s: %d %s, want %d %s", tc.name, status, b, tc.status, tc.body)
		}
	}
}
