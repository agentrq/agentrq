// Copyright 2027 Contextual, Inc. https://agentrq.com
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

	"github.com/agentrq/agentrq/backend/addon"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/agentrq/agentrq/backend/internal/service/s3"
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
	if got := skillNamed(t, e, "ship"); got.Description != "mine" || blobs.held(t) != 1 {
		t.Errorf("ship became %+v, with %d files stored", got, blobs.held(t))
	}
	// It is on in the workspace that is new, and not in the one that was here.
	if on := rowsOf[model.WorkspaceSkill](t, e); len(on) != 1 || on[0].SkillID != 601 || on[0].WorkspaceID == impSupervisor {
		t.Errorf("on are %+v", on)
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
		// unseen is the skill the person had when they approved, and was not shown.
		unseen bool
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
			skipped: `skill "ship" is left out: you deleted yours by that name while the import ran`, files: 1, unseen: true,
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
			seen := *f
			if c.unseen {
				seen.Skills, seen.SkillFiles = f.Skills[1:], f.SkillFiles[1:2]
			}
			n, err := e.c.ImportAccountData(context.Background(), entity.AccountImportRequest{UserID: impUser, PersonID: impUser, JobID: 1, File: f, Approved: e.approved(context.Background(), impUser, &seen)})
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
	if err := eachAtOnce(context.Background(), 1000, func(i int) error {
		if i == 0 {
			return failed
		}
		time.Sleep(time.Millisecond)
		return nil
	}); !errors.Is(err, failed) {
		t.Errorf("answered %v", err)
	}
	if err := eachAtOnce(context.Background(), 1, func(int) error { panic("no") }); err == nil {
		t.Error("a panic is no error")
	}
	if err := eachAtOnce(context.Background(), 1, func(int) error { ran++; return nil }); err != nil || ran != 1 {
		t.Errorf("ran %d, %v", ran, err)
	}
}

// exportedSkills is an account's export, read back as an import's file.
func exportedSkills(t *testing.T, e *skillEnv) (*skillsExport, error) {
	t.Helper()
	out := &skillsExport{}
	x := &accountExport{c: e.c, uid: skUser, now: time.Now().Add(time.Hour), write: func(part *entity.AccountExport) error { joined(&out.AccountExport, part); return nil }}
	err := x.skills(e.ctx)
	out.Notes = x.notes
	return out, err
}

