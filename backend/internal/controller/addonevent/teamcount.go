// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package addonevent

import (
	"context"

	"github.com/agentrq/agentrq/backend/addon"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/service/pubsub"
)

// teamActions are the server's team telemetry actions, by name: the names
// the Teams add-on counts them under.
var teamActions = func() map[string]entity.Action {
	m := map[string]entity.Action{}
	for _, a := range []entity.Action{
		entity.ActionTeamCreate, entity.ActionTeamInvite, entity.ActionTeamJoin, entity.ActionWorkspaceShare,
		entity.ActionTeamTaskClone, entity.ActionTeamMemorySave, entity.ActionTeamSkillAdd,
		entity.ActionTeammateMemoryInclude, entity.ActionTeammateMemoryExclude, entity.ActionPanoShare,
		entity.ActionTeammateMemoryView, entity.ActionTeamSkillCreate, entity.ActionTeamSkillDelete,
		entity.ActionTeamSkillGive, entity.ActionTeamSkillOptIn, entity.ActionTeamSkillOptOut,
		entity.ActionTeamInviteEmailSent, entity.ActionTeamInviteEmailFailed, entity.ActionTeamInviteRevoke,
		entity.ActionTeamInviteDecline, entity.ActionTeamInviteExpire, entity.ActionTeamWorkspaceTextsSave,
		entity.ActionTeamGitSyncSave, entity.ActionTeamGitSyncPush,
	} {
		m[a.String()] = a
	}
	return m
}()

// TeamCount counts the team code's telemetry actions, given as the Teams
// add-on counts them with Host.Count, as the server's own team actions on
// the bus, which telemetry counts as before: on a REST request, about a
// team. An action it does not name, or an actor, is not counted.
func TeamCount(p Publisher) func(ctx context.Context, c addon.Count) {
	return func(ctx context.Context, c addon.Count) {
		action, ok := teamActions[c.Action]
		if !ok {
			return
		}
		actor, ok := actorNamed(c.Actor)
		if !ok {
			return
		}
		_, _ = p.Publish(ctx, pubsub.PublishRequest{PubSubID: entity.PubSubTopicCRUD, Event: entity.CRUDEvent{
			Action: action, WorkspaceID: c.WorkspaceID, UserID: c.UserID, ResourceType: entity.ResourceTeam,
			Actor: actor, Origin: entity.OriginAPI,
		}})
	}
}
