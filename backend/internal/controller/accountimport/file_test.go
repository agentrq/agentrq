// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package accountimport

import (
	"bytes"
	"context"
	"errors"
	"github.com/agentrq/agentrq/backend/addon"
	"net/http"
	"strings"
	"testing"
	"time"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/agentrq/agentrq/backend/internal/service/storage"
)

// storedAs makes the file of the only job gz, as if it had been uploaded.
func (e *env) storedAs(t *testing.T, gz []byte) {
	t.Helper()
	f, err := e.controller.store(context.Background(), gz)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.db.Model(&model.AccountImportJob{}).Where("true").Updates(map[string]any{"file_key": f.Key, "file_secret": f.Secret, "file_sum": f.Sum}).Error; err != nil {
		t.Fatal(err)
	}
}

// Whoever finds the file in the store, or its link at a bucket everybody may
// read, has nothing: its key is no guess, and what is there cannot be read.
func TestAStoredFileTellsNothing(t *testing.T) {
	e := newEnv(t)
	gz, seen := export(t), map[string]bool{}
	for range 2 {
		if _, err := e.controller.store(context.Background(), bytes.Clone(gz)); err != nil {
			t.Fatal(err)
		}
	}
	for key, b := range e.stored(t) {
		if len(key) != 64 || strings.Trim(key, "0123456789abcdef") != "" {
			t.Errorf("stored under %q", key)
		}
		if bytes.Contains(b, gz[:8]) || bytes.Contains(b, []byte("tasks")) || len(b) != len(gz)+16 {
			t.Errorf("stored as %q", b)
		}
		seen[string(b)] = true
	}
	if len(seen) != 2 {
		t.Errorf("one file twice is stored as %d", len(seen))
	}
}

// What is not to the letter what the person approved is never imported.
func TestAStoredFileSomebodyChanged(t *testing.T) {
	good := func(t *testing.T, e *env) entity.AccountImportStored {
		f, err := e.controller.store(context.Background(), export(t))
		if err != nil {
			t.Fatal(err)
		}
		return f
	}
	for name, change := range map[string]func(*testing.T, *env, *entity.AccountImportStored) error{
		"in the store": func(t *testing.T, e *env, f *entity.AccountImportStored) error {
			b, err := e.files.LoadRaw(f.Key)
			if err != nil {
				return err
			}
			b[3] ^= 1
			return storage.SaveRaw(e.files, f.Key, b, "")
		},
		"another's":  func(t *testing.T, e *env, f *entity.AccountImportStored) error { f.Key = good(t, e).Key; return nil },
		"no secret":  func(_ *testing.T, _ *env, f *entity.AccountImportStored) error { f.Secret = nil; return nil },
		"wrong hash": func(_ *testing.T, _ *env, f *entity.AccountImportStored) error { f.Sum = "00"; return nil },
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			f := good(t, e)
			if gz, err := e.fetch(f); err != nil || !bytes.Equal(gz, export(t)) {
				t.Fatalf("unchanged it is %q, %v", gz, err)
			}
			if err := change(t, e, &f); err != nil {
				t.Fatal(err)
			}
			if gz, err := e.fetch(f); !errors.Is(err, errNotTheFile) || gz != nil {
				t.Errorf("read %q, %v", gz, err)
			}
		})
	}
}

// With the store away before anything is approved, the person is told and
// nothing is left.
func TestAnUploadWithTheStoreAway(t *testing.T) {
	e := newEnv(t)
	e.files.saveErr = boom
	_, err := e.Upload(context.Background(), upload(export(t), true))
	refusedAs(t, err, http.StatusConflict, msgNotStored)
	if len(e.stored(t)) != 0 || e.toDelete(t) != 0 {
		t.Errorf("left %v and %d rows", e.stored(t), e.toDelete(t))
	}
	// And one that cannot be deleted either is, later.
	e.files.deleteErr = boom
	_, err = e.Upload(context.Background(), upload(export(t), true))
	refusedAs(t, err, http.StatusConflict, msgNotStored)
	if e.toDelete(t) != 1 {
		t.Errorf("%d files to delete", e.toDelete(t))
	}
	if err := e.db.Migrator().DropTable(&model.DeletedFile{}); err != nil {
		t.Fatal(err)
	}
	e.files.saveErr = nil
	if _, err := e.Upload(context.Background(), upload(export(t), true)); err == nil || len(e.stored(t)) != 1 {
		t.Errorf("stored with no row to delete it by: %v", err)
	}
}

