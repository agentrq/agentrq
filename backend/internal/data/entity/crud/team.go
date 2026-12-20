// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"github.com/agentrq/agentrq/backend/addons/teams/teamentity"
)

// The team entities are the Teams add-on's (teamentity); these names stand
// for them while core's team code moves there.
type (
	// TeamListedPanoDoc is a Pano doc as a team lists it.
	TeamListedPanoDoc            = teamentity.PanoDoc
	Team                         = teamentity.Team
	TeamMember                   = teamentity.TeamMember
	TeamInvitation               = teamentity.TeamInvitation
	CreateTeamInvitationResponse = teamentity.CreateTeamInvitationResponse
	TeamInvitationPreview        = teamentity.TeamInvitationPreview
	SharedParts                  = teamentity.SharedParts
	TeamWorkspaceTexts           = teamentity.TeamWorkspaceTexts
	SetTeamWorkspaceTexts        = teamentity.SetTeamWorkspaceTexts
	WorkspaceShare               = teamentity.WorkspaceShare
	PanoDocShare                 = teamentity.PanoDocShare
	TeamPanoDoc                  = teamentity.TeamPanoDoc
	TeamPanoDocBody              = teamentity.TeamPanoDocBody
	TeamWorkspace                = teamentity.TeamWorkspace
	TeamMembers                  = teamentity.TeamMembers
	TeamInvitations              = teamentity.TeamInvitations
	TeamChange                   = teamentity.TeamChange
	TeamActivity                 = teamentity.TeamActivity
	TeamActivities               = teamentity.TeamActivities
	ListTeamActivitiesRequest    = teamentity.ListTeamActivitiesRequest
	TeamErrorKind                = teamentity.TeamErrorKind
	TeamError                    = teamentity.TeamError
	TeamVersionError             = teamentity.TeamVersionError
	TeamTask                     = teamentity.TeamTask
	ListTeamTasksRequest         = teamentity.ListTeamTasksRequest
	TeamTaskDetail               = teamentity.TeamTaskDetail
	GetTeamStatsRequest          = teamentity.GetTeamStatsRequest
	CloneTeamTaskRequest         = teamentity.CloneTeamTaskRequest
	TeamOwner                    = teamentity.TeamOwner
	TeammateMemory               = teamentity.TeammateMemory
)

const (
	TeamInvalid     = teamentity.TeamInvalid
	TeamForbidden   = teamentity.TeamForbidden
	TeamConflict    = teamentity.TeamConflict
	TeamGone        = teamentity.TeamGone
	TeamThrottled   = teamentity.TeamThrottled
	TeamLimitReason = teamentity.TeamLimitReason
)

// GetStatsOfWorkspacesRequest asks for the workspace statistics summed over
// WorkspaceIDs, over the window Range (and From/To for "custom") names.
type GetStatsOfWorkspacesRequest struct {
	WorkspaceIDs []int64
	Range        string
	From         int64
	To           int64
}
