// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package teamentity

// The team telemetry actions, by the names they are counted under: the
// names of the server's own team actions they were before, one to one.
const (
	CountTeamCreate             = "team_create"
	CountTeamInvite             = "team_invite"
	CountTeamJoin               = "team_join"
	CountWorkspaceShare         = "workspace_share"
	CountTeamTaskClone          = "team_task_clone"
	CountTeamMemorySave         = "team_memory_save"
	CountTeamSkillAdd           = "team_skill_add"
	CountTeammateMemoryInclude  = "teammate_memory_include"
	CountTeammateMemoryExclude  = "teammate_memory_exclude"
	CountPanoShare              = "pano_share"
	CountTeammateMemoryView     = "teammate_memory_view"
	CountTeamSkillCreate        = "team_skill_create"
	CountTeamSkillDelete        = "team_skill_delete"
	CountTeamSkillGive          = "team_skill_give"
	CountTeamSkillOptIn         = "team_skill_opt_in"
	CountTeamSkillOptOut        = "team_skill_opt_out"
	CountTeamInviteEmailSent    = "team_invite_email_sent"
	CountTeamInviteEmailFailed  = "team_invite_email_failed"
	CountTeamInviteRevoke       = "team_invite_revoke"
	CountTeamInviteDecline      = "team_invite_decline"
	CountTeamInviteExpire       = "team_invite_expire"
	CountTeamWorkspaceTextsSave = "team_workspace_texts_save"
	CountTeamGitSyncSave        = "team_git_sync_save"
	CountTeamGitSyncPush        = "team_git_sync_push"
)

// Telemetry is every team telemetry action.
var Telemetry = []string{
	CountTeamCreate,
	CountTeamInvite,
	CountTeamJoin,
	CountWorkspaceShare,
	CountTeamTaskClone,
	CountTeamMemorySave,
	CountTeamSkillAdd,
	CountTeammateMemoryInclude,
	CountTeammateMemoryExclude,
	CountPanoShare,
	CountTeammateMemoryView,
	CountTeamSkillCreate,
	CountTeamSkillDelete,
	CountTeamSkillGive,
	CountTeamSkillOptIn,
	CountTeamSkillOptOut,
	CountTeamInviteEmailSent,
	CountTeamInviteEmailFailed,
	CountTeamInviteRevoke,
	CountTeamInviteDecline,
	CountTeamInviteExpire,
	CountTeamWorkspaceTextsSave,
	CountTeamGitSyncSave,
	CountTeamGitSyncPush,
}
