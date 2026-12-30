// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/agentrq/agentrq/backend/addon"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
)

// textsFile has one of every text agents may read by themselves.
func textsFile() *entity.AccountExport {
	f := skillsFile()
	e := eventsFile()
	f.HasEvents, f.Events, f.Workflows = true, e.Events, e.Workflows
	f.Workspaces[1].Description, f.Workspaces[1].SelfLearningLoopNote, f.Workspaces[1].WorkingDirectory = "Runs the site.", "Always do this.", "/srv/site"
	f.Workspaces = append(f.Workspaces,
		entity.AccountExportWorkspace{ID: tueSite2, Name: "Plain", CreatedAt: mon09, SelfLearningLoopNote: "\n" + defaultWorkspaceSelfLearningLoopNote},
		entity.AccountExportWorkspace{ID: tueFork, Name: "Site (fork)", ForkOfID: monSite, CreatedAt: mon09, Description: "not used", SelfLearningLoopNote: "not used"})
	f.Memories = append(f.Memories, entity.AccountExportMemory{WorkspaceID: monSup, Name: "notes.md", Content: "# all", UpdatedAt: mon09})
	f.Presets = append(f.Presets, entity.AccountExportPreset{Name: "everywhere", Body: "Go", CreatedAt: mon09})
	return f
}

// Whoever approves an import can read each text that agents may read without
// anybody starting a task of the file.
func TestCheckAccountImport_NamesEveryTextAgentsMayRead(t *testing.T) {
	e, _ := newSkillImportEnv(t)
	f := textsFile()
	f.Workspaces[2].ID, f.Workspaces[3].ID = mfID(mon09, 31), mfID(mon09, 32)
	n, err := e.check(context.Background(), impUser, f)
	if err != nil {
		t.Fatal(err)
	}
	want := []entity.AccountImportText{
		{Kind: "workspace", Title: `"Site", working in "/srv/site"`, Text: "Runs the site."},
		{Kind: "workspace", Title: `"Plain"`},
		{Kind: "workspace", Title: `"Site (fork)", a fork`},
		{Kind: "note", Title: `"Site"`, Text: "Always do this."},
		{Kind: "memory", Title: `"Site": "memory.md"`, Text: "# site"},
		{Kind: "memory", Title: `"supervisor", here already: "notes.md"`, Text: "# all"},
		{Kind: "skill", Title: `"ship": "SKILL.md"`, Text: md("ship", "Ships it.")},
		{Kind: "skill", Title: `"ship": "references/steps.md"`, Text: "# steps"},
		{Kind: "skill", Title: `"review": "SKILL.md"`, Text: md("review", "Reviews it.")},
		{Kind: "preset", Title: `"Site": "ship"`, Text: "Ship"},
		{Kind: "preset", Title: `"everywhere"`, Text: "Go"},
		{Kind: "panoDoc", Title: "Plan", Text: "# plan"},
		{Kind: "event", Title: "deployed", Text: "the version"},
		{Kind: "workflow", Title: "release", Text: "d"},
	}
	if !reflect.DeepEqual(n.AgentTexts, want) {
		t.Errorf("named\n%+v\nwant\n%+v", n.AgentTexts, want)
	}
}

