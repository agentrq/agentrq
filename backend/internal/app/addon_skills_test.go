// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"context"
	"errors"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/internal/controller/crud"
	"github.com/agentrq/agentrq/backend/internal/service/skill"
	"github.com/agentrq/agentrq/backend/internal/service/skillimport"
)

// An add-on's skill rules are an account skill's: the same names, paths,
// frontmatter and limits, the limits as skills.* set them at the call.
func TestAddOnSkillRules(t *testing.T) {
	r := addOnSkillRules()
	if r.FileName != "SKILL.md" {
		t.Errorf("file name %q", r.FileName)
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

type fakeImporter struct {
	uid  int64
	url  string
	only []string
	list bool
	res  *skillimport.Result
	err  error
}

func (f *fakeImporter) FetchSkillImport(_ context.Context, uid int64, rawURL string, only []string, list bool) (*skillimport.Result, error) {
	f.uid, f.url, f.only, f.list = uid, rawURL, only, list
	return f.res, f.err
}

// An add-on's import is the account's: what it found, as addon's types,
// and its refusals with the status the skill routes answer them with.
func TestAddOnSkillImport(t *testing.T) {
	imp := &fakeImporter{res: &skillimport.Result{
		Host: "github", Repo: "o/r", Ref: "main", Commit: "abc", TooLarge: true,
		Skills:     []skillimport.Skill{{Name: "a", Description: "A.", Dir: "skills/a", Files: []skillimport.File{{Path: "SKILL.md", Content: []byte("x")}}}},
		Skipped:    []skillimport.Skip{{Name: "b", Path: "skills/b", Reason: "too large"}},
		Candidates: []skillimport.Candidate{{Name: "c", Path: "skills/c", SkillBytes: 9, Reason: "r"}},
	}}
	fetch := addOnSkillImport(func() skillImporter { return imp })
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
		{&crud.SkillError{Kind: crud.SkillInvalid, Message: "not a repository"}, http.StatusUnprocessableEntity},
		{&crud.SkillError{Kind: crud.SkillUpstream, Message: "GitHub is down"}, http.StatusBadGateway},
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
