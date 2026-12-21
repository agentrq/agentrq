// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package teamparts

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"testing"

	"github.com/agentrq/agentrq/backend/addon"
	entity "github.com/agentrq/agentrq/backend/addons/teams/teamentity"
)

// teamSkills is the team skill controller over workspace 7 of user "u1",
// shared into team workspace 40, Backend of team core: it has skill tdd,
// opted in, with SKILL.md at version 3; any other skill is a miss, wrapped
// as the controller wraps it. err fails every call; homes are the team
// workspaces it lists.
type teamSkills struct {
	err   error
	homes []entity.TeamWorkspaceRef
	calls []string
	saved []entity.SaveWorkspaceTeamSkillFileRequest
}

var tdd = entity.TeamSkill{Skill: entity.Skill{Name: "tdd", Description: "Tests first.", Files: []entity.SkillFile{{Path: "SKILL.md"}, {Path: "notes.md"}}},
	TeamID: 3, TeamWorkspaceID: 40, TeamWorkspaceName: "Backend", On: true}

func (f *teamSkills) find(req entity.WorkspaceTeamSkillRequest) error {
	f.calls = append(f.calls, fmt.Sprintf("%d %s %s %s", req.WorkspaceID, req.UserID, req.Name, req.Path))
	if f.err != nil {
		return f.err
	}
	if req.Name != "tdd" {
		return fmt.Errorf("skill %q: %w", req.Name, addon.ErrNotFound)
	}
	return nil
}

func (f *teamSkills) ListWorkspaceTeamSkills(_ context.Context, req entity.WorkspaceTeamSkillsRequest) (*entity.WorkspaceTeamSkillsResponse, error) {
	f.calls = append(f.calls, fmt.Sprintf("list %d %s %q %v", req.WorkspaceID, req.UserID, req.Query, req.OnlyOn))
	if f.err != nil {
		return nil, f.err
	}
	return &entity.WorkspaceTeamSkillsResponse{Skills: []entity.TeamSkill{tdd}, TeamWorkspaces: f.homes}, nil
}

func (f *teamSkills) GetWorkspaceTeamSkill(_ context.Context, req entity.WorkspaceTeamSkillRequest) (*entity.TeamSkill, error) {
	if err := f.find(req); err != nil {
		return nil, err
	}
	return &tdd, nil
}

func (f *teamSkills) GetWorkspaceTeamSkillFile(_ context.Context, req entity.WorkspaceTeamSkillRequest) (*entity.TeamSkillFileResponse, error) {
	if err := f.find(req); err != nil {
		return nil, err
	}
	return &entity.TeamSkillFileResponse{Skill: tdd, File: entity.SkillFile{Path: req.Path, Content: "# tdd", Version: 3}}, nil
}

func (f *teamSkills) SaveWorkspaceTeamSkillFile(_ context.Context, req entity.SaveWorkspaceTeamSkillFileRequest) (*entity.TeamSkillFileResponse, error) {
	f.saved = append(f.saved, req)
	if err := f.find(entity.WorkspaceTeamSkillRequest{WorkspaceID: req.WorkspaceID, UserID: req.UserID, Name: req.Name, Path: req.Path}); err != nil {
		return nil, err
	}
	return &entity.TeamSkillFileResponse{Skill: tdd, File: entity.SkillFile{Path: req.Path, Version: 4}}, nil
}

func (f *teamSkills) DeleteWorkspaceTeamSkill(_ context.Context, req entity.WorkspaceTeamSkillRequest) (*entity.OptOutTeamSkillResponse, error) {
	if err := f.find(req); err != nil {
		return nil, err
	}
	return &entity.OptOutTeamSkillResponse{Deleted: true}, nil
}

func (f *teamSkills) DeleteWorkspaceTeamSkillFile(_ context.Context, req entity.WorkspaceTeamSkillRequest) (*entity.TeamSkill, error) {
	if err := f.find(req); err != nil {
		return nil, err
	}
	return &tdd, nil
}

