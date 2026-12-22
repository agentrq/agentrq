// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"encoding/json"
	"fmt"
	"io/fs"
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

	"github.com/agentrq/agentrq/backend/internal/data/model"
)

func handoverDB(t *testing.T) *gorm.DB {
	t.Helper()
	db := oldServerDB(t)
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
	var team []handedOverTeamSkill
	db.Order("id").Find(&team)
	want := []handedOverTeamSkill{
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
	var files []handedOverTeamSkillFile
	db.Order("id").Find(&files)
	if got := fileList(files); got != "11:1:SKILL.md:5:s1:t-50/skill-1/a:3 12:1:notes.md:4:s2:t-50/skill-1/b:1" {
		t.Errorf("team skill files %s", got)
	}
	var moves []string
	db.Model(&teamSkillFileMove{}).Order("storage_id").Pluck("storage_id", &moves)
	if strings.Join(moves, " ") != "t-50/skill-1/a t-50/skill-1/b" {
		t.Errorf("files to move %v", moves)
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

func fileList(files []handedOverTeamSkillFile) string {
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
	if err := db.AutoMigrate(&handedOverTeamSkill{}, &handedOverTeamSkillFile{}); err != nil {
		t.Fatal(err)
	}
	db.Create(&model.Skill{ID: 1, TeamWorkspaceID: 50, Name: "deploy"})
	db.Create(&model.SkillFile{ID: 11, SkillID: 1, Path: "SKILL.md"})
	db.Create(&handedOverTeamSkill{ID: 1, TeamWorkspaceID: 50, Name: "deploy"})
	if err := handOverTeamSkills(db); err == nil || !strings.Contains(err.Error(), "hand the team skills over") {
		t.Fatalf("handover = %v, want a refusal", err)
	}
	var left, leftFiles, moved, listed int64
	db.Model(&model.Skill{}).Count(&left)
	db.Model(&model.SkillFile{}).Count(&leftFiles)
	db.Model(&handedOverTeamSkillFile{}).Count(&moved)
	db.Model(&teamSkillFileMove{}).Count(&listed)
	if left != 1 || leftFiles != 1 || moved != 0 || listed != 0 {
		t.Errorf("a refused handover left %d skills, %d files, moved %d files, listed %d", left, leftFiles, moved, listed)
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

// The tables the handover makes are the Teams add-on's as it had them when
// its skills left the server's: a server without Teams makes them, and Teams
// takes them over as they are, adding what it has added since. A test of
// Teams' holds its tables to these lines.
func TestTheHandedOverTables(t *testing.T) {
	for want, m := range map[string]any{
		`table addon_teams_skills
column created_at time size=0 pk=false notnull=false default=""
column description varchar(1024) size=0 pk=false notnull=false default=""
column file_count int size=64 pk=false notnull=false default=""
column id int size=64 pk=true notnull=false default=""
column locally_modified bool size=0 pk=false notnull=false default=""
column name varchar(64) size=0 pk=false notnull=false default=""
column source_commit varchar(40) size=0 pk=false notnull=false default=""
column source_path varchar(255) size=0 pk=false notnull=false default=""
column source_ref varchar(255) size=0 pk=false notnull=false default=""
column source_repo varchar(255) size=0 pk=false notnull=false default=""
column source_type varchar(16) size=0 pk=false notnull=false default=""
column team_workspace_id int size=64 pk=false notnull=true default=""
column total_bytes int size=64 pk=false notnull=false default=""
column updated_at time size=0 pk=false notnull=false default=""
index idx_addon_teams_skills_team_workspace_id  team_workspace_id@10
index uk_addon_teams_skills_team_workspace_id_name UNIQUE team_workspace_id@1,name@2`: handedOverTeamSkill{},
		`table addon_teams_skill_files
column created_at time size=0 pk=false notnull=false default=""
column id int size=64 pk=true notnull=false default=""
column path varchar(255) size=0 pk=false notnull=false default=""
column sha256 varchar(64) size=0 pk=false notnull=false default=""
column size_bytes int size=64 pk=false notnull=false default=""
column skill_id int size=64 pk=false notnull=false default=""
column storage_id varchar(64) size=0 pk=false notnull=false default=""
column updated_at time size=0 pk=false notnull=false default=""
column version int size=64 pk=false notnull=true default="1"
index idx_addon_teams_skill_files_skill_id  skill_id@10
index uk_addon_teams_skill_files_skill_id_path UNIQUE skill_id@1,path@2`: handedOverTeamSkillFile{},
	} {
		if got := tableShape(t, m); got != want {
			t.Errorf("%T is\n%s\nwant\n%s", m, got, want)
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

// memFiles is a file store in memory; save fails a key fail names, and load
// one unreadable names. A key with nothing saved loads fs.ErrNotExist, as
// the server's stores answer.
type memFiles struct {
	files      map[string][]byte
	fail       map[string]bool
	unreadable map[string]bool
}

func newMemFiles(files map[string]string) *memFiles {
	m := &memFiles{files: map[string][]byte{}, fail: map[string]bool{}, unreadable: map[string]bool{}}
	for k, v := range files {
		m.files[k] = []byte(v)
	}
	return m
}

func (m *memFiles) Save(key string, data []byte) error {
	if m.fail[key] {
		return errTestStore
	}
	m.files[key] = data
	return nil
}

func (m *memFiles) Load(key string) ([]byte, error) {
	if m.unreadable[key] {
		return nil, errTestStore
	}
	b, ok := m.files[key]
	if !ok {
		return nil, fmt.Errorf("load %s: %w", key, fs.ErrNotExist)
	}
	return b, nil
}

func (m *memFiles) Delete(key string) error {
	delete(m.files, key)
	return nil
}

func (m *memFiles) keys() string {
	var out []string
	for k := range m.files {
		out = append(out, k)
	}
	sort.Strings(out)
	return strings.Join(out, " ")
}

type testStoreErr string

func (e testStoreErr) Error() string { return string(e) }

const errTestStore testStoreErr = "the store refused"

// The listed files move to the add-on's store under their keys and leave
// the server's. One missing from both is dropped from the list, as is one
// already moved; one the add-on's store refuses stays listed, and moves at
// the next start. A server with no list does nothing.
func TestMovingTheTeamSkillFiles(t *testing.T) {
	db := handoverDB(t)
	if err := moveTeamSkillFiles(db, newMemFiles(nil), newMemFiles(nil)); err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&teamSkillFileMove{}); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"t-1/skill-1/a", "t-1/skill-1/b", "t-1/skill-1/gone", "t-1/skill-1/moved", "t-1/skill-1/refused"} {
		db.Create(&teamSkillFileMove{StorageID: k})
	}
	from := newMemFiles(map[string]string{"t-1/skill-1/a": "A", "t-1/skill-1/b": "B", "t-1/skill-1/refused": "R", "u-2/skill-3/x": "own"})
	to := newMemFiles(map[string]string{"t-1/skill-1/moved": "M"})
	to.fail["t-1/skill-1/refused"] = true
	if err := moveTeamSkillFiles(db, from, to); err != nil {
		t.Fatal(err)
	}
	if got := to.keys(); got != "t-1/skill-1/a t-1/skill-1/b t-1/skill-1/moved" || string(to.files["t-1/skill-1/a"]) != "A" {
		t.Errorf("the add-on's store holds %s", got)
	}
	if got := from.keys(); got != "t-1/skill-1/refused u-2/skill-3/x" {
		t.Errorf("the server's store holds %s", got)
	}
	var left []string
	db.Model(&teamSkillFileMove{}).Pluck("storage_id", &left)
	if strings.Join(left, " ") != "t-1/skill-1/refused" {
		t.Errorf("still to move %v", left)
	}
	delete(to.fail, "t-1/skill-1/refused")
	if err := moveTeamSkillFiles(db, from, to); err != nil {
		t.Fatal(err)
	}
	db.Model(&teamSkillFileMove{}).Pluck("storage_id", &left)
	if string(to.files["t-1/skill-1/refused"]) != "R" || from.keys() != "u-2/skill-3/x" {
		t.Errorf("the second start: the add-on's store %s, the server's %s, still to move %v", to.keys(), from.keys(), left)
	}
}

// Only a file surely missing from the skill store leaves the list: one in
// neither store is dropped with a warning, one already in the add-on's
// quietly. One either store fails to read for another reason stays listed,
// with an error logged, and moves once the store reads again.
func TestMovingTheTeamSkillFilesKeepsWhatAStoreFailedToRead(t *testing.T) {
	db := handoverDB(t)
	if err := db.AutoMigrate(&teamSkillFileMove{}); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"t-1/skill-1/gone", "t-1/skill-1/moved", "t-1/skill-1/unread", "t-1/skill-1/unlooked"} {
		db.Create(&teamSkillFileMove{StorageID: k})
	}
	from := newMemFiles(map[string]string{"t-1/skill-1/unread": "U"})
	from.unreadable["t-1/skill-1/unread"] = true
	to := newMemFiles(map[string]string{"t-1/skill-1/moved": "M"})
	to.unreadable["t-1/skill-1/unlooked"] = true
	logs := captureLog(t)
	if err := moveTeamSkillFiles(db, from, to); err != nil {
		t.Fatal(err)
	}
	var left []string
	db.Model(&teamSkillFileMove{}).Order("storage_id").Pluck("storage_id", &left)
	if strings.Join(left, " ") != "t-1/skill-1/unlooked t-1/skill-1/unread" {
		t.Errorf("still to move %v", left)
	}
	var lines []string
	for _, l := range strings.Split(strings.TrimSpace(logs.String()), "\n") {
		var e struct{ Level, Key, Message string }
		if err := json.Unmarshal([]byte(l), &e); err != nil {
			t.Fatalf("log line %q: %v", l, err)
		}
		if e.Key != "" {
			lines = append(lines, e.Level+" "+e.Key)
		}
	}
	if got := strings.Join(lines, ", "); got != "warn t-1/skill-1/gone, error t-1/skill-1/unlooked, error t-1/skill-1/unread" {
		t.Errorf("logged %s", got)
	}

	delete(from.unreadable, "t-1/skill-1/unread")
	delete(to.unreadable, "t-1/skill-1/unlooked")
	if err := moveTeamSkillFiles(db, from, to); err != nil {
		t.Fatal(err)
	}
	db.Model(&teamSkillFileMove{}).Pluck("storage_id", &left)
	if len(left) != 0 || string(to.files["t-1/skill-1/unread"]) != "U" || from.keys() != "" {
		t.Errorf("the next start: still to move %v, the add-on's store %s, the server's %s", left, to.keys(), from.keys())
	}
}

// A list that cannot be read stops the start.
func TestMovingTheTeamSkillFilesFails(t *testing.T) {
	db := handoverDB(t)
	if err := db.Exec("CREATE TABLE team_skill_file_moves (id integer)").Error; err != nil {
		t.Fatal(err)
	}
	if err := moveTeamSkillFiles(db, newMemFiles(nil), newMemFiles(nil)); err == nil || !strings.Contains(err.Error(), "list the team skill files") {
		t.Errorf("moving = %v, want the list's error", err)
	}
}
