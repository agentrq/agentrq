// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package team

import (
	"testing"

	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/audit"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
)

func TestAudit_TeamRenameAndTexts(t *testing.T) {
	each(t, func(f *fixture) {
		carolID := monoflake.ID(carol).String()
		f.ctx = auditCtx(audit.ActorUser, audit.RequestSourceAPI, carolID)
		f.db.Create(&model.Workspace{ID: 700, UserID: alice, Name: "api"})
		must(f.c.ShareWorkspace(f.ctx, f.ch(alice), 700, entity.SharedParts{Tasks: true, TeamMission: true}))
		var tw model.TeamWorkspace
		f.db.Where("team_id = ?", f.team).First(&tw)
		l := auditCapture(t)

		if _, err := f.c.RenameTeam(f.ctx, f.ch(carol), "platform"); err != nil {
			t.Fatal(err)
		}
		l.only(t, audit.TeamRename, auditBy(audit.ActorUser, audit.RequestSourceAPI, carolID, map[string]any{
			"team_id": monoflake.ID(f.team).String(), "name": nil,
		}))

		if _, err := f.c.SetTeamWorkspaceTexts(f.ctx, f.ch(carol), entity.SetTeamWorkspaceTexts{TeamWorkspaceID: tw.ID, Mission: "Ship."}); err != nil {
			t.Fatal(err)
		}
		l.only(t, audit.TeamWorkspaceUpdate, auditBy(audit.ActorUser, audit.RequestSourceAPI, carolID, map[string]any{
			"team_id": monoflake.ID(f.team).String(), "team_workspace_id": monoflake.ID(tw.ID).String(), "mission": nil,
		}))
	})
}
