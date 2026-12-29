// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/agentrq/agentrq/backend/internal/service/skill"
	"github.com/agentrq/agentrq/backend/internal/service/storage"
)

// Monday's skills.
var (
	skShip   = mfID(mon09, 201)
	skReview = mfID(mon09, 202)
)

// blobStore is a storage that says what it holds.
type blobStore struct {
	storage.Service
	dir string
}

func (s blobStore) held(t *testing.T) int { return (&skillEnv{dir: s.dir}).blobs(t) }

// newSkillImportEnv is newCutoffEnv with a storage for skills.
func newSkillImportEnv(t *testing.T) (*importEnv, blobStore) {
	t.Helper()
	e := newCutoffEnv(t)
	dir := t.TempDir()
	st, err := storage.NewNested(dir)
	if err != nil {
		t.Fatal(err)
	}
	e.c.skillStorage = st
	return e, blobStore{st, dir}
}

// skillsFile is Monday's, with a skill of two files on in the site, and one
// that is off.
func skillsFile() *entity.AccountExport {
	f := mondayFile()
	f.HasSkills = true
	f.Skills = []entity.AccountExportSkill{{ID: skShip, Name: "ship", CreatedAt: mon08, UpdatedAt: mon09}, {ID: skReview, Name: "review", Disabled: true, CreatedAt: mon09, UpdatedAt: mon09}}
	f.SkillFiles = []entity.AccountExportSkillFile{
		{SkillID: skShip, Path: "SKILL.md", Content: md("ship", "Ships it.")}, {SkillID: skReview, Path: "SKILL.md", Content: md("review", "Reviews it.")},
		{SkillID: skShip, Path: "references/steps.md", Content: "# steps"},
	}
	f.SkillWorkspaces = []entity.AccountExportSkillWorkspace{{SkillID: skShip, WorkspaceID: monSite}, {SkillID: skShip, WorkspaceID: monSup}, {SkillID: skShip, WorkspaceID: monSite}}
	return f
}

func skillNamed(t *testing.T, e *importEnv, name string) model.Skill {
	t.Helper()
	var s model.Skill
	if err := e.db.Where("user_id = ? AND name = ?", impUser, name).Take(&s).Error; err != nil {
		t.Fatalf("skill %s: %v", name, err)
	}
	return s
}

func TestImportAccountData_SkillsComeInAsSavedByHand(t *testing.T) {
	e, blobs := newSkillImportEnv(t)
	ctx := context.Background()
	if n, err := e.check(ctx, impUser, skillsFile()); err != nil || n.Skills != 2 || len(n.Skipped) != 0 {
		t.Fatalf("checked %+v, %v", n, err)
	}
	if n := len(rowsOf[model.Skill](t, e)); n != 0 || blobs.held(t) != 0 {
		t.Errorf("the check left %d skills, %d files", n, blobs.held(t))
	}
	n, err := e.bring(ctx, impUser, 1, skillsFile())
	if err != nil || n.Skills != 2 {
		t.Fatalf("imported %+v, %v", n, err)
	}
	skipped(t, n)
	ship := skillNamed(t, e, "ship")
	if ship.ID == skShip || ship.Description != "Ships it." || ship.SourceType != skillSourceManual || ship.FileCount != 2 || ship.TotalBytes != len(md("ship", "Ships it."))+7 || ship.Disabled || !ship.CreatedAt.Equal(mon08) || !ship.UpdatedAt.Equal(mon09) {
		t.Errorf("ship is %+v", ship)
	}
	if review := skillNamed(t, e, "review"); !review.Disabled {
		t.Error("review was off, and came in on")
	}
	_, files, contents, err := e.c.AccountSkillFiles(ctx, impUser, "ship")
	if err != nil || len(files) != 2 || files[1].Path != "references/steps.md" || string(contents[1]) != "# steps" || files[0].Version != 1 || files[0].SHA256 == "" || blobs.held(t) != 3 {
		t.Errorf("ship's files %+v, %q, %v; %d stored", files, contents, err, blobs.held(t))
	}
	var site model.Workspace
	e.db.Where("name = ?", "Site").Take(&site)
	on, err := e.c.repository.ListSkillWorkspaces(ctx, []int64{ship.ID})
	slices.Sort(on[ship.ID])
	want := []int64{site.ID, impSupervisor}
	slices.Sort(want)
	if err != nil || !reflect.DeepEqual(on[ship.ID], want) {
		t.Errorf("ship is on in %v, %v, want %v", on, err, want)
	}

	// The same run again keeps the files it brought in, and no others.
	if again, err := e.bring(ctx, impUser, 1, skillsFile()); err != nil || again.Skills != 2 || blobs.held(t) != 3 {
		t.Errorf("the retry answered %+v, %v; %d files stored", again, err, blobs.held(t))
	}
	// A later file leaves what the account has had, or deleted, as it is.
	if err := e.db.Where("id = ?", skillNamed(t, e, "review").ID).Delete(&model.Skill{}).Error; err != nil {
		t.Fatal(err)
	}
	f := skillsFile()
	f.ExportedAt = tue10
	f.Skills = append(f.Skills, entity.AccountExportSkill{ID: mfID(mon12, 201), Name: "land"})
	f.SkillFiles = append(f.SkillFiles, entity.AccountExportSkillFile{SkillID: mfID(mon12, 201), Path: "SKILL.md", Content: md("land", "Lands it.")})
	n, err = e.bring(ctx, impUser, 2, f)
	if err != nil || n.Skills != 1 || len(rowsOf[model.Skill](t, e)) != 2 || blobs.held(t) != 4 {
		t.Errorf("Tuesday imported %+v, %v; %d files stored", n, err, blobs.held(t))
	}
	skipped(t, n)
}

