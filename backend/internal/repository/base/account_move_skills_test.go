// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"gorm.io/gorm"

	"github.com/agentrq/agentrq/backend/internal/data/model"
)

// A move leaves a row for each skill that came with it, and none when no skill
// got another name.
func TestMoveAccount_ListsTheSkillsThatMoved(t *testing.T) {
	for name, renamed := range map[string]bool{"one renamed": true, "none renamed": false} {
		t.Run(name, func(t *testing.T) {
			forEachAccountMoveDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
				ctx := context.Background()
				mustCreate(t, db, &model.Skill{ID: 1, UserID: amFrom, Name: "release"}, &model.Skill{ID: 2, UserID: amFrom, Name: "check"},
					&model.Skill{ID: 3, UserID: amTo, Name: "other"})
				if renamed {
					mustCreate(t, db, &model.Skill{ID: 4, UserID: amTo, Name: "release"})
				}
				holdMove(t, r)
				if _, err := r.MoveAccount(ctx, amRequest, time.Now(), allowed, nobodyUsed); err != nil {
					t.Fatal(err)
				}
				got, err := r.ListMovedSkills(ctx)
				if err != nil {
					t.Fatal(err)
				}
				var want []model.MovedSkill
				if renamed {
					want = []model.MovedSkill{{SkillID: 1, UserID: amTo, Name: "release-2", FormerName: "release"}, {SkillID: 2, UserID: amTo, Name: "check"}}
				}
				if !slices.Equal(got, want) {
					t.Fatalf("listed %+v, want %+v", got, want)
				}
				if done, err := r.FollowAccountMove(ctx, amFrom); err != nil || !done {
					t.Errorf("the rest waits for the files: %v, %v", done, err)
				}
				// Neither account takes part in another move before they are done.
				again := amRequest
				again.UserID, again.ToUserID = amTo, amOther
				if err := r.HoldAccountMove(ctx, again, time.Now().Add(time.Minute), allowed); renamed != errors.Is(err, ErrAccountMoving) {
					t.Errorf("moving on: %v", err)
				}
			})
		})
	}
}

func TestSaveMovedSkillFile(t *testing.T) {
	forEachAccountMoveDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		ctx := context.Background()
		if err := db.Where("1 = 1").Delete(&model.DeletedFile{}).Error; err != nil {
			t.Fatal(err)
		}
		mustCreate(t, db, &model.Skill{ID: 1, UserID: amTo, Name: "release-2"}, &model.MovedSkill{SkillID: 1, UserID: amTo, Name: "release-2", FormerName: "release"},
			&model.SkillFile{ID: 10, SkillID: 1, Path: "SKILL.md", StorageID: "old", SizeBytes: 5, Version: 3},
			&model.SkillFile{ID: 11, SkillID: 1, Path: "b.md", StorageID: "b", SizeBytes: 7, Version: 1})
		next := func(want int64) model.SkillFile {
			t.Helper()
			f, err := r.NextMovedSkillFile(ctx, 1)
			if err != nil || f.ID != want {
				t.Fatalf("the next file is %d, want %d: %v", f.ID, want, err)
			}
			return f
		}
		read := next(10)
		now := read
		now.StorageID, now.SizeBytes, now.SHA256 = "new", 9, "sum"
		edited := read
		edited.Version = 2
		gone := read
		gone.SkillID = 99
		for name, f := range map[string]model.SkillFile{"edited": edited, "of a skill that is gone": gone} {
			for _, to := range []model.SkillFile{now, f} {
				if err := r.SaveMovedSkillFile(ctx, f, to); !errors.Is(err, ErrVersionConflict) {
					t.Errorf("a file %s: %v", name, err)
				}
			}
		}
		before := everyRow(t, db)
		failEach(t, db, func() error { return r.SaveMovedSkillFile(ctx, read, now) }, func(n int) {
			for table, rows := range before {
				if after := everyRow(t, db)[table]; !slices.Equal(rows, after) {
					t.Fatalf("statement %d failed, and %s is %v, want %v", n, table, after, rows)
				}
			}
		})
		var f model.SkillFile
		var s model.Skill
		if err := errors.Join(db.Take(&f, 10).Error, db.Take(&s, 1).Error); err != nil || f.StorageID != "new" || f.Version != 4 || f.SHA256 != "sum" || s.TotalBytes != 16 {
			t.Errorf("saved %+v of %+v: %v", f, s, err)
		}
		if n := countRows(db, &model.DeletedFile{}, "store = ? AND storage_key = ?", model.FileStoreSkills, "old"); n != 1 {
			t.Error("what it kept before is not listed to be removed")
		}
		if err := r.SaveMovedSkillFile(ctx, f, now); !errors.Is(err, ErrVersionConflict) {
			t.Errorf("a second time: %v", err)
		}
		// One that stays as it is is done too.
		b := next(11)
		if err := r.SaveMovedSkillFile(ctx, b, b); err != nil {
			t.Fatal(err)
		}
		if _, err := r.NextMovedSkillFile(ctx, 1); !errors.Is(err, ErrNotFound) {
			t.Errorf("after the last: %v", err)
		}
		// Only what was listed goes.
		mustCreate(t, db, &model.MovedSkill{SkillID: 2, UserID: amOther, Name: "a"})
		failEach(t, db, func() error { return r.EndMovedSkills(ctx, amTo, []int64{1, 2}) }, func(int) {})
		if left, err := r.ListMovedSkills(ctx); err != nil || len(left) != 1 || left[0].UserID != amOther {
			t.Errorf("left %+v: %v", left, err)
		}
	})
}

func TestSkillNames(t *testing.T) {
	if got := SkillNames(map[string]string{"release": "release-2"})("/release skill://release /check /release-2"); got != "/release-2 skill://release-2 /check /release-2" {
		t.Errorf("it says %q", got)
	}
}
