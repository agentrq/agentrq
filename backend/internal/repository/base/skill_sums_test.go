// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"errors"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"github.com/agentrq/agentrq/backend/internal/data/model"
)

// Two skills are the same when their files are, by path and content, in any
// order; a link to a teammate's skill is never the same as one with files,
// and an account skill is told apart from a name the account does not have.
func TestSkillSums(t *testing.T) {
	a := []model.SkillFile{{Path: "SKILL.md", SHA256: "1"}, {Path: "ref.md", SHA256: "2"}}
	b := []model.SkillFile{{Path: "ref.md", SHA256: "2"}, {Path: "SKILL.md", SHA256: "1"}}
	if SkillFileSums(a) != SkillFileSums(b) {
		t.Error("the same files in another order sum differently")
	}
	if SkillFileSums(a) == SkillFileSums([]model.SkillFile{{Path: "SKILL.md", SHA256: "1"}, {Path: "ref.md", SHA256: "3"}}) {
		t.Error("another content sums the same")
	}
	if SkillFileSums(a) == SkillFileSums([]model.SkillFile{{Path: "SKILL.md", SHA256: "1"}, {Path: "other.md", SHA256: "2"}}) {
		t.Error("another path sums the same")
	}
	if got := OwnSkillSums(model.Skill{LinkedSkillID: 7}, a); got != "link" {
		t.Errorf("a link sums %q, want link", got)
	}
	if got := OwnSkillSums(model.Skill{}, a); got != "+"+SkillFileSums(a) || got == "" {
		t.Errorf("an own skill sums %q", got)
	}
	if OwnSkillSums(model.Skill{}, nil) == "" {
		t.Error("an own skill with no files sums as a name the account does not have")
	}
}

// LockUser holds a present account's row; a missing one is ErrNotFound, and
// a failing database its error.
func TestLockUser(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file::memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := LockUser(db, 1); err == nil || errors.Is(err, ErrNotFound) {
		t.Errorf("with no users table: %v, want the database's error", err)
	}
	if err := db.AutoMigrate(&model.User{}); err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&model.User{ID: 1, Email: "a@example.com"}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Transaction(func(tx *gorm.DB) error { return LockUser(tx, 1) }); err != nil {
		t.Errorf("an account: %v", err)
	}
	if err := LockUser(db, 2); !errors.Is(err, ErrNotFound) {
		t.Errorf("no such account: %v, want ErrNotFound", err)
	}
}
