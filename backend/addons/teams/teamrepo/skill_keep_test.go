// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package teamrepo

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/addons/teams/teammodel"
)

// keepPlan is what the people losing team skills keep, as the server's
// account skill rows: a plan as the Teams add-on's KeepTeamSkills makes it,
// through the host's account skills. The zero value keeps nothing.
type keepPlan struct {
	// Kept is every team skill kept, by workspace, with its SkillFileSums.
	Kept map[KeptSkill]string
	// Names is every account skill name the plan relied on, with its
	// skill's sums as accountSkills reads them, or "" for a name the account
	// did not have.
	Names map[OwnSkillName]string
	// Skills and Files are the new account skills, their blobs written.
	Skills []ownSkillRow
	Files  []accountSkillFileRow
	// On turns each kept skill, new or the account's own, on in its workspace.
	On []workspaceSkillRow
}

// keptCopy is a new account skill of a keepPlan, with its files.
type keptCopy struct {
	skill ownSkillRow
	files []accountSkillFileRow
}

// keepStep is KeepStep of the shares sel names keeping plan, over
// accountSkills, as the server's host gives them.
func keepStep(sel SkillsLeaving, plan keepPlan) func(tx *gorm.DB, at time.Time) error {
	c := SkillCopies{Kept: plan.Kept, Names: plan.Names}
	files := map[int64][]accountSkillFileRow{}
	for _, f := range plan.Files {
		files[f.SkillID] = append(files[f.SkillID], f)
	}
	for _, s := range plan.Skills {
		c.Skills = append(c.Skills, addon.WrittenSkill{ID: s.ID, Rows: keptCopy{skill: s, files: files[s.ID]}})
	}
	ids := map[KeepOn]int64{}
	for _, on := range plan.On {
		k := KeepOn{UserID: on.UserID, SkillID: on.SkillID, WorkspaceID: on.WorkspaceID}
		c.On, ids[k] = append(c.On, k), on.ID
	}
	return KeepStep(sel, c, accountSkills(ids))
}

// accountSkills are the host's account skills over the server's skills,
// skill_files and workspace_skills tables, as far as KeepStep uses them: a
// skill's sums are "link" for a link to a teammate's skill, "+" and its
// SkillFileSums otherwise; a name the account has is ErrSkillNameTaken; a
// skill on already stays on. ids are the rows' ids for the skills turned
// on.
func accountSkills(ids map[KeepOn]int64) addon.AccountSkills {
	return addon.AccountSkills{
		Sums: func(tx *gorm.DB, userID int64, name string) (string, error) {
			var own []ownSkillRow
			if err := tx.Where("user_id = ? AND workspace_id = ? AND team_workspace_id = ? AND name = ?", userID, 0, 0, name).Limit(1).Find(&own).Error; err != nil {
				return "", err
			}
			if len(own) == 0 {
				return "", nil
			}
			var rows []accountSkillFileRow
			if err := tx.Where("skill_id = ?", own[0].ID).Find(&rows).Error; err != nil {
				return "", err
			}
			if own[0].LinkedSkillID != 0 {
				return "link", nil
			}
			files := make([]SkillFile, len(rows))
			for i, f := range rows {
				files[i] = SkillFile(f)
			}
			return "+" + SkillFileSums(files), nil
		},
		Create: func(tx *gorm.DB, w addon.WrittenSkill) error {
			rows := w.Rows.(keptCopy)
			if err := tx.Create(&[]ownSkillRow{rows.skill}).Error; err != nil {
				if errors.Is(err, gorm.ErrDuplicatedKey) {
					return addon.ErrSkillNameTaken
				}
				return err
			}
			if len(rows.files) == 0 {
				return nil
			}
			return tx.Create(&rows.files).Error
		},
		TurnOn: func(tx *gorm.DB, userID, skillID, workspaceID int64) error {
			k := KeepOn{UserID: userID, SkillID: skillID, WorkspaceID: workspaceID}
			on := []workspaceSkillRow{{ID: ids[k], UserID: userID, SkillID: skillID, WorkspaceID: workspaceID}}
			return tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&on).Error
		},
	}
}

