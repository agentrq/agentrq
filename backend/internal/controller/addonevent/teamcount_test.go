// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package addonevent

import (
	"context"
	"reflect"
	"testing"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/addons/teams/teamentity"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
)

// Every team telemetry action Teams counts is one of the server's team
// actions, under the same name, and the other way round.
func TestTeamCountNamesEveryTeamAction(t *testing.T) {
	if len(teamActions) != len(teamentity.Telemetry) {
		t.Fatalf("the server has %d team actions, Teams counts %d", len(teamActions), len(teamentity.Telemetry))
	}
	for _, name := range teamentity.Telemetry {
		a, ok := teamActions[name]
		if !ok || a.String() != name {
			t.Errorf("Teams counts %s, which the server names %v", name, a)
		}
	}
}

// A count is published as the server's own team action was: about a team,
// on a REST request, by the actor counted.
func TestTeamCountPublishesTheTeamAction(t *testing.T) {
	b := &bus{}
	count := TeamCount(b)
	count(context.Background(), addon.Count{Action: teamentity.CountTeamCreate, UserID: 1, Actor: "human"})
	count(context.Background(), addon.Count{Action: teamentity.CountTeammateMemoryView, UserID: 2, WorkspaceID: 3, Actor: "human"})
	count(context.Background(), addon.Count{Action: teamentity.CountTeamGitSyncPush, UserID: 4, Actor: "agent"})
	count(context.Background(), addon.Count{Action: "team_unknown", UserID: 5, Actor: "human"})
	count(context.Background(), addon.Count{Action: teamentity.CountTeamCreate, UserID: 6, Actor: "robot"})
	want := []entity.CRUDEvent{
		{Action: entity.ActionTeamCreate, UserID: 1, ResourceType: entity.ResourceTeam, Actor: entity.ActorHuman, Origin: entity.OriginAPI},
		{Action: entity.ActionTeammateMemoryView, UserID: 2, WorkspaceID: 3, ResourceType: entity.ResourceTeam, Actor: entity.ActorHuman, Origin: entity.OriginAPI},
		{Action: entity.ActionTeamGitSyncPush, UserID: 4, ResourceType: entity.ResourceTeam, Actor: entity.ActorAgent, Origin: entity.OriginAPI},
	}
	if !reflect.DeepEqual(b.seen, want) {
		t.Errorf("published %+v, want %+v", b.seen, want)
	}
}

// A team skill change is published as the server's team skill code did:
// about the skill and its team, by an agent over MCP, else a human.
func TestTeamSkillChangedPublishesTheSkillEvent(t *testing.T) {
	b := &bus{}
	changed := TeamSkillChanged(b)
	changed(context.Background(), teamentity.CountTeamSkillCreate, 1, 2, 3, 4)
	changed(entity.WithOrigin(context.Background(), entity.OriginMCP), teamentity.CountTeamSkillOptOut, 5, 6, 7, 8)
	changed(context.Background(), "team_unknown", 9, 0, 0, 0)
	want := []entity.CRUDEvent{
		{Action: entity.ActionTeamSkillCreate, UserID: 1, WorkspaceID: 2, ResourceType: entity.ResourceTeamSkill, ResourceID: 4, Actor: entity.ActorHuman, TeamID: 3, Origin: entity.OriginAPI},
		{Action: entity.ActionTeamSkillOptOut, UserID: 5, WorkspaceID: 6, ResourceType: entity.ResourceTeamSkill, ResourceID: 8, Actor: entity.ActorAgent, TeamID: 7, Origin: entity.OriginMCP},
	}
	if !reflect.DeepEqual(b.seen, want) {
		t.Errorf("published %+v, want %+v", b.seen, want)
	}
}

func TestTeamGitSyncPushedPublishesThePushEvent(t *testing.T) {
	b := &bus{}
	pushed := TeamGitSyncPushed(b)
	pushed(context.Background(), 1, 2, addon.GitPushSuccess)
	pushed(entity.WithOrigin(context.Background(), entity.OriginMCP), 3, 4, addon.GitPushFailed)
	want := []entity.CRUDEvent{
		{Action: entity.ActionTeamGitSyncPush, SubAction: entity.GitSyncPushSuccess, UserID: 1, ResourceType: entity.ResourceTeam, ResourceID: 2, Actor: entity.ActorAgent, Origin: entity.OriginAPI},
		{Action: entity.ActionTeamGitSyncPush, SubAction: entity.GitSyncPushFailed, UserID: 3, ResourceType: entity.ResourceTeam, ResourceID: 4, Actor: entity.ActorAgent, Origin: entity.OriginMCP},
	}
	if !reflect.DeepEqual(b.seen, want) {
		t.Errorf("published %+v, want %+v", b.seen, want)
	}
}