func TestImportAccountData_ASkillOfATakenNameStays(t *testing.T) {
	e, blobs := newSkillImportEnv(t)
	mine := model.Skill{ID: 601, UserID: impUser, Name: "ship", Description: "mine"}
	if err := errors.Join(e.db.Create(&mine).Error, e.db.Create(&model.Skill{ID: 602, UserID: 9, Name: "review"}).Error); err != nil {
		t.Fatal(err)
	}
	f := skillsFile()
	f.Skills = append(f.Skills, entity.AccountExportSkill{ID: mfID(mon09, 203), Name: "Review"})
	f.SkillFiles = append(f.SkillFiles, entity.AccountExportSkillFile{SkillID: mfID(mon09, 203), Path: "SKILL.md", Content: md("review", "Another.")})
	n, err := e.bring(context.Background(), impUser, 1, f)
	if err != nil || n.Skills != 1 {
		t.Fatalf("imported %+v, %v", n, err)
	}
	skipped(t, n, `skill "ship" is left out: you have one by that name, which stays as it is`, `skill "Review" is left out: you have one by that name`)
	if got := skillNamed(t, e, "ship"); got.Description != "mine" || len(rowsOf[model.WorkspaceSkill](t, e)) != 0 || blobs.held(t) != 1 {
		t.Errorf("ship became %+v, with %d files stored", got, blobs.held(t))
	}
}