func (f *teamSkills) GitFiles(context.Context, int64) ([]addon.SkillFile, error) { return nil, nil }

// A workspace's agent searches, finds, loads, saves and deletes its team
// skills through the controller, each named as its team workspace's, as the
// controller given when the agent runs has them.
func TestAWorkspacesAgentReachesItsTeamSkills(t *testing.T) {
	ctx := context.Background()
	f := &teamSkills{}
	var given TeamSkills
	g := WorkspaceSkills(func() TeamSkills { return given })
	given = f

	want := addon.GroupSkill{Name: "tdd", Description: "Tests first.", GroupID: 40, Group: "Backend", On: true, Files: []string{"SKILL.md", "notes.md"}}
	if got, err := g.Search(ctx, "u1", 7, "test"); err != nil || !reflect.DeepEqual(got, []addon.GroupSkill{want}) {
		t.Errorf("search %+v, %v", got, err)
	}
	if got, err := g.Find(ctx, "u1", 7, "tdd"); err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("find %+v, %v", got, err)
	}
	if content, version, err := g.LoadFile(ctx, "u1", 7, "tdd", "SKILL.md"); err != nil || content != "# tdd" || version != 3 {
		t.Errorf("load %q v%d, %v", content, version, err)
	}
	three := int64(3)
	if version, err := g.SaveFile(ctx, "u1", 7, 40, "tdd", "SKILL.md", "# new", &three); err != nil || version != 4 {
		t.Errorf("save v%d, %v", version, err)
	}
	if want := (entity.SaveWorkspaceTeamSkillFileRequest{WorkspaceID: 7, UserID: "u1", Name: "tdd", Path: "SKILL.md", Content: "# new", Version: &three, TeamWorkspaceID: 40}); len(f.saved) != 1 || !reflect.DeepEqual(f.saved[0], want) {
		t.Errorf("saved %+v", f.saved)
	}
	if err := g.DeleteFile(ctx, "u1", 7, "tdd", "notes.md"); err != nil {
		t.Errorf("delete file: %v", err)
	}
	if gone, err := g.Delete(ctx, "u1", 7, "tdd"); err != nil || !gone {
		t.Errorf("delete: %v, %v", gone, err)
	}
	wantCalls := []string{`list 7 u1 "test" true`, "7 u1 tdd ", "7 u1 tdd SKILL.md", "7 u1 tdd SKILL.md", "7 u1 tdd notes.md", "7 u1 tdd "}
	if !reflect.DeepEqual(f.calls, wantCalls) {
		t.Errorf("calls %q", f.calls)
	}
}

// A skill the workspace does not reach is addon.ErrNotFound itself, not the
// controller's wrapped miss; any other failure is the controller's.
func TestAWorkspacesTeamSkillMissesAndFailures(t *testing.T) {
	ctx := context.Background()
	f := &teamSkills{}
	g := WorkspaceSkills(func() TeamSkills { return f })
	misses := map[string]error{}
	_, misses["find"] = g.Find(ctx, "u1", 7, "gone")
	_, _, misses["load"] = g.LoadFile(ctx, "u1", 7, "gone", "SKILL.md")
	_, misses["save"] = g.SaveFile(ctx, "u1", 7, 40, "gone", "SKILL.md", "x", nil)
	misses["delete file"] = g.DeleteFile(ctx, "u1", 7, "gone", "SKILL.md")
	_, misses["delete"] = g.Delete(ctx, "u1", 7, "gone")
	for op, err := range misses {
		if !errors.Is(err, addon.ErrNotFound) || err.Error() != addon.ErrNotFound.Error() {
			t.Errorf("%s of a skill not reached: %v", op, err)
		}
	}

	boom := errors.New("boom")
	f.err = boom
	fails := map[string]error{}
	_, fails["search"] = g.Search(ctx, "u1", 7, "")
	_, fails["find"] = g.Find(ctx, "u1", 7, "tdd")
	_, _, fails["load"] = g.LoadFile(ctx, "u1", 7, "tdd", "SKILL.md")
	_, fails["save"] = g.SaveFile(ctx, "u1", 7, 40, "tdd", "SKILL.md", "x", nil)
	fails["delete file"] = g.DeleteFile(ctx, "u1", 7, "tdd", "SKILL.md")
	_, fails["delete"] = g.Delete(ctx, "u1", 7, "tdd")
	_, _, fails["home"] = g.Home(ctx, "u1", 7, "new", nil)
	for op, err := range fails {
		if !errors.Is(err, boom) {
			t.Errorf("a failed %s: %v", op, err)
		}
	}
}

