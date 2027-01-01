// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"context"
	"testing"

	"github.com/agentrq/agentrq/backend/internal/data/attribution"
)

// Every case in Action.String() exists to give a raw stored value a name in
// a log line; a case silently missing an entry falls through to "unknown"
// and reads as if nothing happened. This walks every named Action, plus one
// value nothing claims, so a mismatch there is caught rather than only
// showing up later in a log nobody was watching for it.
func TestActionString(t *testing.T) {
	cases := []struct {
		action Action
		want   string
	}{
		{ActionUserCreate, "user_create"},
		{ActionUserUpdate, "user_update"},
		{ActionUserDelete, "user_delete"},
		{ActionWorkspaceCreate, "workspace_create"},
		{ActionWorkspaceUpdate, "workspace_update"},
		{ActionWorkspaceDelete, "workspace_delete"},
		{ActionTaskCreate, "task_create"},
		{ActionTaskUpdate, "task_update"},
		{ActionTaskDelete, "task_delete"},
		{ActionMessageCreate, "message_create"},
		{ActionMessageUpdate, "message_update"},
		{ActionMessageDelete, "message_delete"},
		{ActionTaskComplete, "task_complete"},
		{ActionTaskApproveManual, "task_approve_manual"},
		{ActionTaskFromScheduled, "task_from_scheduled"},
		{ActionMCPToolCall, "mcp_tool_call"},
		{ActionMCPPermissionManual, "mcp_permission_manual"},
		{ActionMCPPermissionAuto, "mcp_permission_auto"},
		{ActionTaskAllowAllCommandsToggle, "task_allow_all_commands_toggle"},
		{ActionAgentModelSelect, "agent_model_select"},
		{ActionEventPublished, "event_published"},
		{ActionLocalAITitleGenerate, "local_ai_title_generate"},
		{ActionLocalAIRecordingEnd, "local_ai_recording_end"},
		{ActionUIShortcutUse, "ui_shortcut_use"},
		{ActionUISearch, "ui_search"},
		{ActionUISearchOpen, "ui_search_open"},
		{ActionUICopyLink, "ui_copy_link"},
		{ActionUICopyMarkdown, "ui_copy_markdown"},
		{ActionUITrajectoryView, "ui_trajectory_view"},
		{ActionUICopyCode, "ui_copy_code"},
		{ActionUIDictationEnd, "ui_dictation_end"},
		{ActionMachineAdd, "machine_add"},
		{ActionMachineRemove, "machine_remove"},
		{ActionMachineDisable, "machine_disable"},
		{ActionMachineSessionCreate, "machine_session_create"},
		{ActionMachineSessionOpen, "machine_session_open"},
		{ActionMachineSessionClose, "machine_session_close"},
		{ActionMachineTerminalOpen, "machine_terminal_open"},
		{ActionMachineTerminalClose, "machine_terminal_close"},
		{ActionMachineEnable, "machine_enable"},
		{ActionMachineSessionKill, "machine_session_kill"},
		{ActionMachineSessionResume, "machine_session_resume"},
		{ActionMachineSessionRefuse, "machine_session_refuse"},
		{ActionAccountSettingsUpdate, "account_settings_update"},
		{ActionAccountExport, "account_export"},
		{ActionAccountImport, "account_import"},
		{ActionMachineEnrolCodeCreate, "machine_enrol_code_create"},
		{ActionAgentConcurrencySelect, "agent_concurrency_select"},
		{ActionAgentLaunchClaudeCode, "agent_launch_claude_code"},
		{ActionAgentLaunchACPGateway, "agent_launch_acp_gateway"},
		{ActionSkillImport, "skill_import"},
		{ActionSkillView, "skill_view"},
		{ActionSkillSearch, "skill_search"},
		{ActionTaskFork, "task_fork"},
		{ActionSiteShare, "site_share"},
		{ActionSiteUnshare, "site_unshare"},
		{ActionWorkspaceForkCreate, "workspace_fork_create"},
		{ActionWorkspaceForkMerge, "workspace_fork_merge"},
		{ActionWorkspaceMove, "workspace_move"},
		{ActionUISpinUp, "ui_spin_up"},
		{ActionMachineRestart, "machine_restart"},
		{ActionMachineUpdate, "machine_update"},
		{ActionMachineCustomAgentSave, "machine_custom_agent_save"},
		{ActionMachineCustomAgentRemove, "machine_custom_agent_remove"},
		{ActionMachineAcpGatewaySet, "machine_acp_gateway_set"},
		{ActionAddOn, "addon"},
		{ActionMessageSendHeld, "message_send_held"},
		{ActionUISidePanelOpen, "ui_side_panel_open"},
		{ActionUISidePanelLink, "ui_side_panel_link"},
		{ActionOAuthConsentAllow, "oauth_consent_allow"},
		{ActionOAuthConsentDeny, "oauth_consent_deny"},
		{ActionTaskTitleUpdate, "task_title_update"},
		{ActionTaskBlockersUpdate, "task_blockers_update"},
		{ActionSkillEnable, "skill_enable"},
		{ActionSkillDisable, "skill_disable"},
		{ActionUIMessageReact, "ui_message_react"},
		{ActionUIAcpAgentPick, "ui_acp_agent_pick"},
		{ActionPanoCreate, "pano_create"},
		{ActionPanoUpdate, "pano_update"},
		{ActionPanoDelete, "pano_delete"},
		{ActionPanoComment, "pano_comment"},
		{ActionPanoAttach, "pano_attach"},
		{ActionPanoLink, "pano_link"},
		{ActionACPV1Connect, "acp_v1_connect"},
		{ActionACPV1Turn, "acp_v1_turn"},
		{ActionAgentLaunchACPNativeV1, "agent_launch_acp_native_v1"},
		{ActionAgentLaunchACPNativeV2, "agent_launch_acp_native_v2"},
		{ActionAgentEffortSelect, "agent_effort_select"},
		{ActionACPV1Logout, "acp_v1_logout"},
		{ActionWorkspaceResetID, "workspace_reset_id"},
		{ActionUIPlanComment, "ui_plan_comment"},
		{ActionUITaskLinkOpen, "ui_task_link_open"},
		{ActionUIOverviewTaskOpen, "ui_overview_task_open"},
		{ActionOAuthConsentAllowReadOnly, "oauth_consent_allow_read_only"},
		{ActionHookRegister, "hook_register"},
		{ActionHookReceive, "hook_receive"},
		{ActionAccountDelete, "account_delete"},
		{ActionHookReject, "hook_reject"},
		{ActionHookPublish, "hook_publish"},
		{ActionTeamCreate, "team_create"},
		{ActionTeamInvite, "team_invite"},
		{ActionTeamJoin, "team_join"},
		{ActionTeamInviteEmailSent, "team_invite_email_sent"},
		{ActionTeamInviteEmailFailed, "team_invite_email_failed"},
		{ActionTeamInviteRevoke, "team_invite_revoke"},
		{ActionTeamInviteDecline, "team_invite_decline"},
		{ActionTeamInviteExpire, "team_invite_expire"},
		{ActionUserSignIn, "user_signin"},
		{ActionUserSignOut, "user_signout"},
		{ActionPresetCreate, "preset_create"},
		{ActionPresetDelete, "preset_delete"},
		{ActionUIPresetInsert, "ui_preset_insert"},
		{ActionUIAutoscrollPause, "ui_autoscroll_pause"},
		{ActionUISelectionQuote, "ui_selection_quote"},
		{ActionUISelectionCopy, "ui_selection_copy"},
		{ActionUISessionRestart, "ui_session_restart"},
		{ActionUIToolActivityInspect, "ui_tool_activity_inspect"},
		{ActionUIToolActivityVisibility, "ui_tool_activity_visibility"},
		{ActionTeamWorkspaceTextsSave, "team_workspace_texts_save"},
		{ActionGitSyncSave, "git_sync_save"},
		{ActionGitSyncPush, "git_sync_push"},
		{ActionTeamGitSyncSave, "team_git_sync_save"},
		{ActionTeamGitSyncPush, "team_git_sync_push"},
		{ActionACPV1SessionRestore, "acp_v1_session_restore"},
		{ActionACPV1SessionRestoreFail, "acp_v1_session_restore_fail"},
		{ActionACPV1SessionRestart, "acp_v1_session_restart"},
		{ActionACPV1TurnStreamed, "acp_v1_turn_streamed"},
		{ActionSessionAsking, "session_asking"},
		{ActionUIIssueReport, "ui_issue_report"},
		{ActionA2UIReply, "a2ui_reply"},
		{ActionA2UIAction, "a2ui_action"},
		{ActionA2UIElicit, "a2ui_elicit"},
		{ActionA2UIUpdate, "a2ui_update"},
		{ActionA2UISlack, "a2ui_slack"},
		{ActionA2UIResource, "a2ui_resource"},
		{ActionA2UIChart, "a2ui_chart"},
		{ActionA2UIProgress, "a2ui_progress"},
		{ActionPresetUpdate, "preset_update"},
		{ActionWorkspaceShare, "workspace_share"},
		{ActionTeamTaskClone, "team_task_clone"},
		{ActionTeamMemorySave, "team_memory_save"},
		{ActionTeamSkillAdd, "team_skill_add"},
		{ActionTeammateMemoryInclude, "teammate_memory_include"},
		{ActionTeammateMemoryExclude, "teammate_memory_exclude"},
		{ActionTeammateMemoryView, "teammate_memory_view"},
		{ActionPanoShare, "pano_share"},
		{ActionTaskRejectManual, "task_reject_manual"},
		{ActionTeamSkillCreate, "team_skill_create"},
		{ActionTeamSkillDelete, "team_skill_delete"},
		{ActionTeamSkillGive, "team_skill_give"},
		{ActionTeamSkillOptIn, "team_skill_opt_in"},
		{ActionTeamSkillOptOut, "team_skill_opt_out"},
		{ActionMachineSessionLimitSet, "machine_session_limit_set"},
		{Action(9999), "unknown"},
	}

	seen := map[Action]bool{}
	for _, tc := range cases {
		if got := tc.action.String(); got != tc.want {
			t.Errorf("Action(%d).String() = %q, want %q", tc.action, got, tc.want)
		}
		if tc.want != "unknown" {
			if seen[tc.action] {
				t.Errorf("Action(%d) listed twice", tc.action)
			}
			seen[tc.action] = true
		}
	}
}

