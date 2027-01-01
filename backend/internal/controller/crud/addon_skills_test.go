// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/agentrq/agentrq/backend/internal/service/skill"
	"github.com/agentrq/agentrq/backend/internal/service/skillimport"
	"github.com/agentrq/agentrq/backend/internal/service/storage"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

// An add-on's skill rules are an account skill's: the same names, paths,
// frontmatter and limits, the limits as skills.* set them at the call.
func TestAddOnSkillRules(t *testing.T) {
	r := AddOnSkillRules()
	if r.FileName != "SKILL.md" || r.MaxNameLength != skill.MaxNameLength {
		t.Errorf("file name %q, longest name %d", r.FileName, r.MaxNameLength)
	}
	if n, err := r.CanonicalName(" PR-Reviewer "); err != nil || n != "pr-reviewer" {
		t.Errorf("name %q, %v", n, err)
	}
	if _, err := r.CanonicalName("no spaces"); err == nil {
		t.Error("a name with a space passes")
	}
	if _, err := r.CleanPath("../x"); err == nil {
		t.Error("a path out of the skill passes")
	}
	fm, err := r.Parse([]byte("---\ndescription: Reviews PRs.\n---\nbody"), "pr-reviewer")
	if err != nil || fm.Name != "pr-reviewer" || fm.Description != "Reviews PRs." {
		t.Errorf("frontmatter %+v, %v", fm, err)
	}
	if _, err := r.Parse([]byte("no frontmatter"), "x"); err == nil {
		t.Error("a SKILL.md with no frontmatter passes")
	}
	if b, err := r.WithName([]byte("---\nname: old\n---\n"), "new"); err != nil || !strings.Contains(string(b), "name: new") {
		t.Errorf("renamed %q, %v", b, err)
	}
	if name, p, err := r.ParseURI(r.URI("a-b", "refs/x.md")); err != nil || name != "a-b" || p != "refs/x.md" {
		t.Errorf("uri %q %q %v", name, p, err)
	}

	oldMax, oldFiles := skill.MaxSkillFileBytes, skill.MaxFiles
	t.Cleanup(func() { skill.MaxSkillFileBytes, skill.MaxFiles = oldMax, oldFiles })
	skill.MaxSkillFileBytes, skill.MaxFiles = 10, 3
	if r.MaxFiles() != 3 {
		t.Errorf("max files %d, want skills.maxFiles", r.MaxFiles())
	}
	if err := r.CheckContent("SKILL.md", []byte("eleven byte")); err == nil {
		t.Error("a SKILL.md over skills.maxFileSize passes")
	}
	if err := r.CheckContent("refs/x.md", []byte{0}); err == nil {
		t.Error("a binary file passes")
	}
}

type fakeAddOnImporter struct {
	uid  int64
	url  string
	only []string
	list bool
	res  *skillimport.Result
	err  error
}

func (f *fakeAddOnImporter) FetchSkillImport(_ context.Context, uid int64, rawURL string, only []string, list bool) (*skillimport.Result, error) {
	f.uid, f.url, f.only, f.list = uid, rawURL, only, list
	return f.res, f.err
}

