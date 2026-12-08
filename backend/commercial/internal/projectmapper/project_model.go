// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: LicenseRef-AgentRQ-Commercial

package projectmapper

import (
	"time"

	"github.com/agentrq/agentrq/backend/commercial/internal/projectentity"
	"github.com/agentrq/agentrq/backend/commercial/internal/projectmodel"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/service/linkclass"
)

// FromProjectStatusEntityToModel is a status as stored; unknown for any
// other.
func FromProjectStatusEntityToModel(s projectentity.ProjectStatus) projectmodel.ProjectStatus {
	switch s {
	case projectentity.ProjectStatusBacklog:
		return projectmodel.ProjectStatusBacklog
	case projectentity.ProjectStatusNotStarted:
		return projectmodel.ProjectStatusNotStarted
	case projectentity.ProjectStatusOngoing:
		return projectmodel.ProjectStatusOngoing
	case projectentity.ProjectStatusBlocked:
		return projectmodel.ProjectStatusBlocked
	case projectentity.ProjectStatusArchived:
		return projectmodel.ProjectStatusArchived
	case projectentity.ProjectStatusCompleted:
		return projectmodel.ProjectStatusCompleted
	case projectentity.ProjectStatusRejected:
		return projectmodel.ProjectStatusRejected
	}
	return projectmodel.ProjectStatusUnknown
}

// FromProjectStatusModelToEntity is a stored status; unknown for any other.
func FromProjectStatusModelToEntity(s projectmodel.ProjectStatus) projectentity.ProjectStatus {
	switch s {
	case projectmodel.ProjectStatusBacklog:
		return projectentity.ProjectStatusBacklog
	case projectmodel.ProjectStatusNotStarted:
		return projectentity.ProjectStatusNotStarted
	case projectmodel.ProjectStatusOngoing:
		return projectentity.ProjectStatusOngoing
	case projectmodel.ProjectStatusBlocked:
		return projectentity.ProjectStatusBlocked
	case projectmodel.ProjectStatusArchived:
		return projectentity.ProjectStatusArchived
	case projectmodel.ProjectStatusCompleted:
		return projectentity.ProjectStatusCompleted
	case projectmodel.ProjectStatusRejected:
		return projectentity.ProjectStatusRejected
	}
	return projectentity.ProjectStatusUnknown
}

// FromProjectStatusEntitiesToModels are statuses as stored.
func FromProjectStatusEntitiesToModels(ss []projectentity.ProjectStatus) []projectmodel.ProjectStatus {
	out := make([]projectmodel.ProjectStatus, len(ss))
	for i, s := range ss {
		out[i] = FromProjectStatusEntityToModel(s)
	}
	return out
}

// FromIssuePriorityEntityToModel is a priority as stored; none for any other.
func FromIssuePriorityEntityToModel(p projectentity.IssuePriority) projectmodel.IssuePriority {
	switch p {
	case projectentity.IssuePriorityUrgent:
		return projectmodel.IssuePriorityUrgent
	case projectentity.IssuePriorityHigh:
		return projectmodel.IssuePriorityHigh
	case projectentity.IssuePriorityMedium:
		return projectmodel.IssuePriorityMedium
	case projectentity.IssuePriorityLow:
		return projectmodel.IssuePriorityLow
	}
	return projectmodel.IssuePriorityNone
}

// FromIssuePriorityModelToEntity is a stored priority; none for any other.
func FromIssuePriorityModelToEntity(p projectmodel.IssuePriority) projectentity.IssuePriority {
	switch p {
	case projectmodel.IssuePriorityUrgent:
		return projectentity.IssuePriorityUrgent
	case projectmodel.IssuePriorityHigh:
		return projectentity.IssuePriorityHigh
	case projectmodel.IssuePriorityMedium:
		return projectentity.IssuePriorityMedium
	case projectmodel.IssuePriorityLow:
		return projectentity.IssuePriorityLow
	}
	return projectentity.IssuePriorityNone
}

// FromLinkKindEntityToModel is a link kind as stored; unknown for any other.
func FromLinkKindEntityToModel(k projectentity.LinkKind) projectmodel.LinkKind {
	switch k {
	case projectentity.LinkKindTask:
		return projectmodel.LinkKindTask
	case projectentity.LinkKindPullRequest:
		return projectmodel.LinkKindPullRequest
	case projectentity.LinkKindIssue:
		return projectmodel.LinkKindIssue
	case projectentity.LinkKindRun:
		return projectmodel.LinkKindRun
	case projectentity.LinkKindPano:
		return projectmodel.LinkKindPano
	case projectentity.LinkKindExternal:
		return projectmodel.LinkKindExternal
	}
	return projectmodel.LinkKindUnknown
}

