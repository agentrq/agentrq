// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package audit

// Every write, whoever makes it and however it comes in: the trail does not
// lean on the database to say who changed what. Named resource.verb.

// Tasks.
const (
	TaskRespond         Action = "task.respond"
	TaskStatusUpdate    Action = "task.status_update"
	TaskOrderUpdate     Action = "task.order_update"
	TaskAssigneeUpdate  Action = "task.assignee_update"
	TaskAllowAllUpdate  Action = "task.allow_all_update"
	TaskScheduleUpdate  Action = "task.schedule_update"
	TaskBodyUpdate      Action = "task.body_update"
	TaskTitleUpdate     Action = "task.title_update"
	TaskMove            Action = "task.move"
	TaskFork            Action = "task.fork"
	TaskHandoff         Action = "task.handoff"
	TaskFollowUp        Action = "task.follow_up"
	TaskStop            Action = "task.stop"
	TaskClone           Action = "task.clone"
	TaskScheduledRun    Action = "task.scheduled_run"
	PermissionVerdict   Action = "permission.verdict"
	PermissionRequest   Action = "permission.request"
	ToolCallRecord      Action = "tool_call.record"
	PlanSave            Action = "plan.save"
	PlanDelete          Action = "plan.delete"
	AutoAllowedToolsSet Action = "workspace.auto_allowed_tools_update"
)

// Messages.
const (
	MessageCreate          Action = "message.create"
	MessageEdit            Action = "message.edit"
	MessageMetadataUpdate  Action = "message.metadata_update"
	ElicitationCreate      Action = "elicitation.create"
	ElicitationRespond     Action = "elicitation.respond"
	A2UIAction             Action = "a2ui.action"
	ElicitationExpireClose Action = "elicitation.expire"
)

// Memory.
const (
	MemorySave           Action = "memory.save"
	MemoryDelete         Action = "memory.delete"
	TeammateMemoryUpdate Action = "teammate_memory.update"
)

// Skills.
const (
	SkillEnabledUpdate    Action = "skill.enabled_update"
	SkillDelete           Action = "skill.delete"
	SkillFileSave         Action = "skill.file_save"
	SkillFileDelete       Action = "skill.file_delete"
	SkillImport           Action = "skill.import"
	SkillGiveToTeam       Action = "skill.give_to_team"
	TeamSkillFileSave     Action = "team_skill.file_save"
	TeamSkillFileDelete   Action = "team_skill.file_delete"
	TeamSkillDelete       Action = "team_skill.delete"
	TeamSkillImport       Action = "team_skill.import"
	WorkspaceTeamSkillSet Action = "workspace_team_skill.update"
	LegacySkillsMove      Action = "skill.legacy_move"
)

// Pano docs.
const (
	PanoSave    Action = "pano.save"
	PanoEdit    Action = "pano.edit"
	PanoComment Action = "pano.comment"
	PanoAttach  Action = "pano.attach"
	PanoDelete  Action = "pano.delete"
	PanoExpire  Action = "pano.expire"
)

// Workspaces and their settings.
const (
	WorkspaceCreate           Action = "workspace.create"
	WorkspaceUpdate           Action = "workspace.update"
	WorkspaceFork             Action = "workspace.fork"
	SupervisorWorkspaceCreate Action = "workspace.supervisor_create"
	PresetCreate              Action = "preset.create"
	PresetUpdate              Action = "preset.update"
	PresetDelete              Action = "preset.delete"
	SlackChannelSet           Action = "slack.channel_set"
	SlackChannelRemove        Action = "slack.channel_remove"
	SlackConnect              Action = "slack.connect"
	GitSyncSave               Action = "git_sync.save"
	GitSyncDelete             Action = "git_sync.delete"
	TeamGitSyncSave           Action = "team_git_sync.save"
	TeamGitSyncDelete         Action = "team_git_sync.delete"
	TeamWorkspaceUpdate       Action = "team_workspace.update"
	TeamRename                Action = "team.rename"
)

// Events, triggers and workflows.
const (
	EventCreate        Action = "event.create"
	EventUpdate        Action = "event.update"
	EventDelete        Action = "event.delete"
	EventPublish       Action = "event.publish"
	EventTriggerCreate Action = "event_trigger.create"
	EventTriggerUpdate Action = "event_trigger.update"
	EventTriggerDelete Action = "event_trigger.delete"
	EventTriggerFire   Action = "event_trigger.fire"
	WorkflowCreate     Action = "workflow.create"
	WorkflowUpdate     Action = "workflow.update"
	WorkflowDelete     Action = "workflow.delete"
	WorkflowReplace    Action = "workflow.replace"
	WorkflowStepCreate Action = "workflow_step.create"
	WorkflowStepDelete Action = "workflow_step.delete"
	WorkflowStepRun    Action = "workflow_step.run"
)

// Machines, agents and sessions.
const (
	MachineSettingsUpdate Action = "machine.settings_update"
	AgentLaunch           Action = "agent.launch"
	AgentStop             Action = "agent.stop"
	AgentSignIn           Action = "agent.sign_in"
	AgentModelSet         Action = "agent.model_update"
	AgentModeSet          Action = "agent.mode_update"
	AgentEffortSet        Action = "agent.effort_update"
	SessionKill           Action = "session.kill"
	SessionExpire         Action = "session.expire"
	BrowserTicketIssue    Action = "browser.ticket_issue"
	TerminalTicketIssue   Action = "terminal.ticket_issue"
	SiteToolCall          Action = "site_tool.call"
	SiteToolAllowAlways   Action = "site_tool.allow_always"
)

// Hooks.
const (
	HookCreate             Action = "hook.create"
	HookUpgrade            Action = "hook.upgrade"
	HookDelete             Action = "hook.delete"
	HookRegistrationUpdate Action = "hook.registration_update"
	HookDeliveryReplay     Action = "hook.delivery_replay"
	HookDeliverySweep      Action = "hook.delivery_sweep"
)

// Account, notifications and the server's own housekeeping.
const (
	AccountSettingsUpdate Action = "account.settings_update"
	PushSubscribe         Action = "push.subscribe"
	PushUnsubscribe       Action = "push.unsubscribe"
	AttachmentCleanup     Action = "attachment.cleanup"
	InvitationExpire      Action = "team.invitation_expire"
	ClusterAccountRelease Action = "cluster.account_release"
)
