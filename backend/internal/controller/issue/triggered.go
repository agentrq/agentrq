// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package issue

import (
	"context"
	"strings"
	"unicode/utf8"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/service/pubsub"
)

// Triggers is what the event consumer and the event's page ask of issues:
// creating one for a trigger into a project, and listing an event's.
type Triggers interface {
	// CreateTriggeredIssue creates the issue, in notstarted, outside the
	// account's creation limit (a limited consumer would drop issues
	// without a word) but inside the project's issue cap. A project that is
	// archived, gone, or whose team the owner left is refused as
	// CreateIssue refuses it.
	CreateTriggeredIssue(ctx context.Context, req entity.TriggeredIssueRequest) (entity.Issue, error)
	// ListEventIssues is the issues an event's triggers created, newest
	// first, in the teams the user is in.
	ListEventIssues(ctx context.Context, userID, eventID int64) ([]entity.Issue, error)
}

// cutDescription keeps a rendered description within an issue's limit,
// cutting it at a character and marking the cut: a trigger's payload is the
// sender's, and dropping the issue over its length would lose the event.
func cutDescription(s string) string {
	if len(s) <= maxDescription {
		return s
	}
	const mark = "…"
	i := maxDescription - len(mark)
	for i > 0 && !utf8.RuneStart(s[i]) {
		i--
	}
	return s[:i] + mark
}

func (c *controller) CreateTriggeredIssue(ctx context.Context, req entity.TriggeredIssueRequest) (entity.Issue, error) {
	if err := c.enabled(); err != nil {
		return entity.Issue{}, err
	}
	t, err := title(req.Title)
	if err != nil {
		return entity.Issue{}, err
	}
	now := c.now()
	iss := model.Issue{
		ID: c.ids.NextID(), ProjectID: req.ProjectID, Title: t, TitleKey: strings.ToLower(t),
		Description: cutDescription(req.Description), Status: model.IssueStatusNotStarted,
		CreatorUserID: req.UserID, TriggerID: req.TriggerID, CreatedAt: now, UpdatedAt: now,
	}
	row, err := c.repo.CreateTriggeredIssue(ctx, iss, int64(c.caps.MaxIssuesPerProject))
	if err != nil {
		return entity.Issue{}, fromRepo(err, "")
	}
	// Sent as an agent's, as a triggered task's creation is: no one acted.
	if c.pubsub != nil {
		_, _ = c.pubsub.Publish(ctx, pubsub.PublishRequest{PubSubID: entity.PubSubTopicCRUD, Event: entity.CRUDEvent{
			Action: entity.ActionIssueTriggered, UserID: req.UserID, TeamID: row.TeamID, ResourceType: entity.ResourceTeamIssue,
			ResourceID: row.ID, Actor: entity.ActorAgent, Origin: entity.OriginAPI,
		}})
	}
	return issueEntity(row), nil
}

func (c *controller) ListEventIssues(ctx context.Context, userID, eventID int64) ([]entity.Issue, error) {
	rows, err := c.repo.ListEventIssues(ctx, userID, eventID)
	if err != nil {
		return nil, err
	}
	out := make([]entity.Issue, len(rows))
	for i, r := range rows {
		out[i] = issueEntity(r)
	}
	return out, nil
}