// Each skill that breaks a rule is left out whole and said so; the rest of
// the file comes in.
func TestImportAccountData_ASkillThatBreaksARuleStaysOut(t *testing.T) {
	id, during := mfID(mon09, 210), mfID(mon10.Add(time.Second), 1)
	one := func(name string, files ...entity.AccountExportSkillFile) func(*entity.AccountExport) {
		return func(f *entity.AccountExport) {
			f.Skills = append(f.Skills, entity.AccountExportSkill{ID: id, Name: name})
			for _, file := range files {
				file.SkillID = id
				f.SkillFiles = append(f.SkillFiles, file)
			}
		}
	}
	ok := entity.AccountExportSkillFile{Path: "SKILL.md", Content: md("x", "X.")}
	many := []entity.AccountExportSkillFile{ok}
	for i := range skill.MaxFiles {
		many = append(many, entity.AccountExportSkillFile{Path: fmt.Sprintf("f%d.md", i)})
	}
	for name, c := range map[string]struct {
		change func(*entity.AccountExport)
		want   string
	}{
		"no id": {func(f *entity.AccountExport) { f.Skills = append(f.Skills, entity.AccountExportSkill{Name: "x"}) }, `skill "x" is left out: its id is missing`},
		"an id twice": {func(f *entity.AccountExport) {
			f.Skills = append(f.Skills, entity.AccountExportSkill{ID: skShip, Name: "x"})
		}, `skill "x" is left out: its id is missing, or another skill's`},
		"made later": {func(f *entity.AccountExport) {
			f.Skills = append(f.Skills, entity.AccountExportSkill{ID: during, Name: "x"})
		}, `skill "x" is left out: it was made while`},
		"a bad name":        {one("../x", ok), `skill name "../x" is not usable`},
		"no SKILL.md":       {one("x", entity.AccountExportSkillFile{Path: "a.md"}), `it has no SKILL.md`},
		"no frontmatter":    {one("x", entity.AccountExportSkillFile{Path: "SKILL.md", Content: "# x"}), `must start with YAML frontmatter`},
		"another's name":    {one("y", ok), `SKILL.md names it "x"`},
		"a path out of it":  {one("x", ok, entity.AccountExportSkillFile{Path: "../../a.md"}), `may not contain ".."`},
		"a path twice":      {one("x", ok, ok), `it has SKILL.md twice`},
		"a file too large":  {one("x", ok, entity.AccountExportSkillFile{Path: "a.md", Content: strings.Repeat("x", skill.MaxSubFileBytes+1)}), `the limit is`},
		"a file with a NUL": {one("x", ok, entity.AccountExportSkillFile{Path: "a.md", Content: "\x00"}), `is not UTF-8 text`},
		"an escaped NUL":    {one("x", entity.AccountExportSkillFile{Path: "SKILL.md", Content: md("x", `"a\0b"`)}), `its description holds a NUL`},
		"too many files":    {one("x", many...), `the limit is 256`},
		"a file of no skill": {func(f *entity.AccountExport) {
			f.SkillFiles = append(f.SkillFiles, entity.AccountExportSkillFile{SkillID: id, Path: "a.md"})
		}, `skill file "a.md" is left out: its skill is not in the file`},
		"files past the most": {func(f *entity.AccountExport) {
			for i := range entity.AccountImportMaxSkillFiles / 200 {
				id := mfID(mon09, 300+int64(i))
				f.Skills = append([]entity.AccountExportSkill{{ID: id, Name: "bad name"}}, f.Skills...)
				for j := range 200 {
					f.SkillFiles = append(f.SkillFiles, entity.AccountExportSkillFile{SkillID: id, Path: fmt.Sprint(j)})
				}
			}
		}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			e, blobs := newSkillImportEnv(t)
			f := skillsFile()
			c.change(f)
			n, err := e.bring(context.Background(), impUser, 1, f)
			if c.want == "" {
				// Those before took all there is room for.
				if err != nil || n.Skills != 0 || !strings.Contains(strings.Join(n.Skipped, "\n"), "and 2 more left out") || blobs.held(t) != 0 {
					t.Errorf("imported %+v, %v", n, err)
				}
				return
			}
			if err != nil || n.Skills != 2 || n.Tasks != 2 || blobs.held(t) != 3 {
				t.Fatalf("imported %+v, %v; %d files stored", n, err, blobs.held(t))
			}
			skipped(t, n, c.want)
		})
	}
}

// Where a skill was on and cannot be here is said; a workspace the file does
// not have is not.
func TestImportAccountData_ASkillOnInAWorkspaceWithNoPlace(t *testing.T) {
	e, _ := newSkillImportEnv(t)
	ctx := context.Background()
	if _, err := e.bring(ctx, impUser, 1, mondayFile()); err != nil {
		t.Fatal(err)
	}
	f := skillsFile()
	f.ExportedAt = tue10
	lost := mfID(mon08, 9)
	f.Workspaces = append(f.Workspaces, entity.AccountExportWorkspace{ID: lost, Name: "Lost", CreatedAt: mon08})
	f.SkillWorkspaces = []entity.AccountExportSkillWorkspace{{SkillID: skShip, WorkspaceID: lost}, {SkillID: skShip, WorkspaceID: monFix}, {SkillID: monFix, WorkspaceID: monSite}}
	n, err := e.bring(ctx, impUser, 2, f)
	if err != nil || n.Skills != 2 || len(rowsOf[model.WorkspaceSkill](t, e)) != 0 {
		t.Fatalf("imported %+v, %v", n, err)
	}
	skipped(t, n, `skill "ship" is not on in one of its workspaces: workspace "Lost" is from before`)
}