func TestTaskAgentContext(t *testing.T) {
	//nolint:staticcheck // a nil context is what GetTaskAgent guards against
	if got := GetTaskAgent(nil); got != (TaskAgent{}) {
		t.Errorf("GetTaskAgent(nil) = %+v, want zero", got)
	}
	if got := GetTaskAgent(context.Background()); got != (TaskAgent{}) {
		t.Errorf("GetTaskAgent(empty) = %+v, want zero", got)
	}
	want := TaskAgent{Name: "claude-code", Model: "Opus"}
	if got := GetTaskAgent(WithTaskAgent(context.Background(), want)); got != want {
		t.Errorf("GetTaskAgent = %+v, want %+v", got, want)
	}
}

func TestAgentWorkspaceContext(t *testing.T) {
	//nolint:staticcheck // a nil context is what GetAgentWorkspace guards against
	if got := GetAgentWorkspace(nil); got != 0 {
		t.Errorf("GetAgentWorkspace(nil) = %d, want 0", got)
	}
	if got := GetAgentWorkspace(context.Background()); got != 0 {
		t.Errorf("GetAgentWorkspace(empty) = %d, want 0", got)
	}
	if got := GetAgentWorkspace(WithAgentWorkspace(context.Background(), 42)); got != 42 {
		t.Errorf("GetAgentWorkspace = %d, want 42", got)
	}
}

