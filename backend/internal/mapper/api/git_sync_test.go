// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"testing"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	view "github.com/agentrq/agentrq/backend/internal/data/view/api"
)

func TestFromSaveTeamGitSyncRequestViewToEntity(t *testing.T) {
	got := FromSaveTeamGitSyncRequestViewToEntity(
		entity.TeamChange{UserID: 1, TeamID: 2, Version: 3}, 4,
		view.SaveTeamGitSyncRequest{Version: 9, Provider: "gitlab", Repo: "grp/skills", Branch: "agentrq"},
	)
	want := entity.SaveTeamGitSyncRequest{
		TeamGitSyncRequest: entity.TeamGitSyncRequest{UserID: 1, TeamID: 2, TeamWorkspaceID: 4, Version: 3},
		Provider:           "gitlab", Repo: "grp/skills", Branch: "agentrq",
	}
	if got != want {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}

func TestFromGitSyncResponseEntityToHTTPResponse(t *testing.T) {
	got := string(FromGitSyncResponseEntityToHTTPResponse(&entity.GitSyncResponse{Version: 5, Enabled: true, Provider: "github", Repo: "o/r", Branch: "b"}))
	want := `{"version":5,"enabled":true,"provider":"github","repo":"o/r","branch":"b"}`
	if got != want {
		t.Fatalf("got %s, want %s", got, want)
	}
}