// skillsRepo answers an import's own reads of the account's skills.
type skillsRepo struct {
	base.Repository
	have []model.Skill
	err  error
	// gone is what a read by id answers in place of the database's.
	gone error
	// ends is how an import ends, in place of the database's.
	ends error
}

func (r skillsRepo) ImportAccount(ctx context.Context, run base.AccountImportRun) error {
	if r.ends != nil {
		return r.ends
	}
	return r.Repository.ImportAccount(ctx, run)
}

func (r skillsRepo) SearchSkills(context.Context, int64, string, base.SkillFilter, int, int) ([]model.Skill, int64, error) {
	return r.have, 0, r.err
}

func (r skillsRepo) GetSkillByID(ctx context.Context, id int64) (model.Skill, error) {
	if r.gone != nil {
		return model.Skill{}, r.gone
	}
	return r.Repository.GetSkillByID(ctx, id)
}

// An import that ends without its skills leaves none of their files, and one
// whose end it cannot tell leaves them all.
func TestImportAccountData_NoFileOfASkillIsLeftBehind(t *testing.T) {
	down := errors.New("down")
	for name, c := range map[string]struct {
		set     func(*importEnv)
		file    func(*entity.AccountExport)
		want    string
		skipped string
		files   int
	}{
		"no read of the account's":  {set: func(e *importEnv) { e.c.repository = skillsRepo{Repository: e.c.repository, err: down} }, want: "down"},
		"a storage that is full":    {set: func(e *importEnv) { e.c.skillStorage = &failingStorage{Service: e.c.skillStorage, failAfter: 2} }, want: "disk full"},
		"a file that is refused":    {file: func(f *entity.AccountExport) { f.Workspaces[1].Name = " " }, want: "has no name"},
		"a database that went away": {set: func(e *importEnv) { e.c.repository = skillsRepo{Repository: e.c.repository, gone: down} }, file: func(f *entity.AccountExport) { f.Workspaces[1].Name = " " }, want: "has no name", files: 3},
		"a commit that may be done": {set: func(e *importEnv) {
			e.c.repository = skillsRepo{Repository: e.c.repository, ends: errors.Join(base.ErrCommit, down)}
		}, want: "the commit failed", files: 3},
		"a name freed meanwhile": {
			set: func(e *importEnv) {
				e.c.repository = skillsRepo{Repository: e.c.repository, have: []model.Skill{{Name: "ship"}}}
			},
			skipped: `skill "ship" is left out: you deleted yours by that name while the import ran`, files: 1,
		},
	} {
		t.Run(name, func(t *testing.T) {
			e, blobs := newSkillImportEnv(t)
			f := skillsFile()
			if c.set != nil {
				c.set(e)
			}
			if c.file != nil {
				c.file(f)
			}
			n, err := e.bring(context.Background(), impUser, 1, f)
			switch {
			case c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want)):
				t.Errorf("answered %v, want %q", err, c.want)
			case c.want == "" && err != nil:
				t.Error(err)
			case c.skipped != "":
				skipped(t, n, c.skipped)
			}
			if got := blobs.held(t); got != c.files {
				t.Errorf("%d files stored, want %d", got, c.files)
			}
		})
	}
}

func TestCheckAccountImport_SkillIDsThatAreNotAgentRQs(t *testing.T) {
	e, _ := newSkillImportEnv(t)
	f := skillsFile()
	f.Skills[0].ID, f.SkillFiles[0].SkillID, f.SkillWorkspaces[0].WorkspaceID = -1, -1, -1
	_, err := e.check(context.Background(), impUser, f)
	if p := refusal(t, err); len(p) != 3 {
		t.Errorf("refused for %q", p)
	}
}

