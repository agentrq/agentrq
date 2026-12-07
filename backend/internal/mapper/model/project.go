// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package model

import (
	"time"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/service/linkclass"
)

// FromProjectStatusEntityToModel is a status as stored; unknown for any
// other.
func FromProjectStatusEntityToModel(s entity.ProjectStatus) model.ProjectStatus {
	switch s {
	case entity.ProjectStatusBacklog:
		return model.ProjectStatusBacklog
	case entity.ProjectStatusNotStarted:
		return model.ProjectStatusNotStarted
	case entity.ProjectStatusOngoing:
		return model.ProjectStatusOngoing
	case entity.ProjectStatusBlocked:
		return model.ProjectStatusBlocked
	case entity.ProjectStatusArchived:
		return model.ProjectStatusArchived
	case entity.ProjectStatusCompleted:
		return model.ProjectStatusCompleted
	case entity.ProjectStatusRejected:
		return model.ProjectStatusRejected
	}
	return model.ProjectStatusUnknown
}

// FromProjectStatusModelToEntity is a stored status; unknown for any other.
func FromProjectStatusModelToEntity(s model.ProjectStatus) entity.ProjectStatus {
	switch s {
	case model.ProjectStatusBacklog:
		return entity.ProjectStatusBacklog
	case model.ProjectStatusNotStarted:
		return entity.ProjectStatusNotStarted
	case model.ProjectStatusOngoing:
		return entity.ProjectStatusOngoing
	case model.ProjectStatusBlocked:
		return entity.ProjectStatusBlocked
	case model.ProjectStatusArchived:
		return entity.ProjectStatusArchived
	case model.ProjectStatusCompleted:
		return entity.ProjectStatusCompleted
	case model.ProjectStatusRejected:
		return entity.ProjectStatusRejected
	}
	return entity.ProjectStatusUnknown
}

// FromProjectStatusEntitiesToModels are statuses as stored.
func FromProjectStatusEntitiesToModels(ss []entity.ProjectStatus) []model.ProjectStatus {
	out := make([]model.ProjectStatus, len(ss))
	for i, s := range ss {
		out[i] = FromProjectStatusEntityToModel(s)
	}
	return out
}

// FromIssuePriorityEntityToModel is a priority as stored; none for any other.
func FromIssuePriorityEntityToModel(p entity.IssuePriority) model.IssuePriority {
	switch p {
	case entity.IssuePriorityUrgent:
		return model.IssuePriorityUrgent
	case entity.IssuePriorityHigh:
		return model.IssuePriorityHigh
	case entity.IssuePriorityMedium:
		return model.IssuePriorityMedium
	case entity.IssuePriorityLow:
		return model.IssuePriorityLow
	}
	return model.IssuePriorityNone
}

// FromIssuePriorityModelToEntity is a stored priority; none for any other.
func FromIssuePriorityModelToEntity(p model.IssuePriority) entity.IssuePriority {
	switch p {
	case model.IssuePriorityUrgent:
		return entity.IssuePriorityUrgent
	case model.IssuePriorityHigh:
		return entity.IssuePriorityHigh
	case model.IssuePriorityMedium:
		return entity.IssuePriorityMedium
	case model.IssuePriorityLow:
		return entity.IssuePriorityLow
	}
	return entity.IssuePriorityNone
}

// FromLinkKindEntityToModel is a link kind as stored; unknown for any other.
func FromLinkKindEntityToModel(k entity.LinkKind) model.LinkKind {
	switch k {
	case entity.LinkKindTask:
		return model.LinkKindTask
	case entity.LinkKindPullRequest:
		return model.LinkKindPullRequest
	case entity.LinkKindIssue:
		return model.LinkKindIssue
	case entity.LinkKindRun:
		return model.LinkKindRun
	case entity.LinkKindPano:
		return model.LinkKindPano
	case entity.LinkKindExternal:
		return model.LinkKindExternal
	}
	return model.LinkKindUnknown
}

// FromLinkKindModelToEntity is a stored link kind; unknown for any other.
func FromLinkKindModelToEntity(k model.LinkKind) entity.LinkKind {
	switch k {
	case model.LinkKindTask:
		return entity.LinkKindTask
	case model.LinkKindPullRequest:
		return entity.LinkKindPullRequest
	case model.LinkKindIssue:
		return entity.LinkKindIssue
	case model.LinkKindRun:
		return entity.LinkKindRun
	case model.LinkKindPano:
		return entity.LinkKindPano
	case model.LinkKindExternal:
		return entity.LinkKindExternal
	}
	return entity.LinkKindUnknown
}

// FromLinkProviderEntityToModel is a provider as stored; unknown for any
// other.
func FromLinkProviderEntityToModel(p entity.LinkProvider) model.LinkProvider {
	switch p {
	case entity.LinkProviderAgentRQ:
		return model.LinkProviderAgentRQ
	case entity.LinkProviderGitHub:
		return model.LinkProviderGitHub
	case entity.LinkProviderGitLab:
		return model.LinkProviderGitLab
	case entity.LinkProviderOther:
		return model.LinkProviderOther
	}
	return model.LinkProviderUnknown
}

