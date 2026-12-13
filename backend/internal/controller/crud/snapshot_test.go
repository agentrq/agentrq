// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"testing"

	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/mustafaturan/monoflake"
)

// A Pano doc is its row: the markdown, files and comments stay out.
func TestPanoDocEntity(t *testing.T) {
	d := FromPanoDocModelToPanoDocEntity(model.PanoDoc{ID: 7, UserID: 1, Title: "doc", Markdown: "# body", CreatedByWorkspaceID: 5, Version: 3})
	if d.ID != 7 || d.Title != "doc" || d.CreatedByWorkspaceID != 5 || d.Version != 3 || d.Markdown != "" || d.Files != nil || d.Comments != nil {
		t.Errorf("PanoDocEntity = %+v", d)
	}
}

func TestSessionEntity(t *testing.T) {
	s := FromSessionModelToSessionViewEntity(model.Session{ID: 10, MachineID: 4, Agent: "claude", Status: "running"})
	if s.ID != monoflake.ID(10).String() || s.MachineID != monoflake.ID(4).String() || s.Agent != "claude" || s.Status != "running" {
		t.Errorf("SessionEntity = %+v", s)
	}
}
