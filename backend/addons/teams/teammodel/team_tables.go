// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package teammodel

// The team tables carry the Teams add-on's prefix, addon_teams_, as every
// add-on's tables do: the server's migration renames them from their old
// names, whether Teams is linked or not, and Teams takes them over as they
// are.

func (Team) TableName() string                   { return "addon_teams_teams" }
func (TeamMember) TableName() string             { return "addon_teams_members" }
func (TeamInvitation) TableName() string         { return "addon_teams_invitations" }
func (WorkspaceShare) TableName() string         { return "addon_teams_workspace_shares" }
func (TeamSkillChoice) TableName() string        { return "addon_teams_skill_choices" }
func (TeamWorkspace) TableName() string          { return "addon_teams_workspaces" }
func (PanoDocShare) TableName() string           { return "addon_teams_pano_doc_shares" }
func (MemoryExclusion) TableName() string        { return "addon_teams_memory_exclusions" }
func (TeamManagementActivity) TableName() string { return "addon_teams_management_activities" }
func (TeamWorkspaceGitSync) TableName() string   { return "addon_teams_workspace_git_syncs" }

// Models are every table of the Teams add-on's, which the server migrates
// with its own whether Teams is on or not.
func Models() []any {
	return []any{
		&TeamWorkspaceGitSync{},
		&Team{},
		&TeamMember{},
		&TeamInvitation{},
		&WorkspaceShare{},
		&TeamWorkspace{},
		&TeamSkillChoice{},
		&TeamSkill{},
		&TeamSkillFile{},
		&PanoDocShare{},
		&TeamManagementActivity{},
		&MemoryExclusion{},
		&Start{},
	}
}