// An add-on's import is the account's: what it found, as addon's types,
// and its refusals with the status the skill routes answer them with.
func TestAddOnSkillImport(t *testing.T) {
	imp := &fakeAddOnImporter{res: &skillimport.Result{
		Host: "github", Repo: "o/r", Ref: "main", Commit: "abc", TooLarge: true,
		Skills:     []skillimport.Skill{{Name: "a", Description: "A.", Dir: "skills/a", Files: []skillimport.File{{Path: "SKILL.md", Content: []byte("x")}}}},
		Skipped:    []skillimport.Skip{{Name: "b", Path: "skills/b", Reason: "too large"}},
		Candidates: []skillimport.Candidate{{Name: "c", Path: "skills/c", SkillBytes: 9, Reason: "r"}},
	}}
	fetch := AddOnSkillImport(func() AddOnSkillImporter { return imp })
	got, err := fetch(context.Background(), 7, addon.SkillImportRequest{URL: "https://github.com/o/r", Skills: []string{"skills/a"}, List: true})
	if err != nil {
		t.Fatal(err)
	}
	if imp.uid != 7 || imp.url != "https://github.com/o/r" || !reflect.DeepEqual(imp.only, []string{"skills/a"}) || !imp.list {
		t.Errorf("asked %+v", imp)
	}
	want := addon.SkillImport{
		Host: "github", Repo: "o/r", Ref: "main", Commit: "abc", TooLarge: true,
		Skills:     []addon.ImportedSkill{{Name: "a", Description: "A.", Dir: "skills/a", Files: []addon.SkillFile{{Path: "SKILL.md", Content: []byte("x")}}}},
		Skipped:    []addon.SkillImportSkip{{Name: "b", Path: "skills/b", Reason: "too large"}},
		Candidates: []addon.SkillImportCandidate{{Name: "c", Path: "skills/c", SkillBytes: 9, Reason: "r"}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("import\n%+v\nwant\n%+v", got, want)
	}

	for _, c := range []struct {
		err    error
		status int
	}{
		{&SkillError{Kind: SkillInvalid, Message: "not a repository"}, http.StatusUnprocessableEntity},
		{&SkillError{Kind: SkillUpstream, Message: "GitHub is down"}, http.StatusBadGateway},
		{errors.New("rate limit exceeded"), http.StatusTooManyRequests},
	} {
		imp.err = c.err
		_, err := fetch(context.Background(), 7, addon.SkillImportRequest{URL: "u"})
		var r *addon.Refusal
		if !errors.As(err, &r) || r.Status != c.status || r.Message != c.err.Error() {
			t.Errorf("%v: %v", c.err, err)
		}
	}
	boom := errors.New("database unavailable")
	imp.err = boom
	if _, err := fetch(context.Background(), 7, addon.SkillImportRequest{URL: "u"}); !errors.Is(err, boom) {
		t.Errorf("a server error: %v", err)
	}
}

// fakeAddOnAccountSkills keeps files' contents by key, and reads skills from db.
type fakeAddOnAccountSkills struct {
	db     *gorm.DB
	blobs  map[string][]byte
	purged []string
}

func (f *fakeAddOnAccountSkills) AccountSkillFiles(_ context.Context, uid int64, name string) (model.Skill, []model.SkillFile, [][]byte, error) {
	var s model.Skill
	if err := f.db.Where("user_id = ? AND workspace_id = 0 AND name = ?", uid, name).Take(&s).Error; errors.Is(err, gorm.ErrRecordNotFound) {
		return model.Skill{}, nil, nil, base.ErrNotFound
	} else if err != nil {
		return model.Skill{}, nil, nil, err
	}
	var files []model.SkillFile
	f.db.Where("skill_id = ?", s.ID).Order("path").Find(&files)
	contents := make([][]byte, len(files))
	for i, file := range files {
		contents[i] = f.blobs[file.StorageID]
	}
	return s, files, contents, nil
}

func (f *fakeAddOnAccountSkills) WriteAccountSkill(_ context.Context, s model.Skill, files []SkillContent) (model.Skill, []model.SkillFile, []string, error) {
	var rows []model.SkillFile
	var keys []string
	for i, file := range files {
		key := fmt.Sprintf("u/%d/%d", s.ID, i)
		f.blobs[key] = file.Content
		sum := sha256.Sum256(file.Content)
		rows = append(rows, model.SkillFile{ID: s.ID*10 + int64(i), SkillID: s.ID, Path: file.Path, StorageID: key, SHA256: hex.EncodeToString(sum[:]), SizeBytes: len(file.Content), Version: 1})
		keys = append(keys, key)
	}
	s.FileCount = len(files)
	return s, rows, keys, nil
}

func (f *fakeAddOnAccountSkills) PurgeSkillBlobs(keys []string) { f.purged = append(f.purged, keys...) }

// OwnSkillsOn reads which of uid's skills are on in scope, from its rows.
func (f *fakeAddOnAccountSkills) OwnSkillsOn(_ context.Context, uid, scope int64) (map[string]bool, error) {
	var names []string
	if err := f.db.Model(&model.Skill{}).Joins("JOIN workspace_skills ON workspace_skills.skill_id = skills.id").
		Where("skills.user_id = ? AND workspace_skills.workspace_id = ?", uid, scope).Pluck("skills.name", &names).Error; err != nil {
		return nil, err
	}
	on := map[string]bool{}
	for _, n := range names {
		on[n] = true
	}
	return on, nil
}

// An add-on writes an account skill's files first, creates it in its own
// transaction, turns it on, reads it back with its files, and deletes it,
// with the files to purge after; a name the account has is refused.
func TestAddOnAccountSkills(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{TranslateError: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&model.Skill{}, &model.SkillFile{}, &model.WorkspaceSkill{}); err != nil {
		t.Fatal(err)
	}
	f := &fakeAddOnAccountSkills{db: db, blobs: map[string][]byte{}}
	id := int64(100)
	a := AddOnAccountSkills(func() AddOnAccountSkiller { return f }, func() int64 { id++; return id })
	ctx := context.Background()
	files := []addon.SkillFile{{Path: "SKILL.md", Content: []byte("---\ndescription: d\n---\n")}, {Path: "a.md", Content: []byte("a")}}

	w, err := a.Write(ctx, 7, addon.NewAccountSkill{Name: "lint", Description: "d", Source: addon.SkillSource{Type: "github", Repo: "o/r"}, Files: files})
	if err != nil || len(w.Keys) != 2 {
		t.Fatalf("write %+v, %v", w, err)
	}
	if err := db.Transaction(func(tx *gorm.DB) error {
		if sums, err := a.Sums(tx, 7, "lint"); err != nil || sums != "" {
			t.Errorf("sums before %q, %v", sums, err)
		}
		if err := a.Create(tx, w); err != nil {
			return err
		}
		return a.TurnOn(tx, 7, w.ID, 70)
	}); err != nil {
		t.Fatal(err)
	}
	got, err := a.Get(ctx, 7, "lint")
	if err != nil || got.ID != w.ID || got.Description != "d" || got.Source.Repo != "o/r" || got.Linked || len(got.Files) != 2 || string(got.Files[1].Content) != "a" {
		t.Fatalf("get %+v, %v", got, err)
	}
	if got.Sums != a.FileSums(files) {
		t.Errorf("sums %q, want those of its files %q", got.Sums, a.FileSums(files))
	}
	if sums, err := a.Sums(db, 7, "lint"); err != nil || sums != got.Sums {
		t.Errorf("sums in a transaction %q, %v", sums, err)
	}
	var on int64
	db.Model(&model.WorkspaceSkill{}).Where("skill_id = ? AND workspace_id = 70", w.ID).Count(&on)
	if on != 1 || a.TurnOn(db, 7, w.ID, 70) != nil {
		t.Errorf("on %d; turning it on again must pass", on)
	}
	if names, err := a.On(ctx, 7, 70); err != nil || !names["lint"] || len(names) != 1 {
		t.Errorf("on in 70: %v, %v", names, err)
	}
	if names, err := a.On(ctx, 7, 71); err != nil || len(names) != 0 {
		t.Errorf("on in 71: %v, %v", names, err)
	}

	again, _ := a.Write(ctx, 7, addon.NewAccountSkill{Name: "lint", Files: files})
	if err := a.Create(db, again); !errors.Is(err, addon.ErrSkillNameTaken) {
		t.Errorf("a name taken: %v", err)
	}
	if err := a.Create(db, addon.WrittenSkill{ID: 1}); err == nil {
		t.Error("a skill Write did not write was created")
	}
	if _, err := a.Get(ctx, 8, "lint"); !errors.Is(err, addon.ErrNotFound) {
		t.Errorf("another account's: %v", err)
	}
	if _, err := a.Delete(db, 8, w.ID); !errors.Is(err, addon.ErrNotFound) {
		t.Errorf("another account deleted it: %v", err)
	}
	keys, err := a.Delete(db, 7, w.ID)
	if err != nil || len(keys) != 2 {
		t.Fatalf("delete %v, %v", keys, err)
	}
	if _, err := a.Get(ctx, 7, "lint"); !errors.Is(err, addon.ErrNotFound) {
		t.Errorf("a deleted skill: %v", err)
	}
	a.Purge(keys)
	if len(f.purged) != 2 {
		t.Errorf("purged %v", f.purged)
	}
}

// The account skills an add-on reads and writes go through the server's
// own skill store: a skill written, created and turned on reads back with
// its files, on in its workspace, and is deleted with them; a file whose
// blob is gone fails the read, and a write that cannot store a file leaves
// none behind.
func TestAddOnAccountSkills_OverTheServersStore(t *testing.T) {
	e := newSkillEnv(t)
	as := AddOnAccountSkills(func() AddOnAccountSkiller { return e.c }, e.c.idgen.NextID)
	if _, err := as.Get(e.ctx, skUser, "deploy"); !errors.Is(err, addon.ErrNotFound) {
		t.Fatalf("a skill the account has not: %v", err)
	}
	files := []addon.SkillFile{{Path: "SKILL.md", Content: []byte(md("deploy", "Deploys."))}, {Path: "notes.md", Content: []byte("n")}}
	w, err := as.Write(e.ctx, skUser, addon.NewAccountSkill{Name: "deploy", Description: "Deploys.", Files: files})
	if err != nil || len(w.Keys) != 2 || e.blobs(t) != 2 {
		t.Fatalf("written %+v, %v, %d blobs", w, err, e.blobs(t))
	}
	if err := e.db.Transaction(func(tx *gorm.DB) error {
		if err := as.Create(tx, w); err != nil {
			return err
		}
		return as.TurnOn(tx, skUser, w.ID, skWS)
	}); err != nil {
		t.Fatal(err)
	}
	got, err := as.Get(e.ctx, skUser, "deploy")
	if err != nil || got.ID != w.ID || got.Description != "Deploys." || !reflect.DeepEqual(got.Files, files) || got.Sums == "" {
		t.Fatalf("read back %+v, %v", got, err)
	}
	if on, err := as.On(e.ctx, skUser, skWS); err != nil || !on["deploy"] {
		t.Fatalf("on in alpha: %v, %v", on, err)
	}
	if uid, scope, err := e.c.SkillOwner(e.ctx, skWS, skUserStr); err != nil || uid != skUser || scope != skWS {
		t.Fatalf("the owner of alpha: %d, %d, %v", uid, scope, err)
	}

	var notes model.SkillFile
	if err := e.db.Where("skill_id = ? AND path = ?", w.ID, "notes.md").Take(&notes).Error; err != nil {
		t.Fatal(err)
	}
	if err := e.c.skillStorage.Delete(notes.StorageID); err != nil {
		t.Fatal(err)
	}
	var unread *SkillFileReadError
	if _, err := as.Get(e.ctx, skUser, "deploy"); !errors.As(err, &unread) || unread.Path != "notes.md" || !strings.HasPrefix(err.Error(), "read notes.md: ") || errors.Unwrap(err) == nil {
		t.Fatalf("a file whose blob is gone: %v", err)
	}

	var keys []string
	if err := e.db.Transaction(func(tx *gorm.DB) error {
		keys, err = as.Delete(tx, skUser, w.ID)
		return err
	}); err != nil || len(keys) != 2 {
		t.Fatalf("deleted: %v, %v", keys, err)
	}
	as.Purge(keys)
	if n := e.blobs(t); n != 0 {
		t.Fatalf("%d blobs left after the purge", n)
	}

	e.c.skillStorage = &failingStorage{Service: e.c.skillStorage, failAfter: 1}
	if _, err := as.Write(e.ctx, skUser, addon.NewAccountSkill{Name: "lint", Files: files}); err == nil || !strings.Contains(err.Error(), "disk full") {
		t.Fatalf("a write that cannot store a file: %v", err)
	}
	if n := e.blobs(t); n != 0 {
		t.Fatalf("a failed write left %d blobs", n)
	}

	// A skill written with no time is written as of now.
	e.c.skillStorage = e.c.skillStorage.(*failingStorage).Service
	if _, rows, _, err := e.c.WriteAccountSkill(e.ctx, model.Skill{ID: 9, UserID: skUser, Name: "x"}, []SkillContent{{Path: "SKILL.md", Content: []byte(md("x", "X."))}}); err != nil || rows[0].CreatedAt.IsZero() {
		t.Fatalf("written with no time: %+v, %v", rows, err)
	}
	// Reads that fail say so.
	e.save(t, skWS, "lint", "SKILL.md", md("lint", "Lint."))
	failOn(e.db, "query", "skill_files")
	if _, err := as.Get(e.ctx, skUser, "lint"); err == nil || errors.Is(err, addon.ErrNotFound) || errors.As(err, &unread) {
		t.Fatalf("its files unread: %v", err)
	}
	failOn(e.db, "query", "skills")
	if _, err := as.On(e.ctx, skUser, skWS); err == nil {
		t.Fatal("the skills on unread")
	}
}

// An add-on's files go to the server's skill storage, and come back as
// they were.
func TestAddOnSkillFiles(t *testing.T) {
	st, err := storage.NewNested(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	f := AddOnSkillFiles(st)
	if err := f.Save("t-1/skill-1/a", []byte("hello")); err != nil {
		t.Fatal(err)
	}
	if got, err := f.Load("t-1/skill-1/a"); err != nil || string(got) != "hello" {
		t.Fatalf("loaded %q, %v", got, err)
	}
	if err := f.Delete("t-1/skill-1/a"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Load("t-1/skill-1/a"); err == nil {
		t.Fatal("a deleted file loaded")
	}
}

// The server's import refuses for an add-on as for the account: with no
// importer, or more skills named than one import takes.
func TestFetchSkillImport_Refusals(t *testing.T) {
	e := newSkillEnv(t)
	_, err := e.c.FetchSkillImport(e.ctx, skUser, "u", make([]string, skillimport.MaxSelected+1), false)
	wantSkillErr(t, err, SkillInvalid, "choose at most")
	e.c.skillImport = nil
	_, err = e.c.FetchSkillImport(e.ctx, skUser, "u", nil, false)
	wantSkillErr(t, err, SkillUpstream, "importing skills is not available on this server")
}