// keptOf is keepPlan.Kept as the rows are now.
func keptOf(t *testing.T, db *gorm.DB, r *Repo, sel SkillsLeaving) map[KeptSkill]string {
	t.Helper()
	rows, err := r.ListSkillsToKeep(context.Background(), sel)
	if err != nil {
		t.Fatal(err)
	}
	out := map[KeptSkill]string{}
	for _, s := range rows {
		var files []SkillFile
		db.Where("skill_id = ?", s.ID).Find(&files)
		out[KeptSkill{WorkspaceID: s.KeepWorkspaceID, SkillID: s.ID}] = SkillFileSums(files)
	}
	return out
}

// alicesCopy is Alice keeping deploy as a copy of her own, on in 100, and
// review as nothing: a plan as KeepTeamSkills would make it.
func alicesCopy(t *testing.T, db *gorm.DB, r *Repo, sel SkillsLeaving) keepPlan {
	return keepPlan{
		Kept:   keptOf(t, db, r, sel),
		Names:  map[OwnSkillName]string{{UserID: tsAlice, Name: "deploy"}: ""},
		Skills: []ownSkillRow{{ID: 900, UserID: tsAlice, Name: "deploy", SourceType: "manual", CreatedAt: teamT0, UpdatedAt: teamT0, FileCount: 1}},
		Files:  []accountSkillFileRow{{ID: 9001, SkillID: 900, Path: "SKILL.md", StorageID: "u-deploy", Version: 1, CreatedAt: teamT0, UpdatedAt: teamT0}},
		On:     []workspaceSkillRow{{ID: 9002, UserID: tsAlice, SkillID: 900, WorkspaceID: 100, CreatedAt: teamT0}},
	}
}

func keepNames(rows []SkillToKeep) string {
	out := make([]string, len(rows))
	for i, s := range rows {
		out[i] = fmt.Sprintf("%s@%d/%d", s.Name, s.KeepWorkspaceID, s.KeepUserID)
	}
	return strings.Join(out, " ")
}

