// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"fmt"
	"strings"
	"testing"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/service/skillimport"
)

// progressLog records what an import's progress was told, as "done/total".
type progressLog []string

func (l *progressLog) tell(done, total int) { *l = append(*l, fmt.Sprintf("%d/%d", done, total)) }

func (l progressLog) String() string { return strings.Join(l, " ") }

// An import tells its progress the files it will save, those of a skill
// skipped for its name left out, and then each one stored.
func TestSkills_ImportTellsItsProgress(t *testing.T) {
	e := newSkillEnv(t)
	e.save(t, skWS, "tdd", "SKILL.md", md("tdd", "Our own."))
	e.importer.res = githubResult(
		importedSkill("debug", "Debug.", skillimport.File{Path: "trace.md", Content: []byte("trace")}),
		importedSkill("tdd", "Theirs.", skillimport.File{Path: "cycle.md", Content: []byte("c")}),
	)
	var log progressLog
	if _, err := e.c.ImportSkills(e.ctx, entity.ImportSkillsRequest{UserID: skUserStr, URL: "u", Progress: log.tell}); err != nil {
		t.Fatal(err)
	}
	if log.String() != "0/2 1/2 2/2" {
		t.Errorf("progress %s", log)
	}

	log = nil
	if _, err := e.c.ImportSkills(e.ctx, entity.ImportSkillsRequest{UserID: skUserStr, URL: "u", Overwrite: true, Progress: log.tell}); err != nil {
		t.Fatal(err)
	}
	if log.String() != "0/4 1/4 2/4 3/4 4/4" {
		t.Errorf("overwrite progress %s", log)
	}
}

func TestTeamSkills_ImportTellsItsProgress(t *testing.T) {
	e := newTeamSkillEnv(t)
	e.mustCreate(t, "deploy")
	e.importer.res = githubResult(importedSkill("deploy", "Theirs."), importedSkill("review", "Review it.", skillimport.File{Path: "checklist.md", Content: []byte("c")}))
	var log progressLog
	req := entity.ImportTeamSkillsRequest{TeamSkillsRequest: e.member(skOther), URL: "u", Progress: log.tell}
	if _, err := e.ts.ImportTeamSkills(e.ctx, req); err != nil {
		t.Fatal(err)
	}
	if log.String() != "0/2 1/2 2/2" {
		t.Errorf("progress %s", log)
	}
}
