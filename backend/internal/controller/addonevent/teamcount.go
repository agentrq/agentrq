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

// TeamSkillChanged tells of a change to a team skill as the server's own
// team skill code did: action, one of Teams' team skill counts, on the bus
// about the skill and its team, by an agent when the request came over MCP
// and else a human, from the request's origin. teamlive tells the team's
// open pages from it, and telemetry counts it. An action it does not name
// is not told.
func TeamSkillChanged(p Publisher) func(ctx context.Context, action string, userID, workspaceID, teamID, skillID int64) {
	return func(ctx context.Context, action string, userID, workspaceID, teamID, skillID int64) {
		a, ok := teamActions[action]
		if !ok {
			return
		}
		actor := entity.ActorHuman
		origin := entity.GetOrigin(ctx)
		if origin == entity.OriginMCP {
			actor = entity.ActorAgent
		}
		if origin == entity.OriginInvalid {
			origin = entity.OriginAPI
		}
		_, _ = p.Publish(ctx, pubsub.PublishRequest{PubSubID: entity.PubSubTopicCRUD, Event: entity.CRUDEvent{
			Action: a, UserID: userID, WorkspaceID: workspaceID, ResourceType: entity.ResourceTeamSkill,
			ResourceID: skillID, Actor: actor, TeamID: teamID, Origin: origin,
		}})
	}
}

// TeamGitSyncPushed tells of a push of a team workspace's own Git Sync as
// the server's team code did: on the bus about the team, by the member who
// set the sync, as an agent, its outcome addon.GitPushSuccess or
// addon.GitPushFailed the sub-action, from the request's origin, or the
// REST API's off a request. Telemetry counts it.
func TeamGitSyncPushed(p Publisher) func(ctx context.Context, userID, teamID int64, outcome string) {
	return func(ctx context.Context, userID, teamID int64, outcome string) {
		sub := entity.GitSyncPushSuccess
		if outcome == addon.GitPushFailed {
			sub = entity.GitSyncPushFailed
		}
		origin := entity.GetOrigin(ctx)
		if origin == entity.OriginInvalid {
			origin = entity.OriginAPI
		}
		_, _ = p.Publish(ctx, pubsub.PublishRequest{PubSubID: entity.PubSubTopicCRUD, Event: entity.CRUDEvent{
			Action: entity.ActionTeamGitSyncPush, SubAction: sub, UserID: userID, ResourceType: entity.ResourceTeam,
			ResourceID: teamID, Actor: entity.ActorAgent, Origin: origin,
		}})
	}
}
