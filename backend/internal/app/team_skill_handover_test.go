// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"fmt"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/schema"

	"github.com/agentrq/agentrq/backend/addons/teams/teammodel"
	"github.com/agentrq/agentrq/backend/internal/data/model"
)

func handoverDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "a.db")), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&model.Skill{}, &model.SkillFile{}, &model.WorkspaceSkill{}); err != nil {
		t.Fatal(err)
	}
	return db
}

// The team skills in the server's tables move to the Teams add-on's, ids,
// versions and content keys kept; an account's skills stay. A second start
// has nothing to move.
func TestMigrateHandsTheTeamSkillsOver(t *testing.T) {
	db := handoverDB(t)
	t0 := time.Date(2026, 11, 13, 12, 0, 0, 0, time.UTC)
	for _, row := range []any{
		&model.Skill{ID: 1, TeamWorkspaceID: 50, Name: "deploy", Description: "Ship it.", SourceType: "github", SourceRepo: "o/r",
			SourceRef: "main", SourceCommit: "abc", SourcePath: "deploy", LocallyModified: true, FileCount: 2, TotalBytes: 9, CreatedAt: t0, UpdatedAt: t0},
		&model.SkillFile{ID: 11, SkillID: 1, Path: "SKILL.md", SizeBytes: 5, SHA256: "s1", StorageID: "t-50/skill-1/a", Version: 3, CreatedAt: t0, UpdatedAt: t0},
		&model.SkillFile{ID: 12, SkillID: 1, Path: "notes.md", SizeBytes: 4, SHA256: "s2", StorageID: "t-50/skill-1/b", Version: 1, CreatedAt: t0, UpdatedAt: t0},
		&model.Skill{ID: 2, TeamWorkspaceID: 52, Name: "deploy", SourceType: "manual", CreatedAt: t0, UpdatedAt: t0},
		&model.Skill{ID: 3, UserID: 10, Name: "deploy", SourceType: "manual", FileCount: 1, CreatedAt: t0, UpdatedAt: t0},
		&model.SkillFile{ID: 31, SkillID: 3, Path: "SKILL.md", StorageID: "u-10/skill-3/a", Version: 1},
		&model.WorkspaceSkill{ID: 41, SkillID: 3, WorkspaceID: 100, UserID: 10},
	} {
		if err := db.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	for range 2 {
		if err := migrateSchema(db); err != nil {
			t.Fatal(err)
		}
	}
	var team []teammodel.TeamSkill
	db.Order("id").Find(&team)
	want := []teammodel.TeamSkill{
		{ID: 1, TeamWorkspaceID: 50, Name: "deploy", Description: "Ship it.", SourceType: "github", SourceRepo: "o/r",
			SourceRef: "main", SourceCommit: "abc", SourcePath: "deploy", LocallyModified: true, FileCount: 2, TotalBytes: 9, CreatedAt: t0, UpdatedAt: t0},
		{ID: 2, TeamWorkspaceID: 52, Name: "deploy", SourceType: "manual", CreatedAt: t0, UpdatedAt: t0},
	}
	for i := range team {
		team[i].CreatedAt, team[i].UpdatedAt = team[i].CreatedAt.UTC(), team[i].UpdatedAt.UTC()
	}
	if !reflect.DeepEqual(team, want) {
		t.Errorf("team skills\n%+v\nwant\n%+v", team, want)
	}
	var files []teammodel.TeamSkillFile
	db.Order("id").Find(&files)
	if got := fileList(files); got != "11:1:SKILL.md:5:s1:t-50/skill-1/a:3 12:1:notes.md:4:s2:t-50/skill-1/b:1" {
		t.Errorf("team skill files %s", got)
	}
	var own []model.Skill
	db.Order("id").Find(&own)
	var ownFiles, on int64
	db.Model(&model.SkillFile{}).Count(&ownFiles)
	db.Model(&model.WorkspaceSkill{}).Count(&on)
	if len(own) != 1 || own[0].ID != 3 || ownFiles != 1 || on != 1 {
		t.Errorf("left in the server's tables: %+v, %d files, on in %d", own, ownFiles, on)
	}
}

func fileList(files []teammodel.TeamSkillFile) string {
	out := make([]string, len(files))
	for i, f := range files {
		out[i] = fmt.Sprintf("%d:%d:%s:%d:%s:%s:%d", f.ID, f.SkillID, f.Path, f.SizeBytes, f.SHA256, f.StorageID, f.Version)
	}
	return strings.Join(out, " ")
}

// A team skill whose id the add-on's table holds already refuses the start,
// moving nothing.
func TestMigrateRefusesATeamSkillHandedOverTwice(t *testing.T) {
	db := handoverDB(t)
	if err := db.AutoMigrate(&teammodel.TeamSkill{}, &teammodel.TeamSkillFile{}); err != nil {
		t.Fatal(err)
	}
	db.Create(&model.Skill{ID: 1, TeamWorkspaceID: 50, Name: "deploy"})
	db.Create(&model.SkillFile{ID: 11, SkillID: 1, Path: "SKILL.md"})
	db.Create(&teammodel.TeamSkill{ID: 1, TeamWorkspaceID: 50, Name: "deploy"})
	if err := handOverTeamSkills(db); err == nil || !strings.Contains(err.Error(), "hand the team skills over") {
		t.Fatalf("handover = %v, want a refusal", err)
	}
	var left, leftFiles, moved int64
	db.Model(&model.Skill{}).Count(&left)
	db.Model(&model.SkillFile{}).Count(&leftFiles)
	db.Model(&teammodel.TeamSkillFile{}).Count(&moved)
	if left != 1 || leftFiles != 1 || moved != 0 {
		t.Errorf("a refused handover left %d skills, %d files, moved %d files", left, leftFiles, moved)
	}
}

// A server with nothing to hand over, or whose skills table never had team
// skills, makes no tables of the add-on's.
func TestMigrateHandsNothingOver(t *testing.T) {
	db := handoverDB(t)
	if err := handOverTeamSkills(db); err != nil {
		t.Fatal(err)
	}
	if db.Migrator().HasTable("addon_teams_skills") {
		t.Error("an empty handover made the add-on's tables")
	}
	bare, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "b.db")), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := handOverTeamSkills(bare); err != nil {
		t.Fatal(err)
	}
	if err := bare.Exec("CREATE TABLE skills (id integer)").Error; err != nil {
		t.Fatal(err)
	}
	if err := handOverTeamSkills(bare); err != nil {
		t.Fatal(err)
	}
}

