// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package model

import (
	"strconv"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
)

// FromIssueStatusEntityToModel is a status as stored; unknown for any other.
func FromIssueStatusEntityToModel(s entity.IssueStatus) model.IssueStatus {
	switch s {
	case entity.IssueStatusBacklog:
		return model.IssueStatusBacklog
	case entity.IssueStatusNotStarted:
		return model.IssueStatusNotStarted
	case entity.IssueStatusOngoing:
		return model.IssueStatusOngoing
	case entity.IssueStatusBlocked:
		return model.IssueStatusBlocked
	case entity.IssueStatusCompleted:
		return model.IssueStatusCompleted
	case entity.IssueStatusRejected:
		return model.IssueStatusRejected
	}
	return model.IssueStatusUnknown
}

// FromIssueStatusModelToEntity is a stored status; unknown for any other.
func FromIssueStatusModelToEntity(s model.IssueStatus) entity.IssueStatus {
	switch s {
	case model.IssueStatusBacklog:
		return entity.IssueStatusBacklog
	case model.IssueStatusNotStarted:
		return entity.IssueStatusNotStarted
	case model.IssueStatusOngoing:
		return entity.IssueStatusOngoing
	case model.IssueStatusBlocked:
		return entity.IssueStatusBlocked
	case model.IssueStatusCompleted:
		return entity.IssueStatusCompleted
	case model.IssueStatusRejected:
		return entity.IssueStatusRejected
	}
	return entity.IssueStatusUnknown
}

// FromIssueStatusEntitiesToModels are statuses as stored.
func FromIssueStatusEntitiesToModels(ss []entity.IssueStatus) []model.IssueStatus {
	out := make([]model.IssueStatus, len(ss))
	for i, s := range ss {
		out[i] = FromIssueStatusEntityToModel(s)
	}
	return out
}

// FromIssuePriorityEntitiesToModels are priorities as stored.
func FromIssuePriorityEntitiesToModels(ps []entity.IssuePriority) []model.IssuePriority {
	out := make([]model.IssuePriority, len(ps))
	for i, p := range ps {
		out[i] = FromIssuePriorityEntityToModel(p)
	}
	return out
}

// FromIssueActionModelToEntity is a stored history action; unknown for any
// other.
func FromIssueActionModelToEntity(a model.IssueAction) entity.IssueAction {
	switch a {
	case model.IssueActionCreated:
		return entity.IssueActionCreated
	case model.IssueActionStatusChanged:
		return entity.IssueActionStatusChanged
	case model.IssueActionAssigneeChanged:
		return entity.IssueActionAssigneeChanged
	case model.IssueActionTaskLinked:
		return entity.IssueActionTaskLinked
	case model.IssueActionTaskUnlinked:
		return entity.IssueActionTaskUnlinked
	case model.IssueActionLinkAdded:
		return entity.IssueActionLinkAdded
	case model.IssueActionLinkRemoved:
		return entity.IssueActionLinkRemoved
	case model.IssueActionPriorityChanged:
		return entity.IssueActionPriorityChanged
	case model.IssueActionProjectChanged:
		return entity.IssueActionProjectChanged
	case model.IssueActionMilestoneChanged:
		return entity.IssueActionMilestoneChanged
	case model.IssueActionParentChanged:
		return entity.IssueActionParentChanged
	case model.IssueActionEdited:
		return entity.IssueActionEdited
	case model.IssueActionBlockedByAdded:
		return entity.IssueActionBlockedByAdded
	case model.IssueActionBlockedByRemoved:
		return entity.IssueActionBlockedByRemoved
	case model.IssueActionBlocksAdded:
		return entity.IssueActionBlocksAdded
	case model.IssueActionBlocksRemoved:
		return entity.IssueActionBlocksRemoved
	}
	return entity.IssueActionUnknown
}

// FromIssueModelToIssueEntity is a stored issue, without the names its row
// carries; key is its team's issue key.
func FromIssueModelToIssueEntity(m model.Issue, key string) entity.Issue {
	return entity.Issue{
		ID: m.ID, TeamID: m.TeamID, Number: m.Number, Identifier: IssueIdentifier(key, m.Number), ProjectID: m.ProjectID,
		MilestoneID: m.MilestoneID, ParentID: m.ParentID, Title: m.Title, Description: m.Description,
		Status: FromIssueStatusModelToEntity(m.Status), Priority: FromIssuePriorityModelToEntity(m.Priority),
		SortOrder: m.SortOrder, CreatedBy: entity.TeamOwner{UserID: m.CreatorUserID}, CreatedByWorkspaceID: m.CreatedByWorkspaceID,
		TriggerID: m.TriggerID, TaskID: m.TaskID, DueDate: FromDayModelToEntity(m.DueDate), StartedAt: m.StartedAt,
		CompletedAt: m.CompletedAt, Version: m.Version, CreatedAt: m.CreatedAt, UpdatedAt: m.UpdatedAt,
	}
}

// IssueIdentifier is an issue's name in its team, ENG-42.
func IssueIdentifier(key string, number int64) string {
	return key + "-" + strconv.FormatInt(number, 10)
}

// FromIssueLinkSourceModelToEntity is how a link reached an issue.
func FromIssueLinkSourceModelToEntity(s model.IssueLinkSource) entity.IssueLinkSource {
	switch s {
	case model.IssueLinkSourceManual:
		return entity.IssueLinkSourceManual
	case model.IssueLinkSourceAuto:
		return entity.IssueLinkSourceAuto
	}
	return entity.IssueLinkSourceUnknown
}

// FromIssueLinkModelToEntity is a stored issue link, with who added it, the
// agent and team workspace that wrote it, and the task it came from.
func FromIssueLinkModelToEntity(l model.IssueLink, adderName, adderPicture, agent, workspace, fromTaskTitle string) entity.IssueLink {
	e := entity.IssueLink{
		ID: l.ID, IssueID: l.IssueID, Kind: FromLinkKindModelToEntity(l.Kind), Provider: FromLinkProviderModelToEntity(l.Provider),
		URL: l.URL, Title: l.Title, Source: FromIssueLinkSourceModelToEntity(l.Source), FromTaskID: l.FromTaskID,
		FromTaskTitle: fromTaskTitle, AddedBy: owner(l.AddedByUserID, adderName, adderPicture), ByWorkspaceID: l.ByWorkspaceID,
		Agent: agent, Workspace: workspace, CreatedAt: l.CreatedAt,
	}
	switch l.Kind {
	case model.LinkKindPano:
		e.DocID = l.TargetID
	case model.LinkKindTask:
		e.TaskID = l.TargetID
	}
	return e
}