// The repository reads who made a request through attribution, so what these
// helpers attach must reach it there, and the last agent attached wins there
// too, its ids with it, as it does for GetTaskAgent.
func TestAgentContextReachesAttribution(t *testing.T) {
	agent := TaskAgent{Name: "claude-code", Model: "Opus", Effort: "high", ID: 7, ModelID: 8, EffortID: 9}
	ctx := WithAgentWorkspace(WithTaskAgent(context.Background(), agent), 42)
	if got := attribution.AgentOf(ctx); got != (attribution.Agent{ID: 7, ModelID: 8, EffortID: 9}) {
		t.Errorf("attribution.AgentOf = %+v, want the agent's ids", got)
	}
	if got := attribution.Workspace(ctx); got != 42 {
		t.Errorf("attribution.Workspace = %d, want 42", got)
	}
	if got := attribution.AgentOf(WithTaskAgent(ctx, TaskAgent{Name: "unregistered"})); got != (attribution.Agent{}) {
		t.Errorf("after an unregistered agent, attribution.AgentOf = %+v, want zero", got)
	}
}

func TestAccountSettingsError_IsItsMessage(t *testing.T) {
	err := error(&AccountSettingsError{Message: `timeFormat "13h" is not one of "browser", "12h" or "24h"`})
	if err.Error() != `timeFormat "13h" is not one of "browser", "12h" or "24h"` {
		t.Errorf("Error() = %q, want the message", err.Error())
	}
}

func TestAccountExportThrottledSaysTheCap(t *testing.T) {
	if got := (&AccountExportThrottled{Limit: 1}).Error(); got != "Your data can be exported once a day" {
		t.Errorf("a cap of 1 says %q", got)
	}
	if got := (&AccountExportThrottled{Kind: "team", Limit: 10}).Error(); got != "This can be exported 10 times a day" {
		t.Errorf("a cap of a team's says %q", got)
	}
	if got := (&AccountExportThrottled{Limit: 3}).Error(); got != "Your data can be exported 3 times a day" {
		t.Errorf("a cap of 3 says %q", got)
	}
}

// Only an explicit readOnlyHint: true spares a site tool the human's approval.
func TestSiteToolReadOnly(t *testing.T) {
	f, tr := false, true
	cases := []struct {
		name string
		ann  *SiteToolAnnotations
		want bool
	}{
		{"nil annotations", nil, false},
		{"no hint", &SiteToolAnnotations{}, false},
		{"false", &SiteToolAnnotations{ReadOnlyHint: &f}, false},
		{"true", &SiteToolAnnotations{ReadOnlyHint: &tr}, true},
	}
	for _, c := range cases {
		if got := (SiteTool{Annotations: c.ann}).ReadOnly(); got != c.want {
			t.Errorf("%s: ReadOnly() = %v, want %v", c.name, got, c.want)
		}
	}
}

func TestAccountDeletionErrorSaysItsMessage(t *testing.T) {
	if got := (&AccountDeletionError{Message: "type it"}).Error(); got != "type it" {
		t.Errorf("says %q", got)
	}
}

// Only a request the account-wide server marked is its own.
func TestByAccountServer(t *testing.T) {
	if ByAccountServer(context.Background()) {
		t.Error("an unmarked request counts as the account-wide server's")
	}
	if !ByAccountServer(WithCallingSupervisor(WithAccountServer(context.Background()), 42)) {
		t.Error("a marked request does not count as the account-wide server's")
	}
}
