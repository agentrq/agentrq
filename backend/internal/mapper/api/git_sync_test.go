// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"testing"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
)

func TestFromGitSyncResponseEntityToHTTPResponse(t *testing.T) {
	got := string(FromGitSyncResponseEntityToHTTPResponse(&entity.GitSyncResponse{Version: 5, Enabled: true, Provider: "github", Repo: "o/r", Branch: "b"}))
	want := `{"version":5,"enabled":true,"provider":"github","repo":"o/r","branch":"b"}`
	if got != want {
		t.Fatalf("got %s, want %s", got, want)
	}
}
