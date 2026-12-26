// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"context"
	"testing"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
)

// turnedOffMeanwhile turns a skill off right after it is read by name: what
// another request does while this one is still working.
type turnedOffMeanwhile struct{ base.Repository }

func (r turnedOffMeanwhile) GetSkill(ctx context.Context, userID int64, name string) (model.Skill, error) {
	s, err := r.Repository.GetSkill(ctx, userID, name)
	if err == nil {
		err = r.Repository.SetSkillDisabled(ctx, s.ID, true)
	}
	return s, err
}

func TestWritingASkillsFilesDoesNotTurnItBackOn(t *testing.T) {
	e := newSkillEnv(t)
	e.save(t, skWS, "tdd", "SKILL.md", md("tdd", "first"))
	e.save(t, skWS, "tdd", "notes.md", "n")
	stored := e.c.repository

	off := func(when string) {
		t.Helper()
		s, err := stored.GetSkill(e.ctx, skUser, "tdd")
		if err != nil || !s.Disabled {
			t.Errorf("after %s: %+v, %v, want it still off", when, s, err)
		}
		if err := stored.SetSkillDisabled(e.ctx, s.ID, false); err != nil {
			t.Fatal(err)
		}
	}
	e.c.repository = turnedOffMeanwhile{stored}
	if rs := e.save(t, skWS, "tdd", "SKILL.md", md("tdd", "second")); rs.Skill.Enabled || rs.Skill.Description != "second" {
		t.Errorf("saved = %+v", rs.Skill)
	}
	off("saving SKILL.md")
	e.save(t, skWS, "tdd", "more.md", "m")
	off("saving another file")
	if _, err := e.c.DeleteSkillFile(e.ctx, entity.DeleteSkillFileRequest{WorkspaceID: skWS, UserID: skUserStr, Name: "tdd", Path: "notes.md"}); err != nil {
		t.Fatal(err)
	}
	off("deleting a file")
}