// The skills kept are those the ending shares' workspaces are opted into
// while not archived; each workspace's choices go with its share, and a
// plan that no longer holds is refused before anything is written.
func TestKeepingTeamSkills(t *testing.T) {
	ctx := context.Background()
	forEachTeamDB(t, func(t *testing.T, db *gorm.DB, r *Repo) {
		seedTeamSkills(t, db)
		db.Create(&teammodel.TeamSkillChoice{ID: 90, SkillID: tsReview, WorkspaceID: 200, UserID: tsBob, Off: true})
		db.Create(&teammodel.TeamSkillChoice{ID: 91, SkillID: tsStyle, WorkspaceID: 201, UserID: tsBob})
		for _, c := range []struct {
			sel  SkillsLeaving
			want string
		}{
			{SkillsLeaving{TeamID: 1, UserID: tsAlice}, "deploy@100/10 review@100/10"},
			{SkillsLeaving{TeamID: 1, WorkspaceID: 200}, "deploy@200/11"},
			{SkillsLeaving{TeamID: 1}, "deploy@100/10 review@100/10 deploy@200/11 style@201/11"},
			{SkillsLeaving{TeamID: 2, UserID: tsAlice}, ""},
		} {
			rows, err := r.ListSkillsToKeep(ctx, c.sel)
			if got := keepNames(rows); err != nil || got != c.want {
				t.Errorf("keeping %+v: %q %v, want %q", c.sel, got, err, c.want)
			}
		}

		sel := SkillsLeaving{TeamID: 1, UserID: tsAlice}
		staleKept := alicesCopy(t, db, r, sel)
		staleKept.Kept[KeptSkill{WorkspaceID: 100, SkillID: tsDeploy}] = "changed"
		staleName := alicesCopy(t, db, r, sel)
		staleName.Names[OwnSkillName{UserID: tsAlice, Name: "review"}] = "+"
		db.Create(&ownSkillRow{ID: 950, UserID: tsAlice, Name: "taken", SourceType: "manual"})
		unread := alicesCopy(t, db, r, sel)
		unread.Skills[0].Name = "taken"
		for name, plan := range map[string]keepPlan{"a team skill changed": staleKept, "a name changed": staleName, "a name the plan never read": unread} {
			if _, _, _, err := r.RemoveTeamMember(ctx, 1, tsAlice, tsAlice, teamVersion(db, 1), act(), 0, keepStep(SkillsLeaving{TeamID: 1, UserID: tsAlice}, plan)); !errors.Is(err, ErrSkillsChanged) {
				t.Errorf("%s: %v, want ErrSkillsChanged", name, err)
			}
		}
		if skillExists(db, 900) {
			t.Error("a refused plan left its copy")
		}

		// Alice opted out of review in 100: she leaves with deploy only.
		db.Create(&teammodel.TeamSkillChoice{ID: 92, SkillID: tsReview, WorkspaceID: 100, UserID: tsAlice, Off: true})
		plan := alicesCopy(t, db, r, sel)
		if len(plan.Kept) != 1 {
			t.Fatalf("Alice keeps %v", plan.Kept)
		}
		if _, _, _, err := r.RemoveTeamMember(ctx, 1, tsAlice, tsAlice, teamVersion(db, 1), act(), 0, keepStep(SkillsLeaving{TeamID: 1, UserID: tsAlice}, plan)); err != nil {
			t.Fatal(err)
		}
		var on []int64
		db.Model(&workspaceSkillRow{}).Where("skill_id = ?", 900).Pluck("workspace_id", &on)
		if !skillExists(db, 900) || !slices.Equal(on, []int64{100}) {
			t.Errorf("Alice's copy exists %v, on in %v; want on in 100", skillExists(db, 900), on)
		}
		if got := choices(db); got != "501@200:false 520@201:true" {
			t.Errorf("choices after Alice left: %q", got)
		}

		// Bob unshares 201, then the team goes: its skills, files and
		// choices with it, and their blobs to purge; team 2's stay.
		bob := SkillsLeaving{TeamID: 1, WorkspaceID: 201}
		if _, err := r.DeleteWorkspaceShare(ctx, 201, 1, tsBob, teamVersion(db, 1), act(), keepStep(bob, keepPlan{Kept: keptOf(t, db, r, bob)})); err != nil {
			t.Fatal(err)
		}
		if got := choices(db); got != "501@200:false" {
			t.Errorf("choices after Bob unshared 201: %q", got)
		}
		all := SkillsLeaving{TeamID: 1}
		blobs, err := r.DeleteTeam(ctx, 1, tsBob, teamVersion(db, 1), act(), keepStep(all, keepPlan{Kept: keptOf(t, db, r, all)}))
		if err != nil {
			t.Fatal(err)
		}
		slices.Sort(blobs)
		if !slices.Equal(blobs, []string{"t-500-skill", "t-501-skill", "t-520-skill"}) {
			t.Errorf("the team's blobs to purge are %v", blobs)
		}
		var left []int64
		db.Model(&Skill{}).Pluck("id", &left)
		if !slices.Equal(left, []int64{tsOps}) || choices(db) != "" {
			t.Errorf("after the team went, team skills %v and choices %q stay", left, choices(db))
		}
	})
}

// A skill's sums are its files' set, whatever their order.
func TestSkillSums(t *testing.T) {
	a := []SkillFile{{Path: "b.md", SHA256: "2"}, {Path: "SKILL.md", SHA256: "1"}}
	b := []SkillFile{{Path: "SKILL.md", SHA256: "1"}, {Path: "b.md", SHA256: "2"}}
	if SkillFileSums(a) != SkillFileSums(b) || SkillFileSums(a) == SkillFileSums(b[:1]) {
		t.Error("the sums depend on the files' order, or not on their set")
	}
}

