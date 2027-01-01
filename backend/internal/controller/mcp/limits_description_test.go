// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/agentrq/agentrq/backend/internal/controller/agenttask"
	"github.com/agentrq/agentrq/backend/internal/controller/crud"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/service/a2ui"
	"github.com/agentrq/agentrq/backend/internal/service/mcp"
	"github.com/agentrq/agentrq/backend/internal/service/skill"
)

// An agent learns a name or value limit from a tool's description or a field's
// help, never first from a refusal. The text repeats the limit, so each is
// compared with what enforces it.
func TestLimitsAreStatedBeforeTheyRefuse(t *testing.T) {
	ps := &WorkspaceServer{}
	descriptions := map[string]string{}
	for _, tool := range toolsOverTheWire(t) {
		name, _ := tool["name"].(string)
		descriptions[name], _ = tool["description"].(string)
	}
	help := func(actions []ToolAction, action string) string {
		return ActionHelp("tool", actions, action).Content[0].(*mcp.TextContent).Text
	}

	memoryName := fmt.Sprintf("at most %d characters, a workspace id in front not counted", MaxMemoryNameLength)
	catalogs := []string{`"` + a2uiVersion + `"`, a2ui.BasicCatalogID, a2ui.AgentRQCatalogID, fmt.Sprintf("%d KiB", a2ui.MaxBytes>>10), fmt.Sprintf("%d components", a2ui.MaxComponents), fmt.Sprintf("%d levels deep", a2ui.MaxDepth)}
	title, _ := reflect.TypeFor[model.Task]().FieldByName("Title")
	_, width, _ := strings.Cut(title.Tag.Get("gorm"), "varchar(")
	width, _, _ = strings.Cut(width, ")")
	file := fmt.Sprintf("A file may be %d MB unless the server is set otherwise", entity.DefaultAttachmentMaxMB)
	query := fmt.Sprintf("%d to %d characters", crud.MinSkillQueryLength, crud.MaxSkillQueryLength)

	for where, c := range map[string]struct {
		text string
		want []string
	}{
		"task description":      {descriptions["task"], append([]string{"a title at most " + width + " characters"}, catalogs...)},
		"task.create help":      {help(ps.taskActions(), "create"), []string{"at most " + width + " characters", file}},
		"task.create blockers":  {help(ps.taskActions(), "create"), []string{fmt.Sprintf("is given this one, at most %d", agenttask.MaxBlockers)}},
		"task blockers help":    {help(ps.taskActions(), "updateBlockerTaskIds"), []string{fmt.Sprintf("at most %d in all", agenttask.MaxBlockers)}},
		"task.reply help":       {help(ps.taskActions(), "reply"), append([]string{file}, catalogs...)},
		"memory description":    {descriptions["memory"], []string{"a name " + memoryName, fmt.Sprintf("a memory at most %d KiB", MaxMemoryBytes/1024)}},
		"memory.load help":      {help(ps.memoryActions(), "load"), []string{memoryName}},
		"memory.save help":      {help(ps.memoryActions(), "save"), []string{".md, " + memoryName}},
		"memory.delete help":    {help(ps.memoryActions(), "delete"), []string{memoryName}},
		"skills description":    {descriptions["skills"], []string{fmt.Sprintf("at most %d characters, its description at most %d, with no < or >; SKILL.md %d KiB, other files %d KiB, %d files per skill", skill.MaxNameLength, skill.MaxDescriptionLength, skill.MaxSkillFileBytes/1024, skill.MaxSubFileBytes/1024, skill.MaxFiles)}},
		"skills.save help":      {help(ps.skillsActions(), "save"), []string{fmt.Sprintf("at most %d characters", skill.MaxPathLength), "with no < or >"}},
		"skills.search help":    {help(ps.skillsActions(), "search"), []string{query}},
		"siteTools description": {descriptions["siteTools"], []string{fmt.Sprintf("%d to %d characters", minSiteToolsQuery, maxSiteToolsQuery)}},
		"pano.save help":        {help(PanoActions(nil, "", 0), "save"), []string{fmt.Sprintf("From 1 to %d.", crud.PanoMaxTTLDays), fmt.Sprintf("at most %d letters", crud.PanoMaxLinkedNameChars), file}},
		"pano.comment help":     {help(PanoActions(nil, "", 0), "comment"), []string{fmt.Sprintf("at most %d KiB", crud.PanoMaxCommentBytes>>10)}},
		"pano.attach help":      {help(PanoActions(nil, "", 0), "attach"), []string{"at most 255 bytes", file}},
		"pano description":      {descriptions["pano"], []string{fmt.Sprintf("%d files of %d MB unless set otherwise", crud.PanoMaxFiles, entity.DefaultAttachmentMaxMB)}},
	} {
		for _, w := range c.want {
			if !strings.Contains(c.text, w) {
				t.Errorf("%s does not say %q:\n%s", where, w, c.text)
			}
		}
	}
}

// A name may start with a workspace id, which the limit does not count.
func TestMemoryNameLimitLeavesOutTheWorkspace(t *testing.T) {
	longest := strings.Repeat("a", MaxMemoryNameLength-len(".md")) + ".md"
	for name, ok := range map[string]bool{
		longest:                   true,
		"0ZzhYQG2qtl/" + longest:  true,
		"a" + longest:             false,
		"0ZzhYQG2qtl/a" + longest: false,
	} {
		if _, err := resolveMemoryName(name); (err == nil) != ok {
			t.Errorf("resolveMemoryName(%q) = %v, want accepted: %v", name, err, ok)
		}
	}
}

// The limits an admin sets are the ones said, not the defaults.
func TestDescriptionsSayTheConfiguredLimits(t *testing.T) {
	memory, file, files := MaxMemoryBytes, skill.MaxSkillFileBytes, skill.MaxFiles
	defer func() { MaxMemoryBytes, skill.MaxSkillFileBytes, skill.MaxFiles = memory, file, files }()
	MaxMemoryBytes, skill.MaxSkillFileBytes, skill.MaxFiles = 32<<10, 128<<10, 512

	for text, want := range map[string]string{
		memoryToolDescription(): "a memory at most 32 KiB",
		skillsToolDescription(): "SKILL.md 128 KiB, other files 64 KiB, 512 files per skill",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("no %q in: %s", want, text)
		}
	}
}
