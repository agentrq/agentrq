// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"github.com/agentrq/agentrq/backend/addons/teams/teamrepo"
)

// The team skills' store is the Teams add-on's, teamrepo: these name its
// types.
const (
	// ErrTeamSkillCap is a new team skill in a team workspace that holds as
	// many as it may.
	ErrTeamSkillCap = teamrepo.ErrSkillCap
	// ErrTeamSkillOff is a write to a team skill the workspace is opted out of.
	ErrTeamSkillOff = teamrepo.ErrSkillOff
)

type (
	// TeamSkillAccess is who reaches a team skill: teamrepo.SkillAccess.
	TeamSkillAccess = teamrepo.SkillAccess
	// WorkspaceTeamWorkspace is a team workspace a workspace is shared into.
	WorkspaceTeamWorkspace = teamrepo.WorkspaceTeamWorkspace
)
