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
	"time"

	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/addons/teams/teammodel"
	"github.com/agentrq/agentrq/backend/addons/teams/teamrepo"
)

// gitRepo is the Teams add-on's Git Sync rows in memory: workspace 7 is
// opted into team skills of team 3's team workspaces 30 and 31, and of
// team 4's 40; user 2 set team workspace 30's own sync. err fails every
// read and write, and notMember is user 2 no longer in team 3.
type gitRepo struct {
	err       error
	notMember bool
	recorded  []teammodel.TeamWorkspaceGitSync
	asked     []string
}

var updated = time.Date(2026, 4, 2, 10, 0, 0, 0, time.UTC)

func skillRow(id, teamID, teamWorkspaceID int64, name string) teamrepo.SkillRow {
	return teamrepo.SkillRow{Skill: teamrepo.Skill{ID: id, TeamWorkspaceID: teamWorkspaceID, Name: name, UpdatedAt: updated, FileCount: 2, TotalBytes: 40},
		TeamID: teamID, On: true}
}

func (r *gitRepo) ListTeamSharedWorkspaces(_ context.Context, userID int64) ([]int64, error) {
	r.asked = append(r.asked, fmt.Sprintf("workspaces of %d", userID))
	return []int64{7, 8}, r.err
}

func (r *gitRepo) ListWorkspaceTeamSkills(_ context.Context, workspaceID int64, q string, onlyOn bool) ([]teamrepo.SkillRow, error) {
	r.asked = append(r.asked, fmt.Sprintf("skills of %d %q %v", workspaceID, q, onlyOn))
	if r.err != nil {
		return nil, r.err
	}
	return []teamrepo.SkillRow{
		skillRow(100, 3, 30, "deploy"),
		skillRow(101, 3, 31, "deploy"),
		skillRow(102, 4, 40, "deploy"),
		skillRow(103, 3, 31, "review"),
	}, nil
}

func (r *gitRepo) ListTeamWorkspaceGitSyncs(_ context.Context, userID int64) ([]teammodel.TeamWorkspaceGitSync, error) {
	if r.err != nil {
		return nil, r.err
	}
	if userID != 2 {
		return nil, nil
	}
	return []teammodel.TeamWorkspaceGitSync{{ID: 9, TeamID: 3, TeamWorkspaceID: 30, UserID: 2, Provider: "github", Repo: "acme/skills", Branch: "agentrq",
		Digest: "d1", LastSyncedAt: &updated, LastCommit: "c1", LastURL: "https://example.com/c1", LastError: "earlier"}}, nil
}

func (r *gitRepo) ListTeamWorkspaceSkills(_ context.Context, userID, teamID, teamWorkspaceID int64) ([]teamrepo.SkillRow, error) {
	r.asked = append(r.asked, fmt.Sprintf("snapshot of %d %d %d", userID, teamID, teamWorkspaceID))
	if r.notMember {
		return nil, fmt.Errorf("team %d: %w", teamID, addon.ErrNotFound)
	}
	if r.err != nil {
		return nil, r.err
	}
	return []teamrepo.SkillRow{skillRow(100, 3, 30, "deploy"), skillRow(104, 3, 30, "deploy-docs")}, nil
}

func (r *gitRepo) RecordTeamWorkspaceGitSync(_ context.Context, row teammodel.TeamWorkspaceGitSync) error {
	r.recorded = append(r.recorded, row)
	return r.err
}

func (r *gitRepo) ListFailedTeamGitSyncAccounts(context.Context) ([]int64, error) {
	return []int64{2}, r.err
}

func (r *gitRepo) HasFailedTeamGitSync(_ context.Context, userID int64) (bool, error) {
	return userID == 2, r.err
}

// files reads a team skill's files, by id.
func files(_ context.Context, skillID int64) ([]addon.SkillFile, error) {
	if skillID == 0 {
		return nil, errors.New("no skill")
	}
	return []addon.SkillFile{{Path: "SKILL.md", Content: []byte(fmt.Sprint(skillID))}}, nil
}

// skillsOf is each skill's folder, name and id, with its files read.
func skillsOf(t *testing.T, skills []addon.GitSkill) []string {
	t.Helper()
	var out []string
	for _, s := range skills {
		fs, err := s.Files(context.Background())
		if err != nil || len(fs) != 1 || string(fs[0].Content) != fmt.Sprint(s.ID) {
			t.Errorf("%s/%s files %+v, %v", s.Folder, s.Name, fs, err)
		}
		if !s.UpdatedAt.Equal(updated) || s.FileCount != 2 || s.TotalBytes != 40 {
			t.Errorf("%s/%s is %+v", s.Folder, s.Name, s)
		}
		out = append(out, fmt.Sprintf("%s/%s=%d", s.Folder, s.Name, s.ID))
	}
	return out
}

func folder(teamWorkspaceID int64) string { return monoflake.ID(teamWorkspaceID).String() }

// A workspace's push has the team skills it is opted into, each in its
// team workspace's folder; of two team workspaces of one team with a skill
// of one name, the first, while another team's skill of that name is its
// own.
func TestAWorkspacesPushHasItsTeamSkills(t *testing.T) {
	ctx := context.Background()
	r := &gitRepo{}
	g := GitSync(r, files, nil)
	ws, err := g.Workspaces(ctx, 2)
	if err != nil || !reflect.DeepEqual(ws, []int64{7, 8}) {
		t.Fatalf("workspaces %v, %v", ws, err)
	}
	skills, err := g.Skills(ctx, 2, 7)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{folder(30) + "/deploy=100", folder(40) + "/deploy=102", folder(31) + "/review=103"}
	if got := skillsOf(t, skills); !reflect.DeepEqual(got, want) {
		t.Errorf("skills %v, want %v", got, want)
	}
	if !reflect.DeepEqual(r.asked, []string{"workspaces of 2", `skills of 7 "" true`}) {
		t.Errorf("asked %v", r.asked)
	}
}