// FromLinkKindModelToEntity is a stored link kind; unknown for any other.
func FromLinkKindModelToEntity(k projectmodel.LinkKind) projectentity.LinkKind {
	switch k {
	case projectmodel.LinkKindTask:
		return projectentity.LinkKindTask
	case projectmodel.LinkKindPullRequest:
		return projectentity.LinkKindPullRequest
	case projectmodel.LinkKindIssue:
		return projectentity.LinkKindIssue
	case projectmodel.LinkKindRun:
		return projectentity.LinkKindRun
	case projectmodel.LinkKindPano:
		return projectentity.LinkKindPano
	case projectmodel.LinkKindExternal:
		return projectentity.LinkKindExternal
	}
	return projectentity.LinkKindUnknown
}

// FromLinkProviderEntityToModel is a provider as stored; unknown for any
// other.
func FromLinkProviderEntityToModel(p projectentity.LinkProvider) projectmodel.LinkProvider {
	switch p {
	case projectentity.LinkProviderAgentRQ:
		return projectmodel.LinkProviderAgentRQ
	case projectentity.LinkProviderGitHub:
		return projectmodel.LinkProviderGitHub
	case projectentity.LinkProviderGitLab:
		return projectmodel.LinkProviderGitLab
	case projectentity.LinkProviderOther:
		return projectmodel.LinkProviderOther
	}
	return projectmodel.LinkProviderUnknown
}

// FromLinkProviderModelToEntity is a stored provider; unknown for any other.
func FromLinkProviderModelToEntity(p projectmodel.LinkProvider) projectentity.LinkProvider {
	switch p {
	case projectmodel.LinkProviderAgentRQ:
		return projectentity.LinkProviderAgentRQ
	case projectmodel.LinkProviderGitHub:
		return projectentity.LinkProviderGitHub
	case projectmodel.LinkProviderGitLab:
		return projectentity.LinkProviderGitLab
	case projectmodel.LinkProviderOther:
		return projectentity.LinkProviderOther
	}
	return projectentity.LinkProviderUnknown
}

// FromProjectColorEntityToModel is a colour as stored; gray for any other.
func FromProjectColorEntityToModel(c projectentity.ProjectColor) projectmodel.ProjectColor {
	switch c {
	case projectentity.ProjectColorBlue:
		return projectmodel.ProjectColorBlue
	case projectentity.ProjectColorPurple:
		return projectmodel.ProjectColorPurple
	case projectentity.ProjectColorPink:
		return projectmodel.ProjectColorPink
	case projectentity.ProjectColorRed:
		return projectmodel.ProjectColorRed
	case projectentity.ProjectColorSky:
		return projectmodel.ProjectColorSky
	}
	return projectmodel.ProjectColorGray
}

// FromProjectColorModelToEntity is a stored colour; gray for any other.
func FromProjectColorModelToEntity(c projectmodel.ProjectColor) projectentity.ProjectColor {
	switch c {
	case projectmodel.ProjectColorBlue:
		return projectentity.ProjectColorBlue
	case projectmodel.ProjectColorPurple:
		return projectentity.ProjectColorPurple
	case projectmodel.ProjectColorPink:
		return projectentity.ProjectColorPink
	case projectmodel.ProjectColorRed:
		return projectentity.ProjectColorRed
	case projectmodel.ProjectColorSky:
		return projectentity.ProjectColorSky
	}
	return projectentity.ProjectColorGray
}

// dayLayout is how a calendar day is written.
const dayLayout = "2006-01-02"

// FromDayModelToEntity is a stored calendar day, "" for none. It is read
// in UTC, where it was written, so no time zone moves it.
func FromDayModelToEntity(t *time.Time) projectentity.Day {
	if t == nil {
		return ""
	}
	return t.UTC().Format(dayLayout)
}

// FromDayEntityToModel is a calendar day as stored, at midnight UTC; nil for
// none or one that does not parse, which the controller refused already.
func FromDayEntityToModel(d projectentity.Day) *time.Time {
	t, err := time.Parse(dayLayout, d)
	if err != nil {
		return nil
	}
	return &t
}

func owner(userID int64, name, picture string) entity.TeamOwner {
	return entity.TeamOwner{UserID: userID, Name: name, Picture: picture}
}

