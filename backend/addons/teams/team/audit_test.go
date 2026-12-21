// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package team

import (
	"testing"

	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/addons/teams/teamentity"
	"github.com/agentrq/agentrq/backend/addons/teams/teammodel"
	"github.com/agentrq/agentrq/backend/audit"
)

func TestAudit_TeamRenameAndTexts(t *testing.T) {
	each(t, func(f *fixture) {
		carolID := monoflake.ID(carol).String()
		f.ctx = auditCtx(audit.ActorUser, audit.RequestSourceAPI, carolID)
		f.db.Create(&workspaceRow{ID: 700, UserID: alice, Name: "api"})
		must(f.c.ShareWorkspace(f.ctx, f.ch(alice), 700, teamentity.SharedParts{Tasks: true, TeamMission: true}))
		var tw teammodel.TeamWorkspace
		f.db.Where("team_id = ?", f.team).First(&tw)
		l := auditCapture(t)

		if _, err := f.c.RenameTeam(f.ctx, f.ch(carol), "platform"); err != nil {
			t.Fatal(err)
		}
		l.only(t, teamentity.AuditTeamRename, auditBy(audit.ActorUser, audit.RequestSourceAPI, carolID, map[string]any{
			"team_id": monoflake.ID(f.team).String(), "name": nil,
		}))

		if _, err := f.c.SetTeamWorkspaceTexts(f.ctx, f.ch(carol), teamentity.SetTeamWorkspaceTexts{TeamWorkspaceID: tw.ID, Mission: "Ship."}); err != nil {
			t.Fatal(err)
		}
		l.only(t, teamentity.AuditTeamWorkspaceUpdate, auditBy(audit.ActorUser, audit.RequestSourceAPI, carolID, map[string]any{
			"team_id": monoflake.ID(f.team).String(), "team_workspace_id": monoflake.ID(tw.ID).String(), "mission": nil,
		}))
	})
}

// An answer to an invitation names the team, whichever way it was answered.
func TestAudit_InvitationAnswersNameTheTeam(t *testing.T) {
	each(t, func(f *fixture) {
		daveID := monoflake.ID(dave).String()
		team := monoflake.ID(f.team).String()

		byLink := must(f.c.CreateInvitation(f.ctx, f.ch(alice), "dave@example.com"))
		l := auditCapture(t)
		f.ctx = auditCtx(audit.ActorUser, audit.RequestSourceAPI, daveID)
		if _, err := f.c.AcceptInvitation(f.ctx, dave, token(byLink.Link)); err != nil {
			t.Fatal(err)
		}
		l.only(t, teamentity.AuditTeamInvitationAccept, auditBy(audit.ActorUser, audit.RequestSourceAPI, daveID, map[string]any{
			"team_id": team, "invitation_id": monoflake.ID(byLink.Invitation.ID).String(),
		}))

		if err := f.c.LeaveTeam(f.ctx, f.ch(dave)); err != nil {
			t.Fatal(err)
		}
		declined := must(f.c.CreateInvitation(f.ctx, f.ch(alice), "dave@example.com"))
		l.buf.Reset()
		if err := f.c.DeclineInvitation(f.ctx, dave, declined.Invitation.ID); err != nil {
			t.Fatal(err)
		}
		l.only(t, teamentity.AuditTeamInvitationDecline, auditBy(audit.ActorUser, audit.RequestSourceAPI, daveID, map[string]any{
			"team_id": team, "invitation_id": monoflake.ID(declined.Invitation.ID).String(),
		}))

		byID := must(f.c.CreateInvitation(f.ctx, f.ch(alice), "dave@example.com"))
		l.buf.Reset()
		if _, err := f.c.AcceptInvitationByID(f.ctx, dave, byID.Invitation.ID); err != nil {
			t.Fatal(err)
		}
		l.only(t, teamentity.AuditTeamInvitationAccept, auditBy(audit.ActorUser, audit.RequestSourceAPI, daveID, map[string]any{
			"team_id": team, "invitation_id": monoflake.ID(byID.Invitation.ID).String(),
		}))
	})
}
