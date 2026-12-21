// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"strings"
	"testing"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/service/storage"
)

// A teammate's picture saved at a bucket that is private now is shown from
// the server, wherever a team names a person.
func TestTeamPicturesSavedAtTheBucketMove(t *testing.T) {
	storage.MoveStoredLinks(storage.LinkMove{From: "https://s3/b", To: "https://app/storage"})
	defer storage.MoveStoredLinks()
	const old, moved = "https://s3/b/avatars/u-1/a.png", "https://app/storage/avatars/u-1/a.png"

	if body := string(FromTeamMembersEntityToHTTPResponse(entity.TeamMembers{Members: []entity.TeamMember{{Picture: old}}})); !strings.Contains(body, moved) {
		t.Errorf("members: %s", body)
	}
	if got := fromTeamOwner(1, "n", old); got.Picture != moved {
		t.Errorf("owner: %q", got.Picture)
	}
	if got := fromTeamPanoDocEntity(entity.TeamPanoDoc{OwnerPicture: old}); got.OwnerPicture != moved {
		t.Errorf("pano doc owner: %q", got.OwnerPicture)
	}
	if got := fromTeammateMemoryEntity(entity.TeammateMemory{Picture: old}); got.Picture != moved {
		t.Errorf("teammate memory: %q", got.Picture)
	}
}