// A file no job names is deleted at once, but for one whose job may be there.
func TestAFileOfNoJob(t *testing.T) {
	for name, tc := range map[string]struct {
		err  error
		left int
	}{"failed": {boom, 0}, "perhaps in": {base.ErrCommit, 1}} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			e.store.fail["create"] = tc.err
			if _, err := e.Upload(context.Background(), upload(export(t), true)); !errors.Is(err, tc.err) {
				t.Errorf("answered %v", err)
			}
			if len(e.stored(t)) != tc.left || e.toDelete(t) != int64(tc.left) {
				t.Errorf("left %d files, %d of them to delete", len(e.stored(t)), e.toDelete(t))
			}
		})
	}
}

// With the store away once it is approved, it is tried again, and fails like
// any other in the end.
func TestAnImportWithTheStoreAway(t *testing.T) {
	e := newEnv(t)
	e.queued(t)
	e.files.loadErr = boom
	e.next(context.Background())
	if s := e.last(t).Status; s != entity.AccountImportQueued {
		t.Errorf("it is %v", s)
	}
	e.files.loadErr = nil
	e.next(context.Background())
	if s := e.last(t).Status; s != entity.AccountImportDone {
		t.Errorf("with the store back it is %v", s)
	}
}

type due struct {
	base.Repository
	in []time.Duration
}

func (d *due) RequeueAccountImportJob(_ context.Context, _ int64, _, _ int, now, at time.Time) (bool, error) {
	d.in = append(d.in, at.Sub(now))
	return true, nil
}

func TestAnImportIsTriedAgainLater(t *testing.T) {
	e := newEnv(t)
	d := &due{Repository: e.Repository}
	e.Repository, e.files.loadErr = d, boom
	stopped, stop := context.WithCancel(context.Background())
	stop()
	for i, ctx := range []context.Context{context.Background(), context.Background(), stopped} {
		e.run(ctx, entity.AccountImportJob{ID: 1, UserID: account, Kind: addon.AccountFileKind, Attempts: i%2 + 1})
	}
	if len(d.in) != 3 || d.in[0] != time.Minute || d.in[1] != 5*time.Minute || d.in[2] != 0 {
		t.Errorf("tried again in %v", d.in)
	}
}

// One queued by an earlier main has no file any more: it fails, and says so.
func TestAnImportFromBeforeTheStore(t *testing.T) {
	e := newEnv(t)
	e.queued(t)
	if err := e.db.Model(&model.AccountImportJob{}).Where("true").Updates(map[string]any{"file_key": "", "file_secret": nil, "attempts": maxAttempts - 1}).Error; err != nil {
		t.Fatal(err)
	}
	e.next(context.Background())
	if s := e.last(t).Status; s != entity.AccountImportFailed || len(e.emails) != 1 || e.emails[0].subject != failedSubject {
		t.Errorf("it is %v, emailed %+v", s, e.emails)
	}
}

// One that committed is done, though its file can no longer be read.
func TestAnImportThatIsInWithTheStoreAway(t *testing.T) {
	e := newEnv(t)
	e.queued(t)
	e.files.loadErr = boom
	e.importer.bring = func(_ context.Context, req entity.AccountImportRequest) (entity.AccountImported, error) {
		if req.File != nil {
			t.Error("a file came from nowhere")
		}
		return entity.AccountImported{Tasks: 3}, nil
	}
	e.next(context.Background())
	if j := e.last(t); j.Status != entity.AccountImportDone || j.Imported.Tasks != 3 {
		t.Errorf("it ended as %+v", j)
	}
}

// A store that hangs as it deletes keeps nobody from being told.
func TestTheFileIsDeletedLast(t *testing.T) {
	e := newEnv(t)
	e.queued(t)
	told := -1
	e.files.deleting = func() { told = len(e.emails) }
	e.next(context.Background())
	if told != 1 || len(e.stored(t)) != 0 || e.toDelete(t) != 0 {
		t.Errorf("%d were told before it was deleted, which left %v", told, e.stored(t))
	}
}
