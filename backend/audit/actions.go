// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package audit

// What changes how the system behaves, whoever changes it and however it
// comes in; never the work inside it (docs/agents/audit.md). Named
// resource.verb.

// Tasks.
const (
	TaskAllowAllUpdate Action = "task.allow_all_update"
	TaskDelete         Action = "task.delete"
)

// Skills.
const (
	SkillEnabledUpdate Action = "skill.enabled_update"
	SkillDelete        Action = "skill.delete"
	SkillFileSave      Action = "skill.file_save"
	SkillFileDelete    Action = "skill.file_delete"
	SkillImport        Action = "skill.import"
)

// Pano docs and workspace memory.
const (
	PanoDelete   Action = "pano.delete"
	PanoExpire   Action = "pano.expire"
	MemorySave   Action = "memory.save"
	MemoryDelete Action = "memory.delete"
)

// Workspaces and their settings.
const (
	WorkspaceCreate           Action = "workspace.create"
	WorkspaceUpdate           Action = "workspace.update"
	WorkspaceSupervisorCreate Action = "workspace.supervisor_create"
	// WorkspaceAutoAllowedToolsUpdate changes the tools its agents run
	// without asking.
	WorkspaceAutoAllowedToolsUpdate Action = "workspace.auto_allowed_tools_update"
	SlackChannelUpdate              Action = "slack.channel_update"
	SlackDisconnect                 Action = "slack.disconnect"
	SlackConnect                    Action = "slack.connect"
	GitSyncSave                     Action = "git_sync.save"
	GitSyncDelete                   Action = "git_sync.delete"
)

// Events, triggers and workflows.
const (
	EventCreate        Action = "event.create"
	EventUpdate        Action = "event.update"
	EventDelete        Action = "event.delete"
	EventTriggerCreate Action = "event.trigger_create"
	EventTriggerUpdate Action = "event.trigger_update"
	EventTriggerDelete Action = "event.trigger_delete"
	WorkflowCreate     Action = "workflow.create"
	WorkflowUpdate     Action = "workflow.update"
	WorkflowDelete     Action = "workflow.delete"
	WorkflowReplace    Action = "workflow.replace"
	WorkflowStepCreate Action = "workflow.step_create"
	WorkflowStepDelete Action = "workflow.step_delete"
)

// The Chrome extension and the sites it shares.
const (
	BrowserTicketIssue  Action = "browser.ticket_issue"
	SiteToolAlwaysAllow Action = "site_tool.always_allow"
)

// Hooks.
const (
	HookCreate             Action = "hook.create"
	HookUpgrade            Action = "hook.upgrade"
	HookDelete             Action = "hook.delete"
	HookRegistrationUpdate Action = "hook.registration_update"
	HookDeliverySweep      Action = "hook.delivery_sweep"
)

// Account, notifications and the server's own housekeeping.
const (
	AccountSettingsUpdate Action = "account.settings_update"
	PushSubscribe         Action = "push.subscribe"
	PushUnsubscribe       Action = "push.unsubscribe"
	AttachmentSweep       Action = "attachment.sweep"
	ClusterAccountRelease Action = "cluster.account_release"
)
