// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package audit

// What changes how the system behaves, whoever changes it and however it
// comes in; never the work inside it (docs/agents/audit.md). Named
// resource.verb.

// Tasks.
const (
	WorkspaceTaskAllowAllUpdate Action = "workspace.task.allow_all.update"
	WorkspaceTaskDelete         Action = "workspace.task.delete"
	WorkspaceTaskExpire         Action = "workspace.task.expire"
)

// Skills.
const (
	WorkspaceSkillEnabledUpdate Action = "workspace.skill.enabled.update"
	AccountSkillDelete          Action = "account.skill.delete"
	WorkspaceSkillRemove        Action = "workspace.skill.remove"
	AccountSkillFileSave        Action = "account.skill.file.save"
	AccountSkillFileDelete      Action = "account.skill.file.delete"
	AccountSkillImport          Action = "account.skill.import"
)

// Pano docs and workspace memory.
const (
	AccountPanoDelete     Action = "account.pano.delete"
	AccountPanoExpire     Action = "account.pano.expire"
	WorkspaceMemorySave   Action = "workspace.memory.save"
	WorkspaceMemoryDelete Action = "workspace.memory.delete"
	// WorkspaceMemorySweep is the server's own: a memory whose workspace was
	// deleted without it.
	WorkspaceMemorySweep Action = "workspace.memory.sweep"
)

// Workspaces and their settings.
const (
	WorkspaceCreate           Action = "workspace.create"
	WorkspaceUpdate           Action = "workspace.update"
	WorkspaceSupervisorCreate Action = "workspace.supervisor.create"
	// WorkspaceAutoAllowedToolsUpdate changes the tools its agents run
	// without asking.
	WorkspaceAutoAllowedToolsUpdate Action = "workspace.auto_allowed_tools.update"
	WorkspaceSlackChannelUpdate     Action = "workspace.slack.channel.update"
	WorkspaceSlackDisconnect        Action = "workspace.slack.disconnect"
	WorkspaceSlackConnect           Action = "workspace.slack.connect"
	WorkspaceSlackSweep             Action = "workspace.slack.sweep"
	WorkspaceGitSyncSave            Action = "workspace.git_sync.save"
	WorkspaceGitSyncDelete          Action = "workspace.git_sync.delete"
)

// Events, triggers and workflows.
const (
	AccountEventCreate          Action = "account.event.create"
	AccountEventUpdate          Action = "account.event.update"
	AccountEventDelete          Action = "account.event.delete"
	WorkspaceEventTriggerCreate Action = "workspace.event_trigger.create"
	WorkspaceEventTriggerUpdate Action = "workspace.event_trigger.update"
	WorkspaceEventTriggerDelete Action = "workspace.event_trigger.delete"
	AccountWorkflowCreate       Action = "account.workflow.create"
	AccountWorkflowUpdate       Action = "account.workflow.update"
	AccountWorkflowDelete       Action = "account.workflow.delete"
	AccountWorkflowReplace      Action = "account.workflow.replace"
	AccountWorkflowStepCreate   Action = "account.workflow.step.create"
	AccountWorkflowStepDelete   Action = "account.workflow.step.delete"
	AccountWorkflowStepUpdate   Action = "account.workflow.step.update"
)

// The Chrome extension and the sites it shares.
const (
	AccountBrowserTicketIssue    Action = "account.browser.ticket.issue"
	WorkspaceSiteToolAlwaysAllow Action = "workspace.site_tool.always_allow"
)

// Hooks.
const (
	AccountHookCreate             Action = "account.hook.create"
	AccountHookUpgrade            Action = "account.hook.upgrade"
	AccountHookDelete             Action = "account.hook.delete"
	AccountHookRegistrationUpdate Action = "account.hook.registration.update"
	AccountHookDeliverySweep      Action = "account.hook.delivery.sweep"
)

// Account, notifications and the server's own housekeeping.
const (
	AccountSettingsUpdate    Action = "account.settings.update"
	WorkspacePushSubscribe   Action = "workspace.push.subscribe"
	WorkspacePushUnsubscribe Action = "workspace.push.unsubscribe"
	WorkspaceAttachmentSweep Action = "workspace.attachment.sweep"
	ClusterAccountRelease    Action = "cluster.account.release"
)
