// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: LicenseRef-AgentRQ-Commercial

package projectmapper

import (
	"strconv"

	"github.com/agentrq/agentrq/backend/commercial/internal/projectentity"
	"github.com/agentrq/agentrq/backend/commercial/internal/projectmodel"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
)

// FromIssueStatusEntityToModel is a status as stored; unknown for any other.
func FromIssueStatusEntityToModel(s projectentity.IssueStatus) projectmodel.IssueStatus {
	switch s {
	case projectentity.IssueStatusBacklog:
		return projectmodel.IssueStatusBacklog
	case projectentity.IssueStatusNotStarted:
		return projectmodel.IssueStatusNotStarted
	case projectentity.IssueStatusOngoing:
		return projectmodel.IssueStatusOngoing
	case projectentity.IssueStatusBlocked:
		return projectmodel.IssueStatusBlocked
	case projectentity.IssueStatusCompleted:
		return projectmodel.IssueStatusCompleted
	case projectentity.IssueStatusRejected:
		return projectmodel.IssueStatusRejected
	}
	return projectmodel.IssueStatusUnknown
}

// FromIssueStatusModelToEntity is a stored status; unknown for any other.
func FromIssueStatusModelToEntity(s projectmodel.IssueStatus) projectentity.IssueStatus {
	switch s {
	case projectmodel.IssueStatusBacklog:
		return projectentity.IssueStatusBacklog
	case projectmodel.IssueStatusNotStarted:
		return projectentity.IssueStatusNotStarted
	case projectmodel.IssueStatusOngoing:
		return projectentity.IssueStatusOngoing
	case projectmodel.IssueStatusBlocked:
		return projectentity.IssueStatusBlocked
	case projectmodel.IssueStatusCompleted:
		return projectentity.IssueStatusCompleted
	case projectmodel.IssueStatusRejected:
		return projectentity.IssueStatusRejected
	}
	return projectentity.IssueStatusUnknown
}

// FromIssueStatusEntitiesToModels are statuses as stored.
func FromIssueStatusEntitiesToModels(ss []projectentity.IssueStatus) []projectmodel.IssueStatus {
	out := make([]projectmodel.IssueStatus, len(ss))
	for i, s := range ss {
		out[i] = FromIssueStatusEntityToModel(s)
	}
	return out
}

// FromIssuePriorityEntitiesToModels are priorities as stored.
func FromIssuePriorityEntitiesToModels(ps []projectentity.IssuePriority) []projectmodel.IssuePriority {
	out := make([]projectmodel.IssuePriority, len(ps))
	for i, p := range ps {
		out[i] = FromIssuePriorityEntityToModel(p)
	}
	return out
}

// FromIssueActionModelToEntity is a stored history action; unknown for any
// other.
func FromIssueActionModelToEntity(a projectmodel.IssueAction) projectentity.IssueAction {
	switch a {
	case projectmodel.IssueActionCreated:
		return projectentity.IssueActionCreated
	case projectmodel.IssueActionStatusChanged:
		return projectentity.IssueActionStatusChanged
	case projectmodel.IssueActionAssigneeChanged:
		return projectentity.IssueActionAssigneeChanged
	case projectmodel.IssueActionTaskLinked:
		return projectentity.IssueActionTaskLinked
	case projectmodel.IssueActionTaskUnlinked:
		return projectentity.IssueActionTaskUnlinked
	case projectmodel.IssueActionLinkAdded:
		return projectentity.IssueActionLinkAdded
	case projectmodel.IssueActionLinkRemoved:
		return projectentity.IssueActionLinkRemoved
	case projectmodel.IssueActionPriorityChanged:
		return projectentity.IssueActionPriorityChanged
	case projectmodel.IssueActionProjectChanged:
		return projectentity.IssueActionProjectChanged
	case projectmodel.IssueActionMilestoneChanged:
		return projectentity.IssueActionMilestoneChanged
	case projectmodel.IssueActionParentChanged:
		return projectentity.IssueActionParentChanged
	case projectmodel.IssueActionEdited:
		return projectentity.IssueActionEdited
	case projectmodel.IssueActionBlockedByAdded:
		return projectentity.IssueActionBlockedByAdded
	case projectmodel.IssueActionBlockedByRemoved:
		return projectentity.IssueActionBlockedByRemoved
	case projectmodel.IssueActionBlocksAdded:
		return projectentity.IssueActionBlocksAdded
	case projectmodel.IssueActionBlocksRemoved:
		return projectentity.IssueActionBlocksRemoved
	}
	return projectentity.IssueActionUnknown
}

// FromIssueModelToIssueEntity is a stored issue, without the names its row
// carries; key is its team's issue key.
func FromIssueModelToIssueEntity(m projectmodel.Issue, key string) projectentity.Issue {
	return projectentity.Issue{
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
func FromIssueLinkSourceModelToEntity(s projectmodel.IssueLinkSource) projectentity.IssueLinkSource {
	switch s {
	case projectmodel.IssueLinkSourceManual:
		return projectentity.IssueLinkSourceManual
	case projectmodel.IssueLinkSourceAuto:
		return projectentity.IssueLinkSourceAuto
	}
	return projectentity.IssueLinkSourceUnknown
}

// FromIssueLinkModelToEntity is a stored issue link, with who added it, the
// agent and team workspace that wrote it, and the task it came from.
func FromIssueLinkModelToEntity(l projectmodel.IssueLink, adderName, adderPicture, agent, workspace, fromTaskTitle string) projectentity.IssueLink {
	e := projectentity.IssueLink{
		ID: l.ID, IssueID: l.IssueID, Kind: FromLinkKindModelToEntity(l.Kind), Provider: FromLinkProviderModelToEntity(l.Provider),
		URL: l.URL, Title: l.Title, Source: FromIssueLinkSourceModelToEntity(l.Source), FromTaskID: l.FromTaskID,
		FromTaskTitle: fromTaskTitle, AddedBy: owner(l.AddedByUserID, adderName, adderPicture), ByWorkspaceID: l.ByWorkspaceID,
		Agent: agent, Workspace: workspace, CreatedAt: l.CreatedAt,
	}
	switch l.Kind {
	case projectmodel.LinkKindPano:
		e.DocID = l.TargetID
	case projectmodel.LinkKindTask:
		e.TaskID = l.TargetID
	}
	return e
}