// A team workspace's own sync is the member's who set it: its target names
// its team and team workspace with the sync's last push, its snapshot is
// the team workspace's skills read as that member, and a push's outcome is
// recorded on it and told by that member and team.
func TestATeamWorkspacesOwnSyncPushesItsSkills(t *testing.T) {
	ctx := context.Background()
	r := &gitRepo{}
	type push struct {
		userID, teamID int64
		outcome        string
	}
	var pushes []push
	g := GitSync(r, files, func(_ context.Context, userID, teamID int64, outcome string) {
		pushes = append(pushes, push{userID, teamID, outcome})
	})

	targets, err := g.Targets(ctx, 2)
	want := []addon.GitTarget{{ID: 9, Group: 3, Scope: 30, UserID: 2, Provider: "github", Repo: "acme/skills", Branch: "agentrq",
		ClaimID: folder(30), Description: gitDescription, Message: gitMessage,
		Digest: "d1", LastSyncedAt: &updated, LastCommit: "c1", LastURL: "https://example.com/c1", LastError: "earlier"}}
	if err != nil || !reflect.DeepEqual(targets, want) {
		t.Fatalf("targets %+v, %v", targets, err)
	}
	if none, err := g.Targets(ctx, 5); err != nil || len(none) != 0 {
		t.Errorf("an account with none: %+v, %v", none, err)
	}

	tg := targets[0]
	snap, err := g.Snapshot(ctx, tg)
	if err != nil {
		t.Fatal(err)
	}
	if got := skillsOf(t, snap); !reflect.DeepEqual(got, []string{folder(30) + "/deploy=100", folder(30) + "/deploy-docs=104"}) {
		t.Errorf("snapshot %v", got)
	}
	if !reflect.DeepEqual(r.asked, []string{"snapshot of 2 3 30"}) {
		t.Errorf("asked %v", r.asked)
	}

	at := updated.Add(time.Hour)
	tg.Digest, tg.LastSyncedAt, tg.LastCommit, tg.LastURL, tg.LastError = "d2", &at, "c2", "https://example.com/c2", ""
	if err := g.Record(ctx, tg); err != nil {
		t.Fatal(err)
	}
	wantRow := teammodel.TeamWorkspaceGitSync{ID: 9, TeamID: 3, TeamWorkspaceID: 30, UserID: 2, Provider: "github", Repo: "acme/skills", Branch: "agentrq",
		Digest: "d2", LastSyncedAt: &at, LastCommit: "c2", LastURL: "https://example.com/c2"}
	if !reflect.DeepEqual(r.recorded, []teammodel.TeamWorkspaceGitSync{wantRow}) {
		t.Errorf("recorded %+v", r.recorded)
	}
	g.Pushed(ctx, tg, addon.GitPushSuccess)
	if !reflect.DeepEqual(pushes, []push{{2, 3, addon.GitPushSuccess}}) {
		t.Errorf("pushes %+v", pushes)
	}
}

// A sync whose last push failed is retried: the accounts with one, and
// whether an account has one, are the repository's.
func TestATeamWorkspacesFailedSyncsAreTheRepositorys(t *testing.T) {
	ctx := context.Background()
	g := GitSync(&gitRepo{}, files, nil)
	if ids, err := g.Failed(ctx); err != nil || !reflect.DeepEqual(ids, []int64{2}) {
		t.Errorf("failed %v, %v", ids, err)
	}
	if has, err := g.HasFailed(ctx, 2); err != nil || !has {
		t.Errorf("user 2: %v, %v", has, err)
	}
	if has, err := g.HasFailed(ctx, 5); err != nil || has {
		t.Errorf("user 5: %v, %v", has, err)
	}
}

// A team workspace's sync set by a member who left the team is refused,
// saying to save it again; any other failed read or write is the push's.
func TestATeamWorkspacesSyncFailures(t *testing.T) {
	ctx := context.Background()
	tg := addon.GitTarget{ID: 9, Group: 3, Scope: 30, UserID: 2}

	var refusal *addon.Refusal
	if _, err := GitSync(&gitRepo{notMember: true}, files, nil).Snapshot(ctx, tg); !errors.As(err, &refusal) || refusal.Status != 422 || refusal.Message != gitNotMember {
		t.Errorf("a member who left: %v", err)
	}

	boom := errors.New("boom")
	g := GitSync(&gitRepo{err: boom}, files, nil)
	if _, err := g.Skills(ctx, 2, 7); !errors.Is(err, boom) {
		t.Errorf("a workspace's skills: %v", err)
	}
	if _, err := g.Targets(ctx, 2); !errors.Is(err, boom) {
		t.Errorf("targets: %v", err)
	}
	if _, err := g.Snapshot(ctx, tg); !errors.Is(err, boom) {
		t.Errorf("a snapshot: %v", err)
	}
	if err := g.Record(ctx, tg); !errors.Is(err, boom) {
		t.Errorf("a record: %v", err)
	}
	skill := gitSkill(skillRow(0, 3, 30, "gone"), files)
	if _, err := skill.Files(ctx); err == nil {
		t.Error("a skill whose files are unread read them")
	}
}
