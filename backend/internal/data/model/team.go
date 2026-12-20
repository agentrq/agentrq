// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package model

import "github.com/agentrq/agentrq/backend/addons/teams/teammodel"

// The team models are the Teams add-on's (backend/addons/teams/teammodel);
// these names stand for them while core's team code moves there.
type (
	MemoryExclusion        = teammodel.MemoryExclusion
	PanoDocShare           = teammodel.PanoDocShare
	Team                   = teammodel.Team
	TeamInvitation         = teammodel.TeamInvitation
	TeamManagementActivity = teammodel.TeamManagementActivity
	TeamMember             = teammodel.TeamMember
	TeamSkillChoice        = teammodel.TeamSkillChoice
	TeamSkill              = teammodel.TeamSkill
	TeamSkillFile          = teammodel.TeamSkillFile
	TeamWorkspace          = teammodel.TeamWorkspace
	TeamWorkspaceGitSync   = teammodel.TeamWorkspaceGitSync
	WorkspaceShare         = teammodel.WorkspaceShare
)

// The kinds of a team activity row.
const (
	TeamActivityTeamCreated          = teammodel.TeamActivityTeamCreated
	TeamActivityTeamRenamed          = teammodel.TeamActivityTeamRenamed
	TeamActivityMemberInvited        = teammodel.TeamActivityMemberInvited
	TeamActivityInvitationRevoked    = teammodel.TeamActivityInvitationRevoked
	TeamActivityInvitationAccepted   = teammodel.TeamActivityInvitationAccepted
	TeamActivityInvitationDeclined   = teammodel.TeamActivityInvitationDeclined
	TeamActivityMemberRemoved        = teammodel.TeamActivityMemberRemoved
	TeamActivityMemberLeft           = teammodel.TeamActivityMemberLeft
	TeamActivityWorkspaceShared      = teammodel.TeamActivityWorkspaceShared
	TeamActivityWorkspaceUnshared    = teammodel.TeamActivityWorkspaceUnshared
	TeamActivityShareChanged         = teammodel.TeamActivityShareChanged
	TeamActivityTeamWorkspaceCreated = teammodel.TeamActivityTeamWorkspaceCreated
	TeamActivityTeamWorkspaceTexts   = teammodel.TeamActivityTeamWorkspaceTexts
	TeamActivityTeamWorkspaceGitSync = teammodel.TeamActivityTeamWorkspaceGitSync
	TeamActivitySkillCreated         = teammodel.TeamActivitySkillCreated
	TeamActivitySkillDeleted         = teammodel.TeamActivitySkillDeleted
	TeamActivitySkillGiven           = teammodel.TeamActivitySkillGiven
	TeamActivitySkillOptedIn         = teammodel.TeamActivitySkillOptedIn
	TeamActivitySkillOptedOut        = teammodel.TeamActivitySkillOptedOut
	TeamActivityPanoShared           = teammodel.TeamActivityPanoShared
	TeamActivityPanoUnshared         = teammodel.TeamActivityPanoUnshared
	TeamActivityTeamDeleted          = teammodel.TeamActivityTeamDeleted
)

// TeamTableRenames is each team table's old name and its name now.
var TeamTableRenames = teammodel.TeamTableRenames
