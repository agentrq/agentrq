// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package teamparts

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/agentrq/agentrq/backend/addon"
	entity "github.com/agentrq/agentrq/backend/addons/teams/teamentity"
)

// TeamSkills is the part of the team skill controller a workspace's team
// skills go through.
type TeamSkills interface {
	ListWorkspaceTeamSkills(ctx context.Context, req entity.WorkspaceTeamSkillsRequest) (*entity.WorkspaceTeamSkillsResponse, error)
	GetWorkspaceTeamSkill(ctx context.Context, req entity.WorkspaceTeamSkillRequest) (*entity.TeamSkill, error)
	GetWorkspaceTeamSkillFile(ctx context.Context, req entity.WorkspaceTeamSkillRequest) (*entity.TeamSkillFileResponse, error)
	SaveWorkspaceTeamSkillFile(ctx context.Context, req entity.SaveWorkspaceTeamSkillFileRequest) (*entity.TeamSkillFileResponse, error)
	DeleteWorkspaceTeamSkill(ctx context.Context, req entity.WorkspaceTeamSkillRequest) (*entity.OptOutTeamSkillResponse, error)
	DeleteWorkspaceTeamSkillFile(ctx context.Context, req entity.WorkspaceTeamSkillRequest) (*entity.TeamSkill, error)
	GitFiles(ctx context.Context, skillID int64) ([]addon.SkillFile, error)
}

// The skills tool's save fields that place a new skill in a team workspace.
const (
	teamField          = "team"
	teamWorkspaceField = "teamWorkspace"
)

// WorkspaceSkills are the team skills of the team workspaces a workspace is
// shared into, for its agent, through the controller skills gives when one
// runs: it is made after the parts. A skill's group is its team workspace.
// A refusal is the controller's, as the REST API words it.
func WorkspaceSkills(skills func() TeamSkills) *addon.WorkspaceSkills {
	return &addon.WorkspaceSkills{
		Search: func(ctx context.Context, userID string, workspaceID int64, q string) ([]addon.GroupSkill, error) {
			rs, err := skills().ListWorkspaceTeamSkills(ctx, entity.WorkspaceTeamSkillsRequest{WorkspaceID: workspaceID, UserID: userID, Query: q, OnlyOn: true})
			if err != nil {
				return nil, err
			}
			out := make([]addon.GroupSkill, len(rs.Skills))
			for i, t := range rs.Skills {
				out[i] = groupSkill(t)
			}
			return out, nil
		},
		Find: func(ctx context.Context, userID string, workspaceID int64, name string) (addon.GroupSkill, error) {
			t, err := skills().GetWorkspaceTeamSkill(ctx, entity.WorkspaceTeamSkillRequest{WorkspaceID: workspaceID, UserID: userID, Name: name})
			if err != nil {
				return addon.GroupSkill{}, notFound(err)
			}
			return groupSkill(*t), nil
		},
		LoadFile: func(ctx context.Context, userID string, workspaceID int64, name, path string) (string, int64, error) {
			rs, err := skills().GetWorkspaceTeamSkillFile(ctx, entity.WorkspaceTeamSkillRequest{WorkspaceID: workspaceID, UserID: userID, Name: name, Path: path})
			if err != nil {
				return "", 0, notFound(err)
			}
			return rs.File.Content, rs.File.Version, nil
		},
		SaveFile: func(ctx context.Context, userID string, workspaceID, groupID int64, name, path, content string, version *int64) (int64, error) {
			rs, err := skills().SaveWorkspaceTeamSkillFile(ctx, entity.SaveWorkspaceTeamSkillFileRequest{WorkspaceID: workspaceID, UserID: userID,
				Name: name, Path: path, Content: content, Version: version, TeamWorkspaceID: groupID})
			if err != nil {
				return 0, notFound(err)
			}
			return rs.File.Version, nil
		},
		DeleteFile: func(ctx context.Context, userID string, workspaceID int64, name, path string) error {
			_, err := skills().DeleteWorkspaceTeamSkillFile(ctx, entity.WorkspaceTeamSkillRequest{WorkspaceID: workspaceID, UserID: userID, Name: name, Path: path})
			return notFound(err)
		},
		Delete: func(ctx context.Context, userID string, workspaceID int64, name string) (bool, error) {
			rs, err := skills().DeleteWorkspaceTeamSkill(ctx, entity.WorkspaceTeamSkillRequest{WorkspaceID: workspaceID, UserID: userID, Name: name})
			if err != nil {
				return false, notFound(err)
			}
			return rs.Deleted, nil
		},
		Home: func(ctx context.Context, userID string, workspaceID int64, name string, fields map[string]any) (int64, string, error) {
			rs, err := skills().ListWorkspaceTeamSkills(ctx, entity.WorkspaceTeamSkillsRequest{WorkspaceID: workspaceID, UserID: userID})
			if err != nil {
				return 0, "", err
			}
			team, asked := fields[teamField].(bool)
			var to *bool
			if asked {
				to = &team
			}
			teamWorkspace, _ := fields[teamWorkspaceField].(string)
			return newSkillHome(rs.TeamWorkspaces, name, to, teamWorkspace)
		},
		SaveFields: []addon.SkillField{
			{Name: teamField, Bool: true, Description: "For a new skill only. A new skill in a workspace shared into a team workspace is the team's, for every teammate's agent to use and improve; false keeps it this account's."},
			{Name: teamWorkspaceField, Description: "For a new skill only: the team workspace it belongs to, by name. Needed when this workspace is shared into more than one."},
		},
		Texts: addon.SkillTexts{
			Listed: func(group string) string { return fmt.Sprintf(" (team workspace %s)", group) },
			Loaded: func(group string, version int64) string {
				return fmt.Sprintf("\n\n---\nThis skill is your team's, in team workspace %s: this file is version %d. Send \"version\": %d with skills save to change it.", group, version, version)
			},
			Saved: func(uri string, size int, group string, version int64) string {
				return fmt.Sprintf("Saved %s (%d bytes) in team workspace %s, version %d.", uri, size, group, version)
			},
			Left: func(uri, group string, gone bool) string {
				if gone {
					return fmt.Sprintf("This workspace is opted out of %s, the team's skill in team workspace %s, and as no workspace was opted into it any more, it is deleted.", uri, group)
				}
				return fmt.Sprintf("This workspace is opted out of %s, the team's skill in team workspace %s; the workspaces still opted in keep it. The human can opt this workspace back in from its Skills tab.", uri, group)
			},
			Hidden: func(name, group string) string {
				return fmt.Sprintf("skill %q is the team's, in team workspace %q, and this workspace is opted out of it, so this agent cannot use or change it; ask the human to opt this workspace in from its Skills tab, or choose another name", name, group)
			},
			Save:    ", except in a workspace shared into a team workspace, where it is the team's unless team is false. A team skill's file is replaced only on the version load showed.",
			Version: "The version skills load showed for this file. Needed to replace a file of a skill shared with your team, so nobody's change is lost; leave it out to add a new file.",
		},
	}
}