func TestEachAtOnce(t *testing.T) {
	failed, ran := errors.New("failed"), 0
	if err := eachAtOnce(1000, func(i int) error {
		if i == 0 {
			return failed
		}
		time.Sleep(time.Millisecond)
		return nil
	}); !errors.Is(err, failed) {
		t.Errorf("answered %v", err)
	}
	if err := eachAtOnce(1, func(int) error { panic("no") }); err == nil {
		t.Error("a panic is no error")
	}
	if err := eachAtOnce(1, func(int) error { ran++; return nil }); err != nil || ran != 1 {
		t.Errorf("ran %d, %v", ran, err)
	}
}

// exportedSkills is an account's export, read back as an import's file.
func exportedSkills(t *testing.T, e *skillEnv) (*entity.AccountExport, error) {
	t.Helper()
	out := &entity.AccountExport{ExportedAt: time.Now().Add(time.Hour)}
	err := e.c.exportSkills(e.ctx, skUser, out)
	return out, err
}

// newSkillExportEnv is newSkillEnv for reads at once: its database is in the
// memory of one connection.
func newSkillExportEnv(t *testing.T) *skillEnv {
	t.Helper()
	e := newSkillEnv(t)
	conn, err := e.db.DB()
	if err != nil {
		t.Fatal(err)
	}
	conn.SetMaxOpenConns(1)
	return e
}

func TestExportSkills(t *testing.T) {
	e := newSkillExportEnv(t)
	e.save(t, skWS, "ship", "SKILL.md", md("ship", "Ships it."))
	e.save(t, skWS, "ship", "a.md", "# a")
	e.save(t, 0, "gone", "SKILL.md", md("gone", "Gone."))
	if err := e.db.Create(&model.Skill{ID: 70, UserID: skOther, Name: "theirs"}).Error; err != nil {
		t.Fatal(err)
	}
	var lost model.SkillFile
	e.db.Joins("JOIN skills ON skills.id = skill_files.skill_id AND skills.name = ?", "gone").Take(&lost)
	if err := e.c.skillStorage.Delete(lost.StorageID); err != nil {
		t.Fatal(err)
	}
	out, err := exportedSkills(t, e)
	if err != nil || !out.HasSkills || len(out.Skills) != 1 || out.Skills[0].Name != "ship" {
		t.Fatalf("exported %+v, %v", out.Skills, err)
	}
	id := out.Skills[0].ID
	if want := []entity.AccountExportSkillFile{{SkillID: id, Path: "SKILL.md", Content: md("ship", "Ships it.")}, {SkillID: id, Path: "a.md", Content: "# a"}}; !reflect.DeepEqual(out.SkillFiles, want) {
		t.Errorf("files %+v", out.SkillFiles)
	}
	if want := []entity.AccountExportSkillWorkspace{{SkillID: id, WorkspaceID: skWS}}; !reflect.DeepEqual(out.SkillWorkspaces, want) {
		t.Errorf("on in %+v", out.SkillWorkspaces)
	}
	if want := []string{"The skill gone is not in this file: it could not be read"}; !reflect.DeepEqual(out.Notes, want) {
		t.Errorf("notes %q", out.Notes)
	}
	if out.Records() != 4 {
		t.Errorf("%d records", out.Records())
	}
}

// loadFails is a storage whose loads fail.
type loadFails struct {
	storage.Service
	err error
}

func (s loadFails) LoadRaw(string) ([]byte, error) { return nil, s.err }

func TestExportSkills_AFailedReadFailsTheExport(t *testing.T) {
	down := errors.New("bucket down")
	e := newSkillExportEnv(t)
	e.save(t, skWS, "ship", "SKILL.md", md("ship", "Ships it."))
	store := e.c.skillStorage
	e.c.skillStorage = loadFails{store, down}
	if _, err := exportedSkills(t, e); !errors.Is(err, down) {
		t.Errorf("answered %v", err)
	}
	e.c.skillStorage = store
	// Deleted while the export read it, it is only not there.
	if files, err := e.c.exportSkillFiles(e.ctx, skUser, "never"); err != nil || files != nil {
		t.Errorf("read %v, %v", files, err)
	}
	for _, table := range []string{"workspace_skills", "skills"} {
		if err := e.db.Migrator().DropTable(table); err != nil {
			t.Fatal(err)
		}
		if _, err := exportedSkills(t, e); err == nil {
			t.Errorf("exported without %s", table)
		}
	}
}
