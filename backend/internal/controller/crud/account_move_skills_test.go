// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mustafaturan/monoflake"
	"gorm.io/gorm"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/data/writepass"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/agentrq/agentrq/backend/internal/service/skill"
	"github.com/agentrq/agentrq/backend/internal/service/storage"
)

const (
	oldNames = "Use /release, skill://release/notes.md and /check. Not /usr/release.\n"
	newNames = "Use /release-2, skill://release-2/notes.md and /check. Not /usr/release.\n"
)

func skillText(name, text string) string {
	return "---\nname: " + name + "\ndescription: Before " + text + "---\n" + text
}

// movedSkillEnv is an account that moved, whose skill "release" is called
// "release-2" now, with every file still to be looked at.
type movedSkillEnv struct {
	*moveEnv
	dir string
	ids map[string]int64
}

func (e *movedSkillEnv) add(t *testing.T, s model.Skill, path, content string) {
	t.Helper()
	f, err := e.c.storeSkillFile(s, path, []byte(content), time.Now())
	f.SkillID = s.ID
	if err := errors.Join(err, e.db.Create(&f).Error); err != nil {
		t.Fatal(err)
	}
	if s.ID != 12 { // the other account's, of the same name
		e.ids[path+" of "+s.Name] = f.ID
	}
}

// forEachMovedSkillDB runs on SQLite, and on Postgres where there is one.
func forEachMovedSkillDB(t *testing.T, fn func(t *testing.T, e *movedSkillEnv)) {
	t.Helper()
	t.Parallel()
	for name, db := range exportDatabases(t) {
		t.Run(name, func(t *testing.T) {
			e := &movedSkillEnv{moveEnv: newMoveEnvOn(t, db), dir: t.TempDir(), ids: map[string]int64{}}
			e.c.moveTimes.stop = time.Minute // these run beside each other
			store, err := storage.NewNested(e.dir)
			if err != nil {
				t.Fatal(err)
			}
			e.c.skillStorage, e.c.idgen = store, &seqIDGen{n: 5000}
			release, check := model.Skill{ID: 10, UserID: movingFrom, Name: "release"}, model.Skill{ID: 11, UserID: movingFrom, Name: "check"}
			theirs, other := model.Skill{ID: 12, UserID: movingTo, Name: "release"}, model.Skill{ID: 13, UserID: movingTo, Name: "other"}
			for _, s := range []model.Skill{release, check, theirs, other} {
				if err := e.db.Create(&s).Error; err != nil {
					t.Fatal(err)
				}
				e.add(t, s, "SKILL.md", skillText(s.Name, oldNames))
			}
			e.add(t, release, "notes.md", oldNames)
			e.add(t, release, "plain.md", "Names nothing.\n")
			e.add(t, check, "notes.md", oldNames)
			e.add(t, theirs, "notes.md", oldNames)
			if err := e.move(); err != nil {
				t.Fatal(err)
			}
			if got := e.state(t); got.State != entity.AccountMoveMoved {
				t.Fatalf("it is %+v", got)
			}
			fn(t, e)
		})
	}
}

// file is a file's row and content, by what it was called before the move.
func (e *movedSkillEnv) file(t *testing.T, of string) (model.SkillFile, string) {
	t.Helper()
	var f model.SkillFile
	if err := e.db.Take(&f, e.ids[of]).Error; err != nil {
		t.Fatalf("%s: %v", of, err)
	}
	raw, err := e.c.skillStorage.LoadRaw(f.StorageID)
	if err != nil {
		t.Errorf("%s: %v", of, err)
	}
	return f, string(raw)
}