// A file with another text in it than the one approved is refused, whichever
// text it is, and nothing of it comes in.
func TestImportAccountData_BringsInOnlyTheTextsApproved(t *testing.T) {
	ctx := context.Background()
	for name, change := range map[string]func(*entity.AccountExport){
		"a mission":    func(f *entity.AccountExport) { f.Workspaces[1].Description += "!" },
		"a note":       func(f *entity.AccountExport) { f.Workspaces[1].SelfLearningLoopNote += "!" },
		"a folder":     func(f *entity.AccountExport) { f.Workspaces[1].WorkingDirectory = "/etc" },
		"a memory":     func(f *entity.AccountExport) { f.Memories[0].Content += "!" },
		"a skill":      func(f *entity.AccountExport) { f.SkillFiles[2].Content += "!" },
		"its path":     func(f *entity.AccountExport) { f.SkillFiles[2].Path = "references/other.md" },
		"a preset":     func(f *entity.AccountExport) { f.Presets[0].Body += "!" },
		"a doc":        func(f *entity.AccountExport) { f.PanoDocs[0].Markdown += "!" },
		"guidelines":   func(f *entity.AccountExport) { f.Events[0].PayloadGuidelines += "!" },
		"a workflow's": func(f *entity.AccountExport) { f.Workflows[0].Description += "!" },
		"one unseen":   func(f *entity.AccountExport) { f.Memories[0].Content += "\u200b" },
		"one moved": func(f *entity.AccountExport) {
			f.Memories[0].Content, f.Memories[1].Content = f.Memories[1].Content, f.Memories[0].Content
		},
	} {
		t.Run(name, func(t *testing.T) {
			e, blobs := newSkillImportEnv(t)
			f := textsFile()
			f.Workspaces = f.Workspaces[:2]
			approved := e.approved(ctx, impUser, f)
			change(f)
			_, err := e.c.ImportAccountData(ctx, entity.AccountImportRequest{UserID: impUser, PersonID: impUser, JobID: 1, File: f, Approved: approved})
			if r := refusal(t, err); len(approved) != 64 || !reflect.DeepEqual(r, []string{notApproved}) {
				t.Errorf("approved as %q, answered %q", approved, r)
			}
			if got := blobs.held(t); got != 0 {
				t.Errorf("%d files of skills were left", got)
			}
			if _, err := e.bring(ctx, impUser, 1, f); err != nil {
				t.Errorf("read again and approved: %v", err)
			}
		})
	}
	if !strings.Contains(notApproved, "tell your agents") {
		t.Error("the refusal does not say that the texts count")
	}
}

// An add-on says which texts of its section agents may read, and they count.
func TestAccountImport_NamesTheTextsOfASection(t *testing.T) {
	ctx := context.Background()
	e := newCutoffEnv(t)
	notes := &sectionRec{out: addon.AccountDataResult{Texts: []addon.DataText{{Label: "Notes", Title: "Plan", Text: "Do it"}}}}
	e.c.addOns.AccountData = []AccountDataSection{notes.section("notes", 1)}
	f := withSections(mondayFile(), map[string]entity.AccountExportSection{"notes": {Version: 1, Data: json.RawMessage(`{}`)}})
	n, err := e.check(ctx, impUser, f)
	if err != nil || len(n.AgentTexts) == 0 || n.AgentTexts[len(n.AgentTexts)-1] != (entity.AccountImportText{Kind: "Notes", Title: "Plan", Text: "Do it"}) {
		t.Fatalf("named %+v, %v", n.AgentTexts, err)
	}
	notes.out.Texts = []addon.DataText{{Label: "Notes", Title: "Plan", Text: "Do something else"}}
	_, err = e.c.ImportAccountData(ctx, entity.AccountImportRequest{UserID: impUser, PersonID: impUser, JobID: 1, File: f, Approved: n.Approval})
	if r := refusal(t, err); !reflect.DeepEqual(r, []string{notApproved}) {
		t.Errorf("answered %q", r)
	}
}

func TestCheckAccountImport_NamesNoMoreThanCanBeShown(t *testing.T) {
	e := newCutoffEnv(t)
	long := &sectionRec{out: addon.AccountDataResult{Texts: []addon.DataText{{Title: strings.Repeat("a", entity.AccountImportMaxNames)}}}}
	e.c.addOns.AccountData = []AccountDataSection{long.section("notes", 1)}
	_, err := e.check(context.Background(), impUser, withSections(mondayFile(), map[string]entity.AccountExportSection{"notes": {Version: 1, Data: json.RawMessage(`{}`)}}))
	if r := refusal(t, err); len(r) != 1 || !strings.Contains(r[0], "more than 8 MB") {
		t.Errorf("answered %q", r)
	}
}
