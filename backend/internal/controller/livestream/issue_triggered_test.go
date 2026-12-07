// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package livestream

import (
	"context"
	"testing"

	"github.com/mustafaturan/monoflake"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/agentrq/agentrq/backend/internal/service/eventbus"
)

// An issue an event's trigger created reaches the members as a created one.
func TestIssueTriggeredIsSentAsCreated(t *testing.T) {
	const team, alice = int64(11), int64(1)
	repo := &fakeIssueTeams{fakeTeamMembers: fakeTeamMembers{members: []base.TeamMemberWithUser{{TeamMember: model.TeamMember{UserID: alice}}}}}
	bus := eventbus.New()
	a := bus.Subscribe(0, monoflake.ID(alice).String())
	publishTeamIssueChange(context.Background(), repo, bus, entity.CRUDEvent{Action: entity.ActionIssueTriggered, ResourceType: entity.ResourceTeamIssue, ResourceID: 50, TeamID: team})
	if es := drain(t, a); len(es) != 1 || es[0].Type != "team.issue.created" || es[0].Payload["action"] != "issue_triggered" {
		t.Errorf("sent %+v", es)
	}
}
