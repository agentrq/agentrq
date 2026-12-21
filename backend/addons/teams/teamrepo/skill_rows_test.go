// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package teamrepo

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"gorm.io/gorm"

	"github.com/agentrq/agentrq/backend/addon"
)

// Every statement writing a team skill's row or files that fails fails the
// change, and leaves the skills and their files as they were.
func TestTeamSkillWritesFailWithTheirStatements(t *testing.T) {
	ctx := context.Background()
	deploy := Skill{ID: tsDeploy, Name: "deploy", SourceType: "manual", UpdatedAt: teamT0}
	create := func(r *Repo) error {
		s, files := newTeamSkill(700, tsBackend, "lint")
		_, _, err := r.CreateTeamSkill(ctx, asMember(tsAlice, 1), s, files, 0)
		return err
	}
	replace := func(r *Repo) error {
		_, files := newTeamSkill(tsDeploy, tsBackend, "deploy")
		_, _, err := r.ReplaceTeamSkill(ctx, asMember(tsAlice, 1), deploy, files)
		return err
	}
	upsert := func(path string) func(r *Repo) error {
		return func(r *Repo) error {
			f := SkillFile{ID: testIDs(), Path: path, StorageID: "t-new", SizeBytes: 3, UpdatedAt: teamT0}
			_, _, _, err := r.UpsertTeamSkillFile(ctx, asMember(tsAlice, 1), deploy, f, nil)
			return err
		}
	}
	deleteFile := func(r *Repo) error {
		_, _, err := r.DeleteTeamSkillFile(ctx, asMember(tsAlice, 1), deploy, "SKILL.md")
		return err
	}
	deleteSkill := func(r *Repo) error {
		_, _, err := r.DeleteTeamSkill(ctx, asMember(tsAlice, 1), tsDeploy)
		return err
	}
	give := func(r *Repo) error {
		_, _, err := r.GiveSkillToTeam(ctx, fromWorkspace(100), deleteAccountSkill, tsAlice, 800, tsBackend, []SkillFile{{ID: 8001, Path: "SKILL.md", StorageID: "t-lint"}}, 0)
		return err
	}
	for _, c := range []struct {
		name, kind, table string
		skip              int
		run               func(r *Repo) error
	}{
		{"saving a new skill's row", "update", "addon_teams_skills", 0, create},
		{"reading the files a skill had", "query", "addon_teams_skill_files", 0, create},
		{"dropping the files a skill had", "delete", "addon_teams_skill_files", 0, create},
		{"counting a new skill's files", "row", "addon_teams_skill_files", 0, create},
		{"counting a replaced skill's files", "row", "addon_teams_skill_files", 0, replace},
		{"saving the skill a new file is in", "update", "addon_teams_skills", 0, upsert("notes.md")},
		{"reading the file written", "query", "addon_teams_skill_files", 0, upsert("notes.md")},
		{"adding a new file", "create", "addon_teams_skill_files", 0, upsert("notes.md")},
		{"rewriting a file", "update", "addon_teams_skill_files", 0, upsert("SKILL.md")},
		{"reading the file deleted", "query", "addon_teams_skill_files", 0, deleteFile},
		{"deleting a file", "delete", "addon_teams_skill_files", 0, deleteFile},
		{"saving the skill a file left", "update", "addon_teams_skills", 0, deleteFile},
		{"reading a deleted skill's files", "query", "addon_teams_skill_files", 0, deleteSkill},
		{"deleting a skill's row", "delete", "addon_teams_skills", 0, deleteSkill},
		{"counting a given skill's files", "row", "addon_teams_skill_files", 0, give},
	} {
		t.Run(c.name, func(t *testing.T) {
			forEachTeamDB(t, func(t *testing.T, db *gorm.DB, r *Repo) {
				seedTeamSkills(t, db)
				db.Create(&ownSkillRow{ID: 800, UserID: tsAlice, Name: "lint", SourceType: "manual"})
				db.Create(&accountSkillFileRow{ID: 8001, SkillID: 800, Path: "SKILL.md", StorageID: "u-lint"})
				state := func() string {
					var skills, files, own int64
					var versions string
					db.Raw("SELECT COUNT(*) FROM addon_teams_skills").Scan(&skills)
					db.Raw("SELECT COUNT(*) FROM addon_teams_skill_files").Scan(&files)
					db.Raw("SELECT COUNT(*) FROM skills").Scan(&own)
					db.Raw("SELECT COALESCE(SUM(version), 0) || '/' || COALESCE(MAX(storage_id), '') FROM addon_teams_skill_files").Scan(&versions)
					return fmt.Sprintf("%d team skills, %d files at %s, %d account skills", skills, files, versions, own)
				}
				before := state()
				failTeamStatement(t, db, c.kind, c.table, c.skip)
				if err := c.run(r); !errors.Is(err, errTeamDB) {
					t.Errorf("failing %s %s gave %v", c.kind, c.table, err)
				}
				if after := state(); after != before {
					t.Errorf("a failed change left %s, was %s", after, before)
				}
			})
		})
	}
}

