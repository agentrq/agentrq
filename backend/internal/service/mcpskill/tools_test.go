// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcpskill

import (
	"errors"
	"io/fs"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
)

// toolsSkill is a skill with a table of three tools, a reference for two,
// and a line about one outside them.
func toolsSkill() fstest.MapFS {
	return fstest.MapFS{
		"skills/s/SKILL.md": {Data: []byte("---\nname: s\ndescription: Tasks and projects.\n---\n\n" +
			"| Tool | Use |\n|---|---|\n| `task` | Tasks |\n| `project` | Projects |\n| `help` | Help |\n")},
		"skills/s/references/task.md":    {Data: []byte("# task\n")},
		"skills/s/references/project.md": {Data: []byte("# project\n")},
		"skills/s/references/other.md":   {Data: []byte("# other\nSee the project tool.\n")},
	}
}

var projectTrims = []Trim{
	{Tool: "project", File: "skills/s/SKILL.md", Text: "Tasks and projects.", Instead: "Tasks."},
	{Tool: "project", File: "skills/s/references/other.md", Text: "\nSee the project tool."},
	// Another tool's trim is left alone while that tool is there.
	{Tool: "task", File: "skills/s/references/task.md", Text: "not in the file"},
}

// A server without a tool serves the skill without its row, its reference
// and its trims; one with every tool serves the skill as written.
func TestForTools(t *testing.T) {
	without := ForTools(toolsSkill(), "skills", "skills/s/SKILL.md", []string{"task", "help"}, projectTrims)
	files := without.Files()
	if _, ok := files["skill://s/references/project.md"]; ok {
		t.Error("the missing tool's reference is served")
	}
	skill := string(files["skill://s/SKILL.md"])
	if strings.Contains(skill, "project") || !strings.Contains(skill, "| `task` |") || !strings.Contains(skill, "| `help` |") || !strings.Contains(skill, "description: Tasks.") {
		t.Errorf("SKILL.md = %q", skill)
	}
	if got := string(files["skill://s/references/other.md"]); got != "# other\n" {
		t.Errorf("other.md = %q", got)
	}

	all := ForTools(toolsSkill(), "skills", "skills/s/SKILL.md", []string{"task", "project", "help"}, projectTrims)
	for name, f := range toolsSkill() {
		uri := "skill://" + strings.TrimPrefix(name, "skills/")
		if got := all.Files()[uri]; string(got) != string(f.Data) {
			t.Errorf("with every tool, %s = %q", uri, got)
		}
	}
}

func TestMissingTools(t *testing.T) {
	if got := MissingTools(toolsSkill(), "skills/s/SKILL.md", []string{"task"}); !slices.Equal(got, []string{"project", "help"}) {
		t.Errorf("MissingTools = %v", got)
	}
	defer func() {
		if recover() == nil {
			t.Error("MissingTools did not panic without the skill")
		}
	}()
	MissingTools(fstest.MapFS{}, "skills/s/SKILL.md", nil)
}

// brokenFS fails every read.
type brokenFS struct{}

func (brokenFS) Open(string) (fs.File, error) { return nil, fs.ErrPermission }

func TestWithoutToolsPassesOnAReadError(t *testing.T) {
	if _, err := WithoutTools(brokenFS{}, "skills/s/SKILL.md", []string{"project"}, nil); !errors.Is(err, fs.ErrPermission) {
		t.Fatalf("WithoutTools = %v, want the read's error", err)
	}
}

// A trim whose text is gone, or found twice, is refused, so a skill edited
// from under it fails rather than keep naming the tool.
func TestWithoutToolsRefusesATrimThatMissesItsText(t *testing.T) {
	for name, trim := range map[string]Trim{
		"gone":     {Tool: "project", File: "skills/s/SKILL.md", Text: "no such words"},
		"twice":    {Tool: "project", File: "skills/s/SKILL.md", Text: "| `"},
		"no file":  {Tool: "project", File: "skills/s/references/none.md", Text: "x"},
		"its file": {Tool: "project", File: "skills/s/references/project.md", Text: "# project"},
	} {
		if _, err := WithoutTools(toolsSkill(), "skills/s/SKILL.md", []string{"project"}, []Trim{trim}); err == nil || !strings.Contains(err.Error(), "exactly once") {
			t.Errorf("%s: WithoutTools = %v", name, err)
		}
	}
	defer func() {
		if recover() == nil {
			t.Error("ForTools did not panic on a broken trim")
		}
	}()
	ForTools(toolsSkill(), "skills", "skills/s/SKILL.md", nil, []Trim{{Tool: "project", File: "skills/s/SKILL.md", Text: "no such words"}})
}