// FromProjectModelToProjectEntity is a stored project, with its lead's and
// creator's names and pictures as given.
func FromProjectModelToProjectEntity(p projectmodel.Project, leadName, leadPicture, creatorName, creatorPicture string) projectentity.Project {
	e := projectentity.Project{
		ID: p.ID, TeamID: p.TeamID, Name: p.Name, Summary: p.Summary, Description: p.Description, Icon: p.Icon,
		Color: FromProjectColorModelToEntity(p.Color), Status: FromProjectStatusModelToEntity(p.Status),
		Priority:  FromIssuePriorityModelToEntity(p.Priority),
		StartDate: FromDayModelToEntity(p.StartDate), TargetDate: FromDayModelToEntity(p.TargetDate),
		SortOrder: p.SortOrder, CreatedBy: owner(p.CreatedByUserID, creatorName, creatorPicture),
		CreatedByWorkspaceID: p.CreatedByWorkspaceID, Version: p.Version, CreatedAt: p.CreatedAt, UpdatedAt: p.UpdatedAt,
	}
	if p.LeadUserID != 0 {
		lead := owner(p.LeadUserID, leadName, leadPicture)
		e.Lead = &lead
	}
	return e
}

// FromProjectMilestoneModelToEntity is a stored milestone.
func FromProjectMilestoneModelToEntity(m projectmodel.ProjectMilestone) projectentity.ProjectMilestone {
	return projectentity.ProjectMilestone{
		ID: m.ID, ProjectID: m.ProjectID, Name: m.Name, Description: m.Description,
		TargetDate: FromDayModelToEntity(m.TargetDate), SortOrder: m.SortOrder, Version: m.Version,
		CreatedAt: m.CreatedAt, UpdatedAt: m.UpdatedAt,
	}
}

// FromProjectLinkModelToEntity is a stored link, with who added it.
func FromProjectLinkModelToEntity(l projectmodel.ProjectLink, adderName, adderPicture string) projectentity.ProjectLink {
	e := projectentity.ProjectLink{
		ID: l.ID, ProjectID: l.ProjectID, Kind: FromLinkKindModelToEntity(l.Kind), Provider: FromLinkProviderModelToEntity(l.Provider),
		URL: l.URL, Title: l.Title, AddedBy: owner(l.UserID, adderName, adderPicture), ByWorkspaceID: l.ByWorkspaceID, CreatedAt: l.CreatedAt,
	}
	if l.Kind == projectmodel.LinkKindPano {
		e.DocID = l.TargetID
	}
	return e
}

// FromProjectWorkspaceModelToEntity is a workspace working on a project,
// with its name, team workspace and owner as given.
func FromProjectWorkspaceModelToEntity(w projectmodel.ProjectWorkspace, name string, teamWorkspaceID int64, sharedName, ownerName, ownerPicture string) projectentity.ProjectWorkspace {
	return projectentity.ProjectWorkspace{
		ProjectID: w.ProjectID, WorkspaceID: w.WorkspaceID, Name: name, TeamWorkspaceID: teamWorkspaceID, SharedName: sharedName,
		Owner: owner(w.UserID, ownerName, ownerPicture), CreatedAt: w.CreatedAt,
	}
}

// FromLinkClassKindToLinkKindModel is the stored kind of a link the
// classifier read; a Pano doc's is never asked for, being stored by its id.
func FromLinkClassKindToLinkKindModel(k linkclass.Kind) projectmodel.LinkKind {
	switch k {
	case linkclass.KindTask:
		return projectmodel.LinkKindTask
	case linkclass.KindPullRequest:
		return projectmodel.LinkKindPullRequest
	case linkclass.KindIssue:
		return projectmodel.LinkKindIssue
	case linkclass.KindRun:
		return projectmodel.LinkKindRun
	case linkclass.KindPano:
		return projectmodel.LinkKindPano
	}
	return projectmodel.LinkKindExternal
}

// FromLinkClassProviderToLinkProviderModel is the stored provider of a link
// the classifier read.
func FromLinkClassProviderToLinkProviderModel(p linkclass.Provider) projectmodel.LinkProvider {
	switch p {
	case linkclass.ProviderAgentRQ:
		return projectmodel.LinkProviderAgentRQ
	case linkclass.ProviderGitHub:
		return projectmodel.LinkProviderGitHub
	case linkclass.ProviderGitLab:
		return projectmodel.LinkProviderGitLab
	}
	return projectmodel.LinkProviderOther
}