// A file written on a version that is not there is a version conflict: a
// new path is version 0, and a write expecting another finds it taken.
func TestANewTeamSkillFileExpectsNoVersion(t *testing.T) {
	forEachTeamDB(t, func(t *testing.T, db *gorm.DB, r *Repo) {
		seedTeamSkills(t, db)
		deploy := Skill{ID: tsDeploy, Name: "deploy", SourceType: "manual", UpdatedAt: teamT0}
		f := SkillFile{ID: testIDs(), Path: "notes.md", StorageID: "t-notes", UpdatedAt: teamT0}
		if _, _, _, err := r.UpsertTeamSkillFile(context.Background(), asMember(tsAlice, 1), deploy, f, new(int64(3))); !errors.Is(err, addon.ErrVersionConflict) {
			t.Errorf("writing a new file on version 3: %v", err)
		}
		if countTeamRows(db, &SkillFile{}, "path = ?", "notes.md") != 0 {
			t.Error("the refused write stored the file")
		}
	})
}

// whileWriting runs change inside the transaction of the first statement of
// kind on table, just before it, as a change racing it would land.
func whileWriting(t *testing.T, db *gorm.DB, kind, table, change string) {
	t.Helper()
	ran := false
	race := func(tx *gorm.DB) {
		if tx.Statement.Table != table || ran {
			return
		}
		ran = true
		if err := tx.Session(&gorm.Session{NewDB: true}).Exec(change).Error; err != nil {
			t.Errorf("racing change: %v", err)
		}
	}
	var err error
	switch kind {
	case "update":
		err = db.Callback().Update().Before("gorm:update").Register("test:race", race)
	case "delete":
		err = db.Callback().Delete().Before("gorm:delete").Register("test:race", race)
	}
	if err != nil {
		t.Fatal(err)
	}
}

// A file rewrite that loses a race to another write of the same file is a
// version conflict, not a write over it.
func TestATeamSkillFileRewriteLosingARaceConflicts(t *testing.T) {
	forEachTeamDB(t, func(t *testing.T, db *gorm.DB, r *Repo) {
		seedTeamSkills(t, db)
		whileWriting(t, db, "update", "addon_teams_skill_files",
			fmt.Sprintf("UPDATE addon_teams_skill_files SET version = 2, storage_id = 'theirs' WHERE skill_id = %d", tsDeploy))
		deploy := Skill{ID: tsDeploy, Name: "deploy", SourceType: "manual", UpdatedAt: teamT0}
		f := SkillFile{ID: testIDs(), Path: "SKILL.md", StorageID: "mine", UpdatedAt: teamT0}
		if _, _, _, err := r.UpsertTeamSkillFile(context.Background(), asMember(tsAlice, 1), deploy, f, nil); !errors.Is(err, addon.ErrVersionConflict) {
			t.Errorf("a rewrite that lost the race: %v", err)
		}
		var got SkillFile
		if err := db.Where("skill_id = ?", tsDeploy).First(&got).Error; err != nil || got.StorageID != "t-500-skill" {
			t.Errorf("after the failed rewrite the file is %+v (%v)", got, err)
		}
	})
}

// A team skill deleted by another change after this one read it is not
// found, rather than deleted twice.
func TestATeamSkillDeletedMeanwhileIsNotFound(t *testing.T) {
	forEachTeamDB(t, func(t *testing.T, db *gorm.DB, r *Repo) {
		seedTeamSkills(t, db)
		whileWriting(t, db, "delete", "addon_teams_skills", fmt.Sprintf("DELETE FROM addon_teams_skills WHERE id = %d", tsDeploy))
		if _, _, err := r.DeleteTeamSkill(context.Background(), asMember(tsAlice, 1), tsDeploy); !errors.Is(err, addon.ErrNotFound) {
			t.Errorf("deleting a skill deleted meanwhile: %v", err)
		}
	})
}

