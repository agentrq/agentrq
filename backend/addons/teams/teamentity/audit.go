// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package teamentity

import "github.com/agentrq/agentrq/backend/audit"

// The audit trail's actions of Teams, under the names the server's own team
// code wrote, so a trail reads the same across the move. Teams writes them
// through the audit package's helpers, as core writes its own.
const (
	// Access granted to or taken from people.
	AuditTeamCreate            audit.Action = "team.create"
	AuditTeamDelete            audit.Action = "team.delete"
	AuditTeamMemberRemove      audit.Action = "team.member_remove"
	AuditTeamLeave             audit.Action = "team.leave"
	AuditTeamInvitationCreate  audit.Action = "team.invitation_create"
	AuditTeamInvitationRevoke  audit.Action = "team.invitation_revoke"
	AuditTeamInvitationAccept  audit.Action = "team.invitation_accept"
	AuditTeamInvitationDecline audit.Action = "team.invitation_decline"
	AuditWorkspaceShare        audit.Action = "workspace.share"
	AuditWorkspaceUnshare      audit.Action = "workspace.unshare"
	AuditPanoShare             audit.Action = "pano.share"
	AuditPanoUnshare           audit.Action = "pano.unshare"

	// Content: a teammate's memory, and team skills.
	AuditTeammateMemoryUpdate  audit.Action = "teammate_memory.update"
	AuditSkillGiveToTeam       audit.Action = "skill.give_to_team"
	AuditTeamSkillFileSave     audit.Action = "team_skill.file_save"
	AuditTeamSkillFileDelete   audit.Action = "team_skill.file_delete"
	AuditTeamSkillDelete       audit.Action = "team_skill.delete"
	AuditTeamSkillImport       audit.Action = "team_skill.import"
	AuditWorkspaceTeamSkillSet audit.Action = "workspace_team_skill.update"

	// Settings.
	AuditTeamGitSyncSave     audit.Action = "team_git_sync.save"
	AuditTeamGitSyncDelete   audit.Action = "team_git_sync.delete"
	AuditTeamWorkspaceUpdate audit.Action = "team_workspace.update"
	AuditTeamRename          audit.Action = "team.rename"

	// Housekeeping: invitations past their expiry, counted hourly.
	AuditInvitationExpire audit.Action = "team.invitation_expire"
)
