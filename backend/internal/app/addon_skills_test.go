// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"strings"
	"testing"

	"github.com/agentrq/agentrq/backend/internal/service/skill"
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