// A team whose skills' files cannot be read is not deleted.
func TestDeletingATeamFailsWithItsSkillFiles(t *testing.T) {
	forEachTeamDB(t, func(t *testing.T, db *gorm.DB, r *Repo) {
		seedTeamSkills(t, db)
		failTeamStatement(t, db, "query", "addon_teams_skill_files", 0)
		keepAll := func(*gorm.DB, time.Time) error { return nil }
		if _, err := r.DeleteTeam(context.Background(), 2, tsCarol, 1, act(), keepAll); !errors.Is(err, errTeamDB) {
			t.Errorf("deleting team 2 with its skill files unreadable: %v", err)
		}
		if countTeamRows(db, &Skill{}, "id = ?", tsOps) != 1 {
			t.Error("the failed delete took the team's skill")
		}
	})
}

// A skill's files are read by path; one file by its path, and a path it
// has none at is not found.
func TestReadingATeamSkillsFiles(t *testing.T) {
	forEachTeamDB(t, func(t *testing.T, db *gorm.DB, r *Repo) {
		seedTeamSkills(t, db)
		ctx := context.Background()
		db.Create(&SkillFile{ID: 5009, SkillID: tsDeploy, Path: "a/notes.md", StorageID: "t-notes", Version: 1, CreatedAt: teamT0, UpdatedAt: teamT0})
		files, err := r.SkillFiles(ctx, tsDeploy)
		if err != nil || len(files) != 2 || files[0].Path != "SKILL.md" || files[1].Path != "a/notes.md" {
			t.Errorf("deploy's files are %+v (%v)", files, err)
		}
		f, err := r.SkillFile(ctx, tsDeploy, "a/notes.md")
		if err != nil || f.StorageID != "t-notes" {
			t.Errorf("deploy's a/notes.md is %+v (%v)", f, err)
		}
		if _, err := r.SkillFile(ctx, tsDeploy, "nope.md"); !errors.Is(err, addon.ErrNotFound) {
			t.Errorf("a file deploy has none at: %v", err)
		}
	})
}

// An account's own skill of a name is its id with what sums reads for it;
// an account with none of that name, a linked one or another's, has 0 and
// is not summed. A failed read fails.
func TestReadingAnAccountsOwnSkill(t *testing.T) {
	forEachTeamDB(t, func(t *testing.T, db *gorm.DB, r *Repo) {
		ctx := context.Background()
		for _, row := range []any{
			&ownSkillRow{ID: 800, UserID: tsAlice, Name: "lint", SourceType: "manual"},
			&ownSkillRow{ID: 801, UserID: tsBob, Name: "deploy", SourceType: "manual"},
		} {
			if err := db.Create(row).Error; err != nil {
				t.Fatal(err)
			}
		}
		var summed []string
		sums := func(_ *gorm.DB, userID int64, name string) (string, error) {
			summed = append(summed, fmt.Sprintf("%d/%s", userID, name))
			return "sum-" + name, nil
		}
		if id, s, err := r.OwnSkill(ctx, tsAlice, "lint", sums); id != 800 || s != "sum-lint" || err != nil {
			t.Errorf("Alice's lint: %d %q %v", id, s, err)
		}
		if id, s, err := r.OwnSkill(ctx, tsAlice, "deploy", sums); id != 0 || s != "" || err != nil {
			t.Errorf("Alice's deploy, which is Bob's: %d %q %v", id, s, err)
		}
		if len(summed) != 1 || summed[0] != "10/lint" {
			t.Errorf("summed %v, want only Alice's lint", summed)
		}
		unreadable := errors.New("files unreadable")
		if _, _, err := r.OwnSkill(ctx, tsAlice, "lint", func(*gorm.DB, int64, string) (string, error) { return "", unreadable }); !errors.Is(err, unreadable) {
			t.Errorf("a sum that fails: %v", err)
		}
		failTeamStatement(t, db, "query", "skills", 0)
		if _, _, err := r.OwnSkill(ctx, tsAlice, "lint", sums); !errors.Is(err, errTeamDB) {
			t.Errorf("a read that fails: %v", err)
		}
	})
}

// The store's refusals say what they refuse.
func TestTheStoresRefusalsSaySo(t *testing.T) {
	for err, want := range map[error]string{
		ErrSkillCap: "team workspace skill cap reached",
		ErrSkillOff: "team skill off in this workspace",
	} {
		if err.Error() != want {
			t.Errorf("%#v says %q, want %q", err, err.Error(), want)
		}
	}
}