func groupSkill(t entity.TeamSkill) addon.GroupSkill {
	g := addon.GroupSkill{Name: t.Name, Description: t.Description, GroupID: t.TeamWorkspaceID, Group: t.TeamWorkspaceName, On: t.On}
	for _, f := range t.Files {
		g.Files = append(g.Files, f.Path)
	}
	return g
}

// notFound is err with a miss as addon.ErrNotFound.
func notFound(err error) error {
	if errors.Is(err, addon.ErrNotFound) {
		return addon.ErrNotFound
	}
	return err
}

// newSkillHome is the team workspace a new skill goes to, 0 for the
// account. It goes to the team when the workspace is shared into a team
// workspace, unless the agent asked to keep it; into two or more, the agent
// must name one.
func newSkillHome(homes []entity.TeamWorkspaceRef, name string, team *bool, teamWorkspace string) (int64, string, error) {
	if team != nil && !*team {
		if teamWorkspace != "" {
			return 0, "", &addon.Refusal{Status: 422, Message: "team is false, which keeps the skill the account's, but teamWorkspace names a team workspace; send one or the other"}
		}
		return 0, "", nil
	}
	names := make([]string, len(homes))
	for i, tw := range homes {
		names[i] = fmt.Sprintf("%q (team %s)", tw.Name, tw.TeamName)
		if teamWorkspace != "" && strings.EqualFold(strings.TrimSpace(tw.Name), strings.TrimSpace(teamWorkspace)) {
			return tw.ID, tw.Name, nil
		}
	}
	switch {
	case teamWorkspace != "" && len(names) == 0:
		return 0, "", &addon.Refusal{Status: 422, Message: fmt.Sprintf("this workspace is not shared into a team workspace, so there is no %q to save skill %q to; leave teamWorkspace out to keep it the account's", teamWorkspace, name)}
	case teamWorkspace != "":
		return 0, "", &addon.Refusal{Status: 422, Message: fmt.Sprintf("this workspace is not shared into a team workspace named %q; it is shared into %s", teamWorkspace, strings.Join(names, ", "))}
	case len(names) == 0 && team != nil:
		return 0, "", &addon.Refusal{Status: 422, Message: fmt.Sprintf("this workspace is not shared into a team workspace, so skill %q cannot be the team's; leave team out to keep it the account's", name)}
	case len(names) == 0:
		return 0, "", nil
	case len(names) == 1:
		return homes[0].ID, homes[0].Name, nil
	}
	return 0, "", &addon.Refusal{Status: 422, Message: fmt.Sprintf("this workspace is shared into %d team workspaces: %s. Send teamWorkspace with the one skill %q belongs to, or team false to keep it the account's", len(names), strings.Join(names, ", "), name)}
}