// FromLinkProviderModelToEntity is a stored provider; unknown for any other.
func FromLinkProviderModelToEntity(p model.LinkProvider) entity.LinkProvider {
	switch p {
	case model.LinkProviderAgentRQ:
		return entity.LinkProviderAgentRQ
	case model.LinkProviderGitHub:
		return entity.LinkProviderGitHub
	case model.LinkProviderGitLab:
		return entity.LinkProviderGitLab
	case model.LinkProviderOther:
		return entity.LinkProviderOther
	}
	return entity.LinkProviderUnknown
}

// FromProjectColorEntityToModel is a colour as stored; gray for any other.
func FromProjectColorEntityToModel(c entity.ProjectColor) model.ProjectColor {
	switch c {
	case entity.ProjectColorBlue:
		return model.ProjectColorBlue
	case entity.ProjectColorPurple:
		return model.ProjectColorPurple
	case entity.ProjectColorPink:
		return model.ProjectColorPink
	case entity.ProjectColorRed:
		return model.ProjectColorRed
	case entity.ProjectColorSky:
		return model.ProjectColorSky
	}
	return model.ProjectColorGray
}

// FromProjectColorModelToEntity is a stored colour; gray for any other.
func FromProjectColorModelToEntity(c model.ProjectColor) entity.ProjectColor {
	switch c {
	case model.ProjectColorBlue:
		return entity.ProjectColorBlue
	case model.ProjectColorPurple:
		return entity.ProjectColorPurple
	case model.ProjectColorPink:
		return entity.ProjectColorPink
	case model.ProjectColorRed:
		return entity.ProjectColorRed
	case model.ProjectColorSky:
		return entity.ProjectColorSky
	}
	return entity.ProjectColorGray
}

// dayLayout is how a calendar day is written.
const dayLayout = "2006-01-02"

// FromDayModelToEntity is a stored calendar day, "" for none. It is read
// in UTC, where it was written, so no time zone moves it.
func FromDayModelToEntity(t *time.Time) entity.Day {
	if t == nil {
		return ""
	}
	return t.UTC().Format(dayLayout)
}

// FromDayEntityToModel is a calendar day as stored, at midnight UTC; nil for
// none or one that does not parse, which the controller refused already.
func FromDayEntityToModel(d entity.Day) *time.Time {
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
func FromProjectModelToProjectEntity(p model.Project, leadName, leadPicture, creatorName, creatorPicture string) entity.Project {
	e := entity.Project{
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
func FromProjectMilestoneModelToEntity(m model.ProjectMilestone) entity.ProjectMilestone {
	return entity.ProjectMilestone{
		ID: m.ID, ProjectID: m.ProjectID, Name: m.Name, Description: m.Description,
		TargetDate: FromDayModelToEntity(m.TargetDate), SortOrder: m.SortOrder, Version: m.Version,
		CreatedAt: m.CreatedAt, UpdatedAt: m.UpdatedAt,
	}
}

// FromProjectLinkModelToEntity is a stored link, with who added it.
func FromProjectLinkModelToEntity(l model.ProjectLink, adderName, adderPicture string) entity.ProjectLink {
	e := entity.ProjectLink{
		ID: l.ID, ProjectID: l.ProjectID, Kind: FromLinkKindModelToEntity(l.Kind), Provider: FromLinkProviderModelToEntity(l.Provider),
		URL: l.URL, Title: l.Title, AddedBy: owner(l.UserID, adderName, adderPicture), ByWorkspaceID: l.ByWorkspaceID, CreatedAt: l.CreatedAt,
	}
	if l.Kind == model.LinkKindPano {
		e.DocID = l.TargetID
	}
	return e
}

// FromProjectWorkspaceModelToEntity is a workspace working on a project,
// with its name, team workspace and owner as given.
func FromProjectWorkspaceModelToEntity(w model.ProjectWorkspace, name string, teamWorkspaceID int64, sharedName, ownerName, ownerPicture string) entity.ProjectWorkspace {
	return entity.ProjectWorkspace{
		ProjectID: w.ProjectID, WorkspaceID: w.WorkspaceID, Name: name, TeamWorkspaceID: teamWorkspaceID, SharedName: sharedName,
		Owner: owner(w.UserID, ownerName, ownerPicture), CreatedAt: w.CreatedAt,
	}
}

// FromLinkClassKindToLinkKindModel is the stored kind of a link the
// classifier read; a Pano doc's is never asked for, being stored by its id.
func FromLinkClassKindToLinkKindModel(k linkclass.Kind) model.LinkKind {
	switch k {
	case linkclass.KindTask:
		return model.LinkKindTask
	case linkclass.KindPullRequest:
		return model.LinkKindPullRequest
	case linkclass.KindIssue:
		return model.LinkKindIssue
	case linkclass.KindRun:
		return model.LinkKindRun
	case linkclass.KindPano:
		return model.LinkKindPano
	}
	return model.LinkKindExternal
}

// FromLinkClassProviderToLinkProviderModel is the stored provider of a link
// the classifier read.
func FromLinkClassProviderToLinkProviderModel(p linkclass.Provider) model.LinkProvider {
	switch p {
	case linkclass.ProviderAgentRQ:
		return model.LinkProviderAgentRQ
	case linkclass.ProviderGitHub:
		return model.LinkProviderGitHub
	case linkclass.ProviderGitLab:
		return model.LinkProviderGitLab
	}
	return model.LinkProviderOther
}