// Each statement of a change that ends shares fails it, with nothing kept
// and nothing of the team's gone.
func TestKeepingTeamSkillsFailsWithItsStatements(t *testing.T) {
	ctx := context.Background()
	leave := func(t *testing.T, db *gorm.DB, r *Repo, plan keepPlan) error {
		_, _, _, err := r.RemoveTeamMember(ctx, 1, tsAlice, tsAlice, teamVersion(db, 1), act(), 0, keepStep(SkillsLeaving{TeamID: 1, UserID: tsAlice}, plan))
		return err
	}
	dropTeam := func(t *testing.T, db *gorm.DB, r *Repo, _ keepPlan) error {
		_, err := r.DeleteTeam(ctx, 1, tsAlice, teamVersion(db, 1), act(), keepStep(SkillsLeaving{TeamID: 1}, keepPlan{Kept: keptOf(t, db, r, SkillsLeaving{TeamID: 1})}))
		return err
	}
	for _, c := range []struct {
		name, kind, table string
		skip              int
		run               func(t *testing.T, db *gorm.DB, r *Repo, plan keepPlan) error
	}{
		{"holding the team workspaces", "raw", "", 1, leave},
		{"listing what is kept", "row", "sh", 0, leave},
		{"reading the kept files", "query", "addon_teams_skill_files", 0, leave},
		{"reading a name", "query", "skills", 0, leave},
		{"reading an own skill's files", "query", "skill_files", 0, func(t *testing.T, db *gorm.DB, r *Repo, plan keepPlan) error {
			db.Create(&ownSkillRow{ID: 950, UserID: tsAlice, Name: "deploy", SourceType: "manual"})
			plan.Names[OwnSkillName{UserID: tsAlice, Name: "deploy"}] = "+"
			return leave(t, db, r, plan)
		}},
		{"writing the copies", "create", "skills", 0, leave},
		{"writing their files", "create", "skill_files", 0, leave},
		{"turning them on", "create", "workspace_skills", 0, leave},
		{"listing the shares that end", "query", "addon_teams_workspace_shares", 0, leave},
		{"dropping the choices", "delete", "addon_teams_skill_choices", 0, leave},
		{"dropping an unshared workspace's choices", "delete", "addon_teams_skill_choices", 0, func(t *testing.T, db *gorm.DB, r *Repo, _ keepPlan) error {
			_, err := r.DeleteWorkspaceShare(ctx, 100, 1, tsAlice, teamVersion(db, 1), act(), keepStep(SkillsLeaving{TeamID: 1, WorkspaceID: 100}, keepPlan{Kept: keptOf(t, db, r, SkillsLeaving{TeamID: 1, WorkspaceID: 100})}))
			return err
		}},
		{"holding the team workspaces to unshare", "raw", "", 1, func(t *testing.T, db *gorm.DB, r *Repo, _ keepPlan) error {
			_, err := deleteWorkspaceShare(ctx, r, 100, 1, tsAlice, teamVersion(db, 1), act())
			return err
		}},
		{"holding the team workspaces to delete", "raw", "", 1, dropTeam},
		{"listing the team's blobs", "query", "addon_teams_skill_files", 1, dropTeam},
		{"deleting the team's choices", "delete", "addon_teams_skill_choices", 0, dropTeam},
		{"deleting the team's files", "delete", "addon_teams_skill_files", 0, dropTeam},
		{"deleting the team's skills", "delete", "addon_teams_skills", 0, dropTeam},
	} {
		t.Run(c.name, func(t *testing.T) {
			forEachTeamDB(t, func(t *testing.T, db *gorm.DB, r *Repo) {
				seedTeamSkills(t, db)
				db.Create(&teammodel.TeamSkillChoice{ID: 99, SkillID: tsStyle, WorkspaceID: 201, UserID: tsBob})
				db.Create(&teammodel.TeamSkillChoice{ID: 98, SkillID: tsReview, WorkspaceID: 100, UserID: tsAlice})
				plan := alicesCopy(t, db, r, SkillsLeaving{TeamID: 1, UserID: tsAlice})
				state := func() string {
					var skills, teamSkills, shares, choices int64
					db.Raw("SELECT COUNT(*) FROM skills").Scan(&skills)
					db.Raw("SELECT COUNT(*) FROM addon_teams_skills").Scan(&teamSkills)
					db.Raw("SELECT COUNT(*) FROM addon_teams_workspace_shares").Scan(&shares)
					db.Raw("SELECT COUNT(*) FROM addon_teams_skill_choices").Scan(&choices)
					return fmt.Sprintf("%d skills, %d team skills, %d shares, %d choices", skills, teamSkills, shares, choices)
				}
				before := state()
				failTeamStatement(t, db, c.kind, c.table, c.skip)
				if err := c.run(t, db, r, plan); !errors.Is(err, errTeamDB) {
					t.Errorf("failing %s %s gave %v", c.kind, c.table, err)
				}
				if after := state(); after != before && !strings.HasPrefix(c.name, "reading an own") {
					t.Errorf("a failed change left %s, was %s", after, before)
				}
			})
		})
	}
}
