// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package teamapi

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/addons/teams/teamentity"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	mapper "github.com/agentrq/agentrq/backend/internal/mapper/api"
)

// teamErrors are the errors the team controllers answer with, and the
// status and body the server answered each with when the team routes were
// its own.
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
	{"the server's not found", entity.ErrNotFound, 404, `{"error":{"message":"not found","code":404}}`},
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

// Every error but a replaced version, which the team routes alone answer,
// is answered as the server answers it today: a refusal with its message,
// and anything else as the server's own errors are.
func TestTeamErrorsMatchTheServersRendering(t *testing.T) {
	for _, tc := range teamErrors {
		var ve *teamentity.TeamVersionError
		if errors.As(tc.err, &ve) {
			continue
		}
		var want []byte
		var status int
		var rf *addon.Refusal
		if errors.As(tc.err, &rf) {
			want, status = mapper.FromMessageToHTTPResponse(rf.Message, rf.Status), rf.Status
		} else {
			want, status = mapper.FromErrorToHTTPResponse(tc.err)
		}
		if got, gotStatus := teamErrorBody(tc.err); gotStatus != status || string(got) != string(want) {
			t.Errorf("%s: %d %s, the server's %d %s", tc.name, gotStatus, got, status, want)
		}
	}
}

// A team workspace's git sync is answered byte for byte as the server
// answers a workspace's.
func TestTeamGitSyncMatchesTheServersRendering(t *testing.T) {
	at := time.Date(2026, 12, 2, 8, 0, 0, 0, time.UTC)
	for _, s := range []teamentity.TeamGitSync{
		{},
		{Repositories: []addon.GitRepository{}},
		{Version: 4, Enabled: true, Provider: "gitlab", Repo: "g/p", Branch: "b", LastSyncedAt: &at, LastCommit: "c1", LastURL: "https://x/c1", LastError: "no",
			Repositories: []addon.GitRepository{{Provider: "github", Repo: "o/r"}, {Provider: "gitlab", Repo: "g/sub/p"}}},
	} {
		core := &entity.GitSyncResponse{Version: s.Version, Enabled: s.Enabled, Provider: s.Provider, Repo: s.Repo, Branch: s.Branch,
			LastSyncedAt: s.LastSyncedAt, LastCommit: s.LastCommit, LastURL: s.LastURL, LastError: s.LastError}
		for _, r := range s.Repositories {
			core.Repositories = append(core.Repositories, entity.GitRepository(r))
		}
		if got, want := string(FromTeamGitSyncEntityToHTTPResponse(&s)), string(mapper.FromGitSyncResponseEntityToHTTPResponse(core)); got != want {
			t.Errorf("got  %s\nwant %s", got, want)
		}
	}
}