// The tables the handover makes are the add-on's, column for column and
// index for index: a server without Teams makes them, and Teams takes them
// over as they are.
func TestTheHandedOverTablesAreTheAddOns(t *testing.T) {
	for _, c := range []struct{ core, addOn any }{
		{handedOverTeamSkill{}, teammodel.TeamSkill{}},
		{handedOverTeamSkillFile{}, teammodel.TeamSkillFile{}},
	} {
		if got, want := tableShape(t, c.core), tableShape(t, c.addOn); got != want {
			t.Errorf("%T is\n%s\nthe add-on's %T is\n%s", c.core, got, c.addOn, want)
		}
	}
}

func tableShape(t *testing.T, m any) string {
	t.Helper()
	s, err := schema.Parse(m, &sync.Map{}, schema.NamingStrategy{})
	if err != nil {
		t.Fatal(err)
	}
	lines := []string{"table " + s.Table}
	for _, f := range s.Fields {
		if f.DBName == "" {
			continue
		}
		lines = append(lines, fmt.Sprintf("column %s %s size=%d pk=%v notnull=%v default=%q", f.DBName, f.DataType, f.Size, f.PrimaryKey, f.NotNull, f.DefaultValue))
	}
	for _, idx := range s.ParseIndexes() {
		var cols []string
		for _, f := range idx.Fields {
			cols = append(cols, fmt.Sprintf("%s@%d", f.DBName, f.Priority))
		}
		lines = append(lines, fmt.Sprintf("index %s %s %s", idx.Name, idx.Class, strings.Join(cols, ",")))
	}
	sort.Strings(lines[1:])
	return strings.Join(lines, "\n")
}
