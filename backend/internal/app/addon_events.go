// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"context"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/internal/controller/addonevent"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
)

// addOnEvents names each action an add-on is sent, as addon.EventTypes lists
// it. An action not here is never sent: telemetry, reads, and account-wide
// changes, which belong to no workspace.
var addOnEvents = map[entity.Action]string{
	entity.ActionTaskCreate:                 "task.created",
	entity.ActionTaskUpdate:                 "task.updated",
	entity.ActionTaskComplete:               "task.completed",
	entity.ActionTaskApproveManual:          "task.approved",
	entity.ActionTaskRejectManual:           "task.rejected",
	entity.ActionTaskTitleUpdate:            "task.titleUpdated",
	entity.ActionTaskAllowAllCommandsToggle: "task.allowAllCommandsToggled",
	entity.ActionTaskBlockersUpdate:         "task.blockersUpdated",
	entity.ActionTaskFork:                   "task.forked",
	entity.ActionTaskFromScheduled:          "task.scheduledRunCreated",
	entity.ActionTaskDelete:                 "task.deleted",
	entity.ActionMessageCreate:              "message.created",
	entity.ActionMessageUpdate:              "message.updated",
	entity.ActionWorkspaceUpdate:            "workspace.updated",
	entity.ActionWorkspaceResetID:           "workspace.idReset",
	entity.ActionWorkspaceForkCreate:        "workspace.forked",
	entity.ActionWorkspaceForkMerge:         "workspace.merged",
	entity.ActionWorkspaceShare:             "workspace.shared",
	entity.ActionWorkspaceDelete:            "workspace.deleted",
	entity.ActionSiteShare:                  "workspace.siteShared",
	entity.ActionSiteUnshare:                "workspace.siteUnshared",
	entity.ActionGitSyncSave:                "workspace.gitSyncUpdated",
	entity.ActionPanoCreate:                 "pano.created",
	entity.ActionPanoUpdate:                 "pano.updated",
	entity.ActionPanoComment:                "pano.commented",
	entity.ActionPanoAttach:                 "pano.fileAttached",
	entity.ActionPanoLink:                   "pano.linked",
	entity.ActionPanoDelete:                 "pano.deleted",
	entity.ActionSkillEnable:                "skill.enabled",
	entity.ActionSkillDisable:               "skill.disabled",
	entity.ActionPresetCreate:               "preset.created",
	entity.ActionPresetUpdate:               "preset.updated",
	entity.ActionPresetDelete:               "preset.deleted",
	entity.ActionMachineSessionCreate:       "session.created",
	entity.ActionMachineSessionOpen:         "session.started",
	entity.ActionMachineSessionResume:       "session.resumed",
	entity.ActionMachineSessionRefuse:       "session.refused",
	entity.ActionSessionAsking:              "session.inputRequested",
	entity.ActionMachineSessionKill:         "session.killed",
	entity.ActionMachineSessionClose:        "session.ended",
}

// gitSyncPushed is the one event a sub-action names: a push that went
// through, not one that failed.
const gitSyncPushed = "workspace.gitSyncPushed"

// addOnEventType is the event an action stands for; "" when it is none.
func addOnEventType(e entity.CRUDEvent) string {
	if e.Action == entity.ActionGitSyncPush {
		if e.SubAction == entity.GitSyncPushSuccess {
			return gitSyncPushed
		}
		return ""
	}
	return addOnEvents[e.Action]
}

// Emit publishes an add-on's event on the bus, as the server's own code
// that makes one does.
func (s *addOnServices) Emit(ctx context.Context, e addon.Event) error {
	return addonevent.Publish(ctx, s.pubsub, e)
}

// addOnEventAction is the action an event's name stands for: the one
// addOnEvents names it, or the Git Sync push.
func addOnEventAction(name string) (entity.Action, bool) {
	if name == gitSyncPushed {
		return entity.ActionGitSyncPush, true
	}
	for a, n := range addOnEvents {
		if n == name {
			return a, true
		}
	}
	return 0, false
}