// blobs is how many files are in storage.
func (e *movedSkillEnv) blobs(t *testing.T) (n int) {
	t.Helper()
	if err := filepath.WalkDir(e.dir, func(_ string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			n++
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return n
}

// check wants every file with the new names, each written once, those of
// the other account as they were, and nothing left over.
func (e *movedSkillEnv) check(t *testing.T) {
	t.Helper()
	for of, want := range map[string]struct {
		text    string
		version int64
	}{
		"SKILL.md of release": {skillText("release-2", newNames), 2},
		"notes.md of release": {newNames, 2},
		"plain.md of release": {"Names nothing.\n", 1},
		"SKILL.md of check":   {skillText("check", newNames), 2},
		"notes.md of check":   {newNames, 2},
		"SKILL.md of other":   {skillText("other", oldNames), 1},
	} {
		if f, got := e.file(t, of); got != want.text || f.Version != want.version || f.SizeBytes != len(got) {
			t.Errorf("%s is version %d, %d bytes:\n%s\nwant version %d:\n%s", of, f.Version, f.SizeBytes, got, want.version, want.text)
		}
	}
	var theirs []model.SkillFile
	if err := e.db.Where("skill_id = ?", 12).Order("id").Find(&theirs).Error; err != nil || len(theirs) != 2 {
		t.Fatalf("the other account's release has %d files: %v", len(theirs), err)
	}
	for _, f := range theirs {
		if raw, err := e.c.skillStorage.LoadRaw(f.StorageID); err != nil || f.Version != 1 || strings.Contains(string(raw), "release-2") {
			t.Errorf("%s of the other account's release changed: %s, %v", f.Path, raw, err)
		}
	}
	e.ended(t)
}

// ended wants nothing left to do, and as many files in storage as rows.
func (e *movedSkillEnv) ended(t *testing.T) {
	t.Helper()
	var skills, files, removals int64
	if err := errors.Join(e.db.Model(&model.MovedSkill{}).Count(&skills).Error, e.db.Model(&model.SkillFile{}).Count(&files).Error,
		e.db.Model(&model.DeletedFile{}).Count(&removals).Error); err != nil {
		t.Fatal(err)
	}
	if n := e.blobs(t); skills != 0 || removals != 0 || int64(n) != files {
		t.Errorf("%d skills and %d removals are left, and %d files in storage for %d rows", skills, removals, n, files)
	}
}

func TestMovedSkillFiles_GetTheNewNames(t *testing.T) {
	forEachMovedSkillDB(t, func(t *testing.T, e *movedSkillEnv) {
		e.c.followSkillFiles(context.Background())
		e.check(t)
		var s model.Skill
		if err := e.db.Take(&s, 10).Error; err != nil || s.FileCount != 3 || s.TotalBytes != len(skillText("release-2", newNames)+newNames)+len("Names nothing.\n") {
			t.Errorf("the skill is %+v: %v", s, err)
		}
		e.c.followSkillFiles(context.Background())
		e.check(t)
	})
}

// The job that follows a move does them.
func TestMovedSkillFiles_FollowTheMove(t *testing.T) {
	forEachMovedSkillDB(t, func(t *testing.T, e *movedSkillEnv) {
		ctx, stop := context.WithCancel(context.Background())
		e.c.StartAccountMoves(ctx)
		for until := time.Now().Add(10 * time.Second); time.Now().Before(until); time.Sleep(5 * time.Millisecond) {
			var n int64
			if err := e.db.Model(&model.MovedSkill{}).Count(&n).Error; err == nil && n == 0 {
				break
			}
		}
		stop()
		e.c.WaitForWorkers()
		e.check(t)
	})
}

// someRounds is a server that stops after so many rounds.
type someRounds struct{ left int }

func (r *someRounds) Begin(context.Context) (func(), bool) {
	r.left--
	return func() {}, r.left >= 0
}

// Wherever a server stops, the next one goes on, and writes no file twice.
func TestMovedSkillFiles_GoOnAfterARestart(t *testing.T) {
	for rounds := range 8 {
		t.Run(fmt.Sprint(rounds), func(t *testing.T) {
			forEachMovedSkillDB(t, func(t *testing.T, e *movedSkillEnv) {
				e.c.followSkillFiles(writepass.WithRounds(context.Background(), &someRounds{left: rounds}))
				var n int64
				if err := e.db.Model(&model.SkillFile{}).Where("version = ?", 2).Count(&n).Error; err != nil || rounds < 2 && n != int64(rounds) || rounds == 7 && n != 4 {
					t.Errorf("%d files were written in %d rounds: %v", n, rounds, err)
				}
				e.c.followSkillFiles(context.Background())
				e.check(t)
			})
		})
	}
}

// A file that is missing, or has no room for the new name, is left as it is.
// One with just enough room is not.
func TestMovedSkillFiles_LeavesWhatItCannotChange(t *testing.T) {
	forEachMovedSkillDB(t, func(t *testing.T, e *movedSkillEnv) {
		moved := model.Skill{ID: 11, UserID: movingTo, Name: "check"}
		full := func(n int) string { return "/release " + strings.Repeat("x", n-len("/release ")) }
		e.add(t, moved, "a-full.md", full(skill.MaxSubFileBytes))
		e.add(t, moved, "b-nearly.md", full(skill.MaxSubFileBytes-len("-2")))
		e.add(t, moved, "c-no-text.md", "/release \xff")
		f, _ := e.file(t, "notes.md of release")
		if err := e.c.skillStorage.Delete(f.StorageID); err != nil {
			t.Fatal(err)
		}
		broken, _ := e.file(t, "SKILL.md of release")
		if _, err := e.c.saveSkillBlob(broken.StorageID, []byte(oldNames)); err != nil {
			t.Fatal(err)
		}
		e.c.followSkillFiles(context.Background())
		for of, want := range map[string]string{
			"SKILL.md of release":   oldNames,
			"a-full.md of check":    full(skill.MaxSubFileBytes),
			"b-nearly.md of check":  "/release-2" + full(skill.MaxSubFileBytes - 2)[len("/release"):],
			"c-no-text.md of check": "/release \xff",
			"SKILL.md of check":     skillText("check", newNames),
			"notes.md of check":     newNames,
		} {
			if _, got := e.file(t, of); got != want {
				t.Errorf("%s is %.40q, %d bytes, want %.40q, %d bytes", of, got, len(got), want, len(want))
			}
		}
		var after model.SkillFile
		if err := e.db.Take(&after, f.ID).Error; err != nil || after.StorageID != f.StorageID || after.Version != 1 {
			t.Errorf("the missing file's row is %+v, want %+v: %v", after, f, err)
		}
		if err := e.db.Delete(&after).Error; err != nil {
			t.Fatal(err)
		}
		e.ended(t)
	})
}

// atRead runs something as a file is read, the first time.
type atRead struct {
	storage.Service
	id   string
	then func()
}

func (s *atRead) LoadRaw(id string) ([]byte, error) {
	raw, err := s.Service.LoadRaw(id)
	if id == s.id && s.then != nil {
		then := s.then
		s.then = nil
		then()
	}
	return raw, err
}

// What somebody does with a file between its read and its write is kept.
func TestMovedSkillFiles_MeetAnotherWriter(t *testing.T) {
	to := monoflake.ID(movingTo).String()
	edit := func(e *movedSkillEnv, path, content string) error {
		_, err := e.c.SaveSkillFile(context.Background(), entity.SaveSkillFileRequest{UserID: to, Name: "release-2", Path: path, Content: content})
		return err
	}
	for name, tc := range map[string]struct {
		of   string
		then func(e *movedSkillEnv) error
		want string // "" for a file that is gone
		runs int64  // its version
	}{
		"edits it":                 {"notes.md of release", func(e *movedSkillEnv) error { return edit(e, "notes.md", "Mine. "+oldNames) }, "Mine. " + newNames, 3},
		"edits one that stays":     {"plain.md of release", func(e *movedSkillEnv) error { return edit(e, "plain.md", oldNames) }, newNames, 3},
		"edits it, with new names": {"notes.md of release", func(e *movedSkillEnv) error { return edit(e, "notes.md", newNames) }, newNames, 2},
		"deletes it": {"notes.md of release", func(e *movedSkillEnv) error {
			_, err := e.c.DeleteSkillFile(context.Background(), entity.DeleteSkillFileRequest{UserID: to, Name: "release-2", Path: "notes.md"})
			return err
		}, "", 0},
		"deletes the skill": {"notes.md of release", func(e *movedSkillEnv) error {
			return e.c.DeleteSkill(context.Background(), entity.DeleteSkillRequest{UserID: to, Name: "release-2"})
		}, "", 0},
		"is another server": {"notes.md of release", func(e *movedSkillEnv) error {
			e.c.followSkillFiles(context.Background())
			return nil
		}, newNames, 2},
	} {
		t.Run(name, func(t *testing.T) {
			forEachMovedSkillDB(t, func(t *testing.T, e *movedSkillEnv) {
				f, _ := e.file(t, tc.of)
				var failed error
				e.c.skillStorage = &atRead{Service: e.c.skillStorage, id: f.StorageID, then: func() { failed = tc.then(e) }}
				e.c.followSkillFiles(context.Background())
				if failed != nil {
					t.Fatal(failed)
				}
				if tc.want == "" {
					if err := e.db.Take(&f, f.ID).Error; !errors.Is(err, gorm.ErrRecordNotFound) {
						t.Errorf("it is back: %v", err)
					}
				} else if f, got := e.file(t, tc.of); got != tc.want || f.Version != tc.runs {
					t.Errorf("it is version %d: %q, want %d: %q", f.Version, got, tc.runs, tc.want)
				}
				if _, got := e.file(t, "notes.md of check"); got != newNames {
					t.Errorf("the other skill's file is %q", got)
				}
				e.ended(t)
			})
		})
	}
}

// failingFiles is a repository some of whose steps fail, once each.
type failingFiles struct {
	base.Repository
	list, next, save, lost, end error
}

func once(err *error) error {
	failed := *err
	*err = nil
	return failed
}

func (r *failingFiles) ListMovedSkills(ctx context.Context) ([]model.MovedSkill, error) {
	if err := once(&r.list); err != nil {
		return nil, err
	}
	return r.Repository.ListMovedSkills(ctx)
}

func (r *failingFiles) NextMovedSkillFile(ctx context.Context, skillID int64) (model.SkillFile, error) {
	if err := once(&r.next); err != nil {
		return model.SkillFile{}, err
	}
	return r.Repository.NextMovedSkillFile(ctx, skillID)
}

func (r *failingFiles) SaveMovedSkillFile(ctx context.Context, read, now model.SkillFile) error {
	if err := once(&r.save); err != nil {
		return err
	}
	if err := r.Repository.SaveMovedSkillFile(ctx, read, now); err != nil {
		return err
	}
	return once(&r.lost)
}

func (r *failingFiles) EndMovedSkills(ctx context.Context, userID int64, skillIDs []int64) error {
	if err := once(&r.end); err != nil {
		return err
	}
	return r.Repository.EndMovedSkills(ctx, userID, skillIDs)
}

// With the database away for a moment, no file is lost, and the next round does
// what is left.
func TestMovedSkillFiles_TryAgain(t *testing.T) {
	away := errors.New("away")
	for name, r := range map[string]failingFiles{
		"the list": {list: away}, "the next file": {next: away}, "the save": {save: away}, "the save's answer": {lost: away}, "the end": {end: away},
	} {
		t.Run(name, func(t *testing.T) {
			forEachMovedSkillDB(t, func(t *testing.T, e *movedSkillEnv) {
				repo := r
				repo.Repository = e.c.repository
				e.c.repository = &repo
				e.c.followSkillFiles(context.Background())
				for of := range e.ids {
					e.file(t, of) // each row names a file that is there
				}
				e.c.followSkillFiles(context.Background())
				// What a commit whose answer was lost replaced is the daily job's.
				if err := e.c.RemoveDeletedFiles(context.Background()); err != nil {
					t.Fatal(err)
				}
				e.check(t)
			})
		})
	}
}

// A disk that is full leaves the files as they are.
func TestMovedSkillFiles_NoRoomInStorage(t *testing.T) {
	forEachMovedSkillDB(t, func(t *testing.T, e *movedSkillEnv) {
		e.c.skillStorage = &failingStorage{Service: e.c.skillStorage}
		e.c.followSkillFiles(context.Background())
		if f, got := e.file(t, "notes.md of release"); got != oldNames || f.Version != 1 {
			t.Errorf("it is %+v: %q", f, got)
		}
		e.ended(t)
	})
}

// The files of two accounts that moved are each given their own names.
func TestMovedSkillFiles_OfTwoAccounts(t *testing.T) {
	forEachMovedSkillDB(t, func(t *testing.T, e *movedSkillEnv) {
		second := model.Skill{ID: 20, UserID: 7003, Name: "release-3"}
		if err := errors.Join(e.db.Create(&second).Error, e.db.Create(&model.MovedSkill{SkillID: 20, UserID: 7003, Name: "release-3", FormerName: "release"}).Error); err != nil {
			t.Fatal(err)
		}
		e.add(t, second, "notes.md", "/release")
		e.c.followSkillFiles(context.Background())
		if _, got := e.file(t, "notes.md of release-3"); got != "/release-3" {
			t.Errorf("the second account's is %q", got)
		}
		e.check(t)
	})
}
