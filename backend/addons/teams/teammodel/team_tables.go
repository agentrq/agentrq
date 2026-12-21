// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package teammodel

// The team tables carry the Teams add-on's prefix, addon_teams_, as every
// add-on's tables do: the server's migration renames them from their old
// names, whether Teams is linked or not, and Teams takes them over as they
// are.

// TeamTableRenames is each team table's old name and its name now, in the
// order the server's migration renames them. The server keeps a copy of its
// own (app/migrate.go), which a test of the server's holds to this one.
var TeamTableRenames = [][2]string{
	{"teams", "addon_teams_teams"},
	{"team_members", "addon_teams_members"},
	{"team_invitations", "addon_teams_invitations"},
	{"workspace_shares", "addon_teams_workspace_shares"},
	{"team_skill_choices", "addon_teams_skill_choices"},
	{"team_workspaces", "addon_teams_workspaces"},
	{"pano_doc_shares", "addon_teams_pano_doc_shares"},
	{"memory_exclusions", "addon_teams_memory_exclusions"},
	{"team_management_activities", "addon_teams_management_activities"},
	{"team_workspace_git_syncs", "addon_teams_workspace_git_syncs"},
}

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