// A new skill goes to the team when the workspace is in one team
// workspace, unless the agent keeps it; in two, the agent must name one.
func TestANewSkillsHome(t *testing.T) {
	ctx := context.Background()
	one := []entity.TeamWorkspaceRef{{ID: 40, Name: "Backend", TeamName: "core"}}
	two := append([]entity.TeamWorkspaceRef{{ID: 41, Name: "Infra", TeamName: "ops"}}, one...)
	for name, c := range map[string]struct {
		homes   []entity.TeamWorkspaceRef
		fields  map[string]any
		home    int64
		refusal string
	}{
		"no team workspace keeps it":       {},
		"one team workspace takes it":      {homes: one, home: 40},
		"team false keeps it":              {homes: one, fields: map[string]any{"team": false}},
		"team true with one takes it":      {homes: one, fields: map[string]any{"team": true}, home: 40},
		"a name picks one, in any case":    {homes: two, fields: map[string]any{"teamWorkspace": " backend "}, home: 40},
		"a field of another type is unset": {homes: one, fields: map[string]any{"team": "no", "teamWorkspace": 5}, home: 40},
		"team false and a name conflict":   {homes: one, fields: map[string]any{"team": false, "teamWorkspace": "Backend"}, refusal: "team is false, which keeps the skill the account's, but teamWorkspace names a team workspace; send one or the other"},
		"a name with no team workspace":    {fields: map[string]any{"teamWorkspace": "Backend"}, refusal: `this workspace is not shared into a team workspace, so there is no "Backend" to save skill "new" to; leave teamWorkspace out to keep it the account's`},
		"a name it is not shared into":     {homes: two, fields: map[string]any{"teamWorkspace": "Web"}, refusal: `this workspace is not shared into a team workspace named "Web"; it is shared into "Infra" (team ops), "Backend" (team core)`},
		"team true with no team workspace": {fields: map[string]any{"team": true}, refusal: `this workspace is not shared into a team workspace, so skill "new" cannot be the team's; leave team out to keep it the account's`},
		"two team workspaces and no name":  {homes: two, refusal: `this workspace is shared into 2 team workspaces: "Infra" (team ops), "Backend" (team core). Send teamWorkspace with the one skill "new" belongs to, or team false to keep it the account's`},
	} {
		t.Run(name, func(t *testing.T) {
			f := &teamSkills{homes: c.homes}
			id, group, err := WorkspaceSkills(func() TeamSkills { return f }).Home(ctx, "u1", 7, "new", c.fields)
			if !reflect.DeepEqual(f.calls, []string{`list 7 u1 "" false`}) {
				t.Errorf("calls %q", f.calls)
			}
			var refusal *addon.Refusal
			switch {
			case c.refusal != "":
				if !errors.As(err, &refusal) || refusal.Status != 422 || refusal.Message != c.refusal || id != 0 || group != "" {
					t.Errorf("gave %d %q %v; want refused with %q", id, group, err, c.refusal)
				}
			case c.home != 0:
				if err != nil || id != c.home || group != "Backend" {
					t.Errorf("gave %d %q %v; want team workspace %d", id, group, err, c.home)
				}
			default:
				if err != nil || id != 0 || group != "" {
					t.Errorf("gave %d %q %v; want it the account's", id, group, err)
				}
			}
		})
	}
}
