// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import "github.com/agentrq/agentrq/backend/addons/teams/teamentity"

// The team skills' entities are the Teams add-on's, teamentity: these name
// them. A TeamSkill's Skill is teamentity.Skill, the server's Skill field
// for field; TeamSkillInfo names it.
type (
	TeamSkill                         = teamentity.TeamSkill
	TeamSkillInfo                     = teamentity.Skill
	TeamSkillFile                     = teamentity.SkillFile
	TeamSkillImportSkip               = teamentity.SkillImportSkip
	TeamSkillImportCandidate          = teamentity.SkillImportCandidate
	TeamWorkspaceRef                  = teamentity.TeamWorkspaceRef
	WorkspaceTeamSkillsRequest        = teamentity.WorkspaceTeamSkillsRequest
	WorkspaceTeamSkillsResponse       = teamentity.WorkspaceTeamSkillsResponse
	WorkspaceTeamSkillRequest         = teamentity.WorkspaceTeamSkillRequest
	TeamSkillFileResponse             = teamentity.TeamSkillFileResponse
	SaveWorkspaceTeamSkillFileRequest = teamentity.SaveWorkspaceTeamSkillFileRequest
	OptOutTeamSkillResponse           = teamentity.OptOutTeamSkillResponse
	SetWorkspaceTeamSkillRequest      = teamentity.SetWorkspaceTeamSkillRequest
	GiveSkillToTeamRequest            = teamentity.GiveSkillToTeamRequest
	TeamSkillsRequest                 = teamentity.TeamSkillsRequest
	SaveTeamSkillFileRequest          = teamentity.SaveTeamSkillFileRequest
	ImportTeamSkillsRequest           = teamentity.ImportTeamSkillsRequest
	ImportTeamSkillsResponse          = teamentity.ImportTeamSkillsResponse
)