// skillsExport is what an export has of the skills, and says of them.
type skillsExport struct {
	entity.AccountExport
	Notes []addon.DataNote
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
	if err != nil || len(out.Skills) != 1 || out.Skills[0].Name != "ship" {
		t.Fatalf("exported %+v, %v", out.Skills, err)
	}
	id := out.Skills[0].ID
	if want := []entity.AccountExportSkillFile{{SkillID: id, Path: "SKILL.md", Content: md("ship", "Ships it.")}, {SkillID: id, Path: "a.md", Content: "# a"}}; !reflect.DeepEqual(out.SkillFiles, want) {
		t.Errorf("files %+v", out.SkillFiles)
	}
	if want := []entity.AccountExportSkillWorkspace{{SkillID: id, WorkspaceID: skWS}}; !reflect.DeepEqual(out.SkillWorkspaces, want) {
		t.Errorf("on in %+v", out.SkillWorkspaces)
	}
	if want := []addon.DataNote{{Text: leftOutNote([]string{"gone"})}}; !reflect.DeepEqual(out.Notes, want) {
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
	if files, err := e.c.exportSkillFiles(e.ctx, skUser, 0, "never"); err != nil || files != nil {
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

// A workspace that comes in later has the skills on that came in before it.
func TestImportAccountData_ALaterWorkspaceHasTheSkillsThatAreHere(t *testing.T) {
	e, _ := newSkillImportEnv(t)
	ctx := context.Background()
	if _, err := e.bring(ctx, impUser, 1, skillsFile()); err != nil {
		t.Fatal(err)
	}
	before := len(rowsOf[model.WorkspaceSkill](t, e))
	f := skillsFile()
	f.ExportedAt = tue10
	beta := mfID(mon12, 9)
	f.Workspaces = append(f.Workspaces, entity.AccountExportWorkspace{ID: beta, Name: "Beta", CreatedAt: mon12})
	f.SkillWorkspaces = append(f.SkillWorkspaces, entity.AccountExportSkillWorkspace{SkillID: skShip, WorkspaceID: beta})
	n, err := e.bring(ctx, impUser, 2, f)
	if err != nil || n.Skills != 0 || n.Workspaces != 1 {
		t.Fatalf("imported %+v, %v", n, err)
	}
	var here model.Workspace
	e.db.Where("name = ?", "Beta").Take(&here)
	var on model.WorkspaceSkill
	if err := e.db.Where("workspace_id = ?", here.ID).Take(&on).Error; err != nil || on.SkillID != skillNamed(t, e, "ship").ID || len(rowsOf[model.WorkspaceSkill](t, e)) != before+1 {
		t.Errorf("on in Beta is %+v, %v", on, err)
	}
}

// A fork uses the skills of its parent, so none is on in the fork itself.
func TestSkillPlaceIsNeverAFork(t *testing.T) {
	a := &accountImport{
		workspaces:        map[int64]entity.AccountExportWorkspace{1: {ID: 1}, 2: {ID: 2, ForkOfID: 1}, 3: {ID: 3}, 4: {ID: 4, ForkOfID: 1}},
		dest:              map[int64]int64{1: 11, 2: 12, 3: 13, 4: 14},
		existing:          map[int64]bool{3: true, 4: true},
		accountWorkspaces: map[int64]entity.AccountImportWorkspace{13: {ID: 13, ForkOfID: 10}, 14: {ID: 14}},
	}
	for id, want := range map[int64]int64{1: 11, 2: 11, 3: 10, 4: 14, 5: 0} {
		if got := a.skillPlace(id); got != want {
			t.Errorf("the skills of %d are on in %d, want %d", id, got, want)
		}
	}
}

// Files are looked at once: by the first skill of their id, and never past
// the most an import takes.
func TestReadSkills_ReadsNoFileTwiceOrPastTheMost(t *testing.T) {
	e, _ := newSkillImportEnv(t)
	f := skillsFile()
	f.Skills = append(f.Skills, f.Skills[0])
	big := mfID(mon09, 300)
	f.Skills = append(f.Skills, entity.AccountExportSkill{ID: big, Name: "big"}, entity.AccountExportSkill{ID: mfID(mon09, 301), Name: "after"})
	for i := range entity.AccountImportMaxSkillFiles {
		f.SkillFiles = append(f.SkillFiles, entity.AccountExportSkillFile{SkillID: big, Path: fmt.Sprint(i)})
	}
	read := e.c.newAccountImport(entity.AccountImportRequest{UserID: impUser, File: f}).readSkills()
	if read[0].why != "" || len(read[2].files) != 0 {
		t.Errorf("ship: %q; its copy has %d files", read[0].why, len(read[2].files))
	}
	for _, r := range read[3:] {
		if len(r.files) != 0 || r.why != "an import takes up to 10000 files of skills" {
			t.Errorf("%s has %d files, %q", r.Name, len(r.files), r.why)
		}
	}
}

// stopsAfter is a storage whose server is told to stop at its nth save.
type stopsAfter struct {
	storage.Service
	n    int
	stop context.CancelFunc
}

func (s *stopsAfter) Save(id, data string) error {
	if s.n--; s.n == 0 {
		s.stop()
	}
	return s.Service.Save(id, data)
}

// A server that stops ends the storing of files, and takes away those stored.
func TestImportAccountData_StopsWithItsServer(t *testing.T) {
	e, blobs := newSkillImportEnv(t)
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	f := skillsFile()
	f.Skills = f.Skills[:1]
	f.SkillFiles = append(f.SkillFiles[:1:1], f.SkillFiles[2])
	e.c.skillStorage = &stopsAfter{blobs, 1, stop}
	if _, err := e.bring(ctx, impUser, 1, f); !errors.Is(err, context.Canceled) || blobs.held(t) != 0 {
		t.Errorf("answered %v, with %d files stored", err, blobs.held(t))
	}
	// Stopped after the last file, it is the database that is not asked.
	ctx, stop = context.WithCancel(context.Background())
	defer stop()
	e.c.skillStorage = &stopsAfter{blobs, 2, stop}
	if _, err := e.bring(ctx, impUser, 1, f); !errors.Is(err, context.Canceled) || blobs.held(t) != 0 || len(rowsOf[model.Skill](t, e)) != 0 {
		t.Errorf("answered %v, with %d files stored", err, blobs.held(t))
	}
	if err := eachAtOnce(ctx, 1, func(int) error { t.Error("ran"); return nil }); !errors.Is(err, context.Canceled) {
		t.Errorf("answered %v", err)
	}
}

// refusing is a bucket that refuses a read of a file it does not hold and, if
// all, of any other.
type refusing struct {
	storage.Service
	all bool
}

func (s refusing) LoadRaw(id string) ([]byte, error) {
	b, err := s.Service.LoadRaw(id)
	if err != nil || s.all {
		return nil, s3.ErrAccessDenied
	}
	return b, nil
}

// A bucket that cannot say a file is missing refuses its read instead: that
// leaves the skill out, where a bucket that refuses every read fails the
// export.
func TestExportSkills_AMissingFileABucketRefuses(t *testing.T) {
	e := newSkillExportEnv(t)
	e.save(t, skWS, "ship", "SKILL.md", md("ship", "Ships it."))
	for i := range skillsNamed + 2 {
		e.save(t, 0, fmt.Sprintf("gone-%d", i), "SKILL.md", md(fmt.Sprintf("gone-%d", i), "Gone."))
	}
	var lost []model.SkillFile
	e.db.Joins("JOIN skills ON skills.id = skill_files.skill_id AND skills.name <> ?", "ship").Find(&lost)
	for _, f := range lost {
		if err := e.c.skillStorage.Delete(f.StorageID); err != nil {
			t.Fatal(err)
		}
	}
	store := e.c.skillStorage
	e.c.skillStorage = refusing{Service: store}
	out, err := exportedSkills(t, e)
	if err != nil || len(out.Skills) != 1 || len(out.Notes) != 1 || !strings.Contains(out.Notes[0].Text, "gone-0, gone-1, gone-2, gone-3, gone-4 and 2 more. ") {
		t.Errorf("exported %+v with notes %q, %v", out.Skills, out.Notes, err)
	}
	e.c.skillStorage = refusing{Service: store, all: true}
	if _, err := exportedSkills(t, e); !storage.Refused(err) {
		t.Errorf("answered %v", err)
	}
}

// A skill deleted and made again meanwhile is another one, made after the
// export began.
func TestExportSkillFiles_OfASkillMadeAgain(t *testing.T) {
	e := newSkillExportEnv(t)
	e.save(t, 0, "ship", "SKILL.md", md("ship", "Ships it."))
	if files, err := e.c.exportSkillFiles(e.ctx, skUser, 1, "ship"); err != nil || files != nil {
		t.Errorf("read %v, %v", files, err)
	}
}

func TestExportSkills_StopsWhenItCannotWrite(t *testing.T) {
	e := newSkillExportEnv(t)
	e.save(t, skWS, "ship", "SKILL.md", md("ship", "Ships it."))
	full := errors.New("full")
	x := &accountExport{c: e.c, uid: skUser, now: time.Now().Add(time.Hour), write: func(*entity.AccountExport) error { return full }}
	if err := x.skills(e.ctx); !errors.Is(err, full) {
		t.Errorf("answered %v", err)
	}
}
