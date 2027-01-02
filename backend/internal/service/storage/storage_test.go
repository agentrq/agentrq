// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package storage

import (
	"encoding/base64"
	"errors"
	"fmt"
	"github.com/agentrq/agentrq/backend/internal/service/s3"
	"github.com/mustafaturan/monoflake"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestStorage(t *testing.T) {
	tmpDir, err := os.MkdirTemp("", "storage_test")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(tmpDir)

	s, err := New(tmpDir)
	if err != nil {
		t.Fatalf("failed to create storage: %v", err)
	}

	id := "test-id"
	content := "hello storage"
	contentB64 := base64.StdEncoding.EncodeToString([]byte(content))

	t.Run("SaveAndLoad", func(t *testing.T) {
		err := s.Save(id, contentB64)
		if err != nil {
			t.Fatalf("failed to save: %v", err)
		}

		loaded, err := s.Load(id)
		if err != nil {
			t.Fatalf("failed to load: %v", err)
		}
		if loaded != contentB64 {
			t.Errorf("expected %s, got %s", contentB64, loaded)
		}

		raw, err := s.LoadRaw(id)
		if err != nil {
			t.Fatalf("failed to load raw: %v", err)
		}
		if string(raw) != content {
			t.Errorf("expected %s, got %s", content, string(raw))
		}
	})

	t.Run("Delete", func(t *testing.T) {
		err := s.Delete(id)
		if err != nil {
			t.Fatalf("failed to delete: %v", err)
		}
		_, err = s.LoadRaw(id)
		if err == nil {
			t.Error("expected error loading deleted file, got nil")
		}
	})

	t.Run("SaveInvalidBase64", func(t *testing.T) {
		err := s.Save("inv", "not-base64-!!!")
		if err == nil {
			t.Error("expected error for invalid base64")
		}
	})

	t.Run("NewDirError", func(t *testing.T) {
		// Try to create storage in a path that is a file
		f, _ := os.CreateTemp("", "not-a-dir")
		defer os.Remove(f.Name())
		_, err := New(f.Name())
		if err == nil {
			t.Error("expected error for existing file as baseDir")
		}
	})
}

func TestNestedStorage(t *testing.T) {
	dir := t.TempDir()
	s, err := NewNested(dir)
	if err != nil {
		t.Fatal(err)
	}
	b64 := base64.StdEncoding.EncodeToString([]byte("# tdd"))
	for _, id := range []string{"w-1/skill-2/3", "w-1/skill-2/4"} {
		if err := s.Save(id, b64); err != nil {
			t.Fatalf("save %s: %v", id, err)
		}
	}
	if raw, err := s.LoadRaw("w-1/skill-2/3"); err != nil || string(raw) != "# tdd" {
		t.Fatalf("load: %q, %v", raw, err)
	}
	if _, err := os.Stat(filepath.Join(dir, "w-1", "skill-2", "3")); err != nil {
		t.Fatalf("blob is not at its path: %v", err)
	}

	// A directory goes with its last blob, and not before.
	if err := s.Delete("w-1/skill-2/3"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "w-1", "skill-2")); err != nil {
		t.Fatalf("skill dir went while it still held a blob: %v", err)
	}
	if err := s.Delete("w-1/skill-2/4"); err != nil {
		t.Fatal(err)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Errorf("empty directories left behind: %v", entries)
	}
	if _, err := os.Stat(dir); err != nil {
		t.Errorf("the base directory was removed: %v", err)
	}
	if err := s.Delete("w-1/skill-2/4"); err == nil {
		t.Error("deleting a missing blob succeeded")
	}

	for _, id := range []string{"", "..", "../x", "a/../../x", "a//b", "/a", "a/"} {
		if err := s.Save(id, b64); err == nil {
			t.Errorf("save %q accepted", id)
		}
	}
	// A file where a directory belongs fails the save rather than clobbering it.
	if err := s.Save("f", b64); err != nil {
		t.Fatal(err)
	}
	if err := s.Save("f/x", b64); err == nil {
		t.Error("saved under a file")
	}

	f, _ := os.CreateTemp(t.TempDir(), "not-a-dir")
	f.Close()
	if _, err := NewNested(f.Name()); err == nil {
		t.Error("expected error for existing file as baseDir")
	}
}

// A flat store still refuses a nested id.
func TestFlatStorageRefusesNestedID(t *testing.T) {
	s, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Save("a/b", base64.StdEncoding.EncodeToString([]byte("x"))); err == nil {
		t.Error("flat store saved a nested id")
	}
}

func TestAttachmentKey(t *testing.T) {
	if got := AttachmentKey(62, 63, "0jN"); got != "w-00000000010/00000000011/0jN" {
		t.Errorf("got %q", got)
	}
}

func TestLocalAttachments(t *testing.T) {
	dir := t.TempDir()
	s, err := NewNested(dir)
	if err != nil {
		t.Fatal(err)
	}
	link, err := SaveAttachment(s, 62, 63, "a1", base64.StdEncoding.EncodeToString([]byte("hi")), "text/plain")
	if err != nil || link != "" {
		t.Fatalf("got %q, %v", link, err)
	}
	if _, err := os.Stat(filepath.Join(dir, "w-00000000010", "00000000011", "a1")); err != nil {
		t.Fatalf("not filed by workspace and task: %v", err)
	}
	if raw, err := LoadAttachment(s, 7, 62, AttachmentRef{TaskID: 63, ID: "a1"}); err != nil || string(raw) != "hi" {
		t.Fatalf("load: %q, %v", raw, err)
	}
	// Another task's attachment is not this one.
	if _, err := LoadAttachment(s, 7, 62, AttachmentRef{TaskID: 64, ID: "a1"}); err == nil {
		t.Error("loaded under the wrong task")
	}
	DeleteAttachment(s, 7, 62, 63, "a1")
	if _, err := os.Stat(filepath.Join(dir, "w-00000000010")); !os.IsNotExist(err) {
		t.Errorf("empty directories left behind: %v", err)
	}

	// One saved flat, before keys named the workspace and task, still loads and
	// deletes for its own account, and for no other.
	if err := s.Save("old", base64.StdEncoding.EncodeToString([]byte("legacy"))); err != nil {
		t.Fatal(err)
	}
	owned := WithFlatOwners(s, s, func(id string) int64 { return map[string]int64{"old": 7}[id] })
	for name, c := range map[string]struct {
		store Service
		user  int64
	}{
		"another account":               {owned, 8},
		"no account":                    {owned, 0},
		"a file that is nobody's":       {WithFlatOwners(s, s, func(string) int64 { return 0 }), 7},
		"nobody's, asked by no account": {WithFlatOwners(s, s, func(string) int64 { return 0 }), 0},
		"a store that knows no owners":  {WithFallback(s, s), 7},
		"a plain store":                 {nestedOnly{s}, 7},
	} {
		if raw, err := LoadAttachment(c.store, c.user, 62, AttachmentRef{TaskID: 63, ID: "old"}); err == nil {
			t.Errorf("%s: read %q", name, raw)
		}
		DeleteAttachment(c.store, c.user, 62, 63, "old")
		if _, err := os.Stat(filepath.Join(dir, "old")); err != nil {
			t.Fatalf("%s: the file is gone: %v", name, err)
		}
	}
	if raw, err := LoadAttachment(owned, 7, 62, AttachmentRef{TaskID: 63, ID: "old"}); err != nil || string(raw) != "legacy" {
		t.Fatalf("legacy load: %q, %v", raw, err)
	}
	DeleteAttachment(owned, 7, 62, 63, "old")
	if _, err := os.Stat(filepath.Join(dir, "old")); !os.IsNotExist(err) {
		t.Errorf("legacy file kept: %v", err)
	}
}

// A file with no link of a workspace that was merged is still under that one's
// id, and only such a file is looked for there.
func TestAttachment_OfAMergedWorkspace(t *testing.T) {
	s, err := NewNestedPublic(t.TempDir(), "https://files.example")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Save(AttachmentKey(50, 63, "a1"), base64.StdEncoding.EncodeToString([]byte("theirs"))); err != nil {
		t.Fatal(err)
	}
	store := WithFlatOwners(s, s, nil)
	read := func(ref AttachmentRef) string {
		raw, _ := LoadAttachment(store, 7, 62, ref)
		return string(raw)
	}
	plain := AttachmentRef{TaskID: 63, ID: "a1"}
	if got := read(plain); got != "" {
		t.Errorf("with nothing that says what was merged it reads %q", got)
	}
	FindMerged(store, func(id int64) []int64 { return map[int64][]int64{62: {40, 50}}[id] })
	if got := read(plain); got != "theirs" {
		t.Errorf("it reads %q", got)
	}
	linked, other := plain, plain
	linked.Link, other.ID = "https://files.example/"+AttachmentKey(62, 63, "a1"), "a2"
	if a, b := read(linked), read(other); a != "" || b != "" {
		t.Errorf("one with a link reads %q, one that is not there %q", a, b)
	}
}

// The flat store is the storage directory, where the SQLite database lives by
// default. An attachment kept without data keeps the id its caller gave it,
// so an id naming the database must neither read nor delete it.
func TestAttachment_NeverReachesTheDatabase(t *testing.T) {
	dir := t.TempDir()
	s, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	owned := WithFlatOwners(s, s, func(string) int64 { return 7 })
	for _, name := range []string{"agentrq.db", "agentrq.db-wal", "x_y-1.png"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("secret"), 0o600); err != nil {
			t.Fatal(err)
		}
		if raw, err := LoadAttachment(owned, 7, 62, AttachmentRef{TaskID: 63, ID: name}); err == nil {
			t.Errorf("LoadAttachment(%q) read %q, want an error", name, raw)
		}
		DeleteAttachment(owned, 7, 62, 63, name)
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			t.Errorf("DeleteAttachment(%q) removed it: %v", name, err)
		}
	}
	for _, id := range []string{"", "a b", "été"} {
		if legacyID(id) {
			t.Errorf("legacyID(%q) = true", id)
		}
	}
	for _, id := range []string{"0kGogHmaqvZ", "architecture-md", "a_b"} {
		if !legacyID(id) {
			t.Errorf("legacyID(%q) = false", id)
		}
	}
}

// linker is a store that hands out links, as the public S3 store does.
type linker struct{ Service }

func (l linker) SavePublic(id, dataBase64, _ string) (string, error) {
	return PublicURL(l, id), l.Save(id, dataBase64)
}

func (l linker) PublicURL(id string) string { return "https://cdn/" + id }

func TestWithFallback(t *testing.T) {
	newDir := func() Service {
		s, err := NewNested(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	primary, old := newDir(), newDir()
	s := WithFallback(primary, old)
	enc := func(v string) string { return base64.StdEncoding.EncodeToString([]byte(v)) }

	if err := old.Save("legacy", enc("was here")); err != nil {
		t.Fatal(err)
	}
	if err := s.Save("new", enc("fresh")); err != nil {
		t.Fatal(err)
	}
	if _, err := old.LoadRaw("new"); err == nil {
		t.Error("a new blob went to the fallback")
	}
	for id, want := range map[string]string{"new": "fresh", "legacy": "was here"} {
		if raw, err := s.LoadRaw(id); err != nil || string(raw) != want {
			t.Errorf("LoadRaw(%s) = %q, %v", id, raw, err)
		}
		if b64, err := s.Load(id); err != nil || b64 != enc(want) {
			t.Errorf("Load(%s) = %q, %v", id, b64, err)
		}
	}
	for _, id := range []string{"new", "legacy"} {
		if err := s.Delete(id); err != nil {
			t.Errorf("Delete(%s): %v", id, err)
		}
		if _, err := s.LoadRaw(id); err == nil {
			t.Errorf("%s still loads", id)
		}
	}
	if err := s.Delete("never"); err == nil {
		t.Error("deleting a missing blob succeeded")
	}
	if _, err := s.Load("never"); err == nil {
		t.Error("loading a missing blob succeeded")
	}

	// Wrapping keeps the primary's links, and a plain primary still has none.
	id := monoflake.ID(3).String()
	wrapped := WithFallback(linker{newDir()}, old)
	link, err := SaveAttachment(wrapped, 1, 2, id, enc("x"), "text/plain")
	if err != nil || link != "https://cdn/w-00000000001/00000000002/"+id || PublicURL(wrapped, AttachmentKey(1, 2, id)) != link {
		t.Errorf("link %q, %v", link, err)
	}
	if link, err := SaveAttachment(s, 1, 2, "a", enc("x"), "text/plain"); err != nil || link != "" {
		t.Errorf("plain primary: %q, %v", link, err)
	}
}

// unreadable fails every load with err.
type unreadable struct {
	Service
	err error
}

func (u unreadable) LoadRaw(string) ([]byte, error) { return nil, u.err }

// A primary that fails to read is not taken for a fallback that holds no such
// file; one that says it has none, or will not say, is.
func TestWithFallback_LoadRawErrors(t *testing.T) {
	down, none, gone := errors.New("timed out"), fmt.Errorf("%w: flat", fs.ErrNotExist), fs.ErrNotExist
	for name, tc := range map[string]struct{ primary, fallback, want error }{
		"a failed read":          {down, none, down},
		"a failed fallback":      {gone, down, down},
		"a missing file":         {gone, errInvalidID, gone},
		"a refused one":          {s3.ErrAccessDenied, errInvalidID, s3.ErrAccessDenied},
		"the fallback has it":    {down, nil, nil},
		"a file it may not read": {gone, fs.ErrPermission, fs.ErrPermission},
	} {
		if _, err := WithFallback(unreadable{err: tc.primary}, unreadable{err: tc.fallback}).LoadRaw("id"); !errors.Is(err, tc.want) {
			t.Errorf("%s: %v, want %v", name, err, tc.want)
		}
	}
	for err, want := range map[error]bool{nil: false, down: false, fs.ErrPermission: false, s3.ErrAccessDenied: false, none: true, errInvalidID: true} {
		if NoFile(err) != want {
			t.Errorf("NoFile(%v) = %v", err, !want)
		}
	}
	if !Refused(s3.ErrAccessDenied) || Refused(none) {
		t.Error("Refused takes the bucket's refusal alone")
	}
}

// unlisted is a bucket without s3:ListBucket: a missing file is refused.
type unlisted struct{ Service }

func (u unlisted) LoadRaw(id string) ([]byte, error) {
	data, err := u.Service.LoadRaw(id)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, s3.ErrAccessDenied
	}
	return data, err
}

// unwritable refuses every read and write.
type unwritable struct{ unreadable }

func (u unwritable) Save(string, string) error { return u.err }

// Under a file there is none, and the probe leaves nothing behind.
func TestRefusalMeansMissingAndAKeyUnderAFile(t *testing.T) {
	svc, err := NewNested(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	bucket := unlisted{svc}
	if err := RefusalMeansMissing(bucket, "w/probe"); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.LoadRaw("w/probe"); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the probe was left: %v", err)
	}
	if err := RefusalMeansMissing(svc, "w/probe"); err == nil {
		t.Error("a store that says a file is missing did not refuse for that")
	}
	if err := svc.Save("w/file", probeData); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.LoadRaw("w/file/under"); !NoFile(err) {
		t.Errorf("under a file: %v", err)
	}
	if err := RefusalMeansMissing(unreadable{Service: svc, err: s3.ErrAccessDenied}, "w/probe"); err == nil {
		t.Error("a bucket that reads nothing passed")
	}
	down := errors.New("timed out")
	if err := RefusalMeansMissing(unreadable{Service: svc, err: down}, "w/probe"); !errors.Is(err, down) {
		t.Errorf("a probe that could not be read: %v", err)
	}
	if err := RefusalMeansMissing(unwritable{unreadable{Service: svc, err: s3.ErrAccessDenied}}, "w/probe"); err == nil {
		t.Error("a probe that cannot be written passed")
	}
}

// No client's type is one a bucket refuses in a header.
func TestSafeContentType_AHeaderABucketTakes(t *testing.T) {
	for ct, want := range map[string]string{
		"audio/webm;codecs=opus": "audio/webm;codecs=opus",
		"video/a\nb":             octetStream,
		"video/é":                octetStream,
	} {
		if got := SafeContentType(ct); got != want {
			t.Errorf("SafeContentType(%q) = %q, want %q", ct, got, want)
		}
	}
}

// failingStore refuses every delete with err.
type failingStore struct {
	Service
	err  error
	keys []string
}

func (f *failingStore) Delete(id string) error { f.keys = append(f.keys, id); return f.err }

func TestAttachmentKeys(t *testing.T) {
	task, schedule, other := monoflake.ID(7).Int64(), monoflake.ID(5).Int64(), int64(99)
	own, moved := AttachmentKey(2, task, "f"), AttachmentKey(1, task, "f")
	link := func(workspace, owner int64) string {
		return "https://x/storage/artifacts/" + AttachmentKey(workspace, owner, "f")
	}
	for _, c := range []struct {
		name   string
		parent int64
		link   string
		want   []string
	}{
		{"no link", 0, "", []string{own}},
		{"its own link", 0, link(2, task), []string{own}},
		{"moved since", 0, link(1, task), []string{own, moved}},
		// Another task's file is never named, whatever the link says.
		{"a link to another task's", 0, link(1, other), []string{own, moved}},
		{"a run's", schedule, link(2, schedule), []string{AttachmentKey(2, schedule, "f")}},
		{"a run's, moved since", schedule, link(1, schedule), []string{AttachmentKey(2, schedule, "f"), AttachmentKey(1, schedule, "f")}},
		{"a run of a run's", other, link(2, schedule), []string{AttachmentKey(2, schedule, "f")}},
		{"a run's with no link", schedule, "", []string{own, AttachmentKey(2, schedule, "f")}},
		{"a sub-task's own", schedule, link(2, task), []string{own}},
	} {
		got := AttachmentRef{TaskID: task, ParentID: c.parent, ID: "f", Link: c.link}.Keys(2)
		if !slices.Equal(got, c.want) {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}

// A removed attachment goes from every id of the workspace, from where its
// link says, and flat when told so, each once.
func TestDeleteAttachmentRef(t *testing.T) {
	task := monoflake.ID(7).Int64()
	moved := AttachmentKey(9, task, "f")
	f := &failingStore{err: errors.New("no")}
	owned := &fallbackService{primary: f, fallback: f}
	ref := AttachmentRef{TaskID: task, ID: "f", Link: "https://x/" + moved}
	DeleteAttachmentRef(owned, []int64{2}, ref, false)
	if slices.Contains(f.keys, "f") {
		t.Error("a flat file nobody said is the account's was deleted")
	}
	f.keys = nil
	DeleteAttachmentRef(owned, []int64{2, 3, 2}, ref, true)
	// The fallback store is asked too, hence each key twice.
	var keys []string
	for _, key := range []string{AttachmentKey(2, task, "f"), AttachmentKey(3, task, "f"), moved, "f"} {
		keys = append(keys, key, key)
	}
	slices.Sort(keys)
	slices.Sort(f.keys)
	if !slices.Equal(f.keys, keys) {
		t.Errorf("deleted %v, want %v", f.keys, keys)
	}
}

func TestLinkedKey(t *testing.T) {
	key := AttachmentKey(2, monoflake.ID(7).Int64(), "f")
	for link, want := range map[string]string{"https://x/storage/artifacts/" + key: key, "https://x/storage/f": "", "": ""} {
		if got := LinkedKey(link, "f"); got != want {
			t.Errorf("LinkedKey(%q) = %q, want %q", link, got, want)
		}
	}
}

// A file is read wherever it may be, and a store that fails is told over a
// file that is only missing.
func TestLoadAttachment_TriesEveryKey(t *testing.T) {
	svc, err := NewNested(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ref := AttachmentRef{TaskID: 7, ParentID: 5, ID: "f"}
	if _, err := LoadAttachment(svc, 1, 2, ref); !NoFile(err) {
		t.Errorf("with no file: %v", err)
	}
	if err := svc.Save(AttachmentKey(2, 5, "f"), "aGk="); err != nil {
		t.Fatal(err)
	}
	if data, err := LoadAttachment(svc, 1, 2, ref); err != nil || string(data) != "hi" {
		t.Errorf("the schedule's file: %q, %v", data, err)
	}
	down := errors.New("the store is down")
	if _, err := LoadAttachment(&failsAt{Service: svc, key: AttachmentKey(2, 7, "f"), err: down}, 1, 2, AttachmentRef{TaskID: 7, ParentID: 6, ID: "f"}); !errors.Is(err, down) {
		t.Errorf("a failed read: %v", err)
	}
}

// failsAt fails to read key with err.
type failsAt struct {
	Service
	key string
	err error
}

func (f *failsAt) LoadRaw(id string) ([]byte, error) {
	if id == f.key {
		return nil, f.err
	}
	return f.Service.LoadRaw(id)
}

func TestStorable(t *testing.T) {
	for key, want := range map[string]bool{"a/b": true, "": false, "a//b": false, "../a": false, "a\x00b": false, "\xff": false, strings.Repeat("a", 1025): false} {
		if got := Storable(key); got != want {
			t.Errorf("Storable(%q) = %v", key, got)
		}
	}
}

func TestRemove(t *testing.T) {
	nested, flat := t.TempDir(), t.TempDir()
	primary, err := NewNested(nested)
	if err != nil {
		t.Fatal(err)
	}
	old, err := New(flat)
	if err != nil {
		t.Fatal(err)
	}
	svc := WithFallback(primary, old)
	key := AttachmentKey(1, 7, "f")
	if err := svc.Save(key, "aGk="); err != nil {
		t.Fatal(err)
	}
	if err := old.Save("legacy", "aGk="); err != nil {
		t.Fatal(err)
	}
	// The second time each is gone already, which is as good.
	for range 2 {
		for _, k := range []string{key, "legacy"} {
			if err := Remove(svc, k); err != nil {
				t.Errorf("Remove(%s) = %v", k, err)
			}
		}
	}
	if _, err := svc.LoadRaw(key); err == nil {
		t.Error("the file is still there")
	}
	if _, err := old.LoadRaw("legacy"); err == nil {
		t.Error("the file kept flat is still there")
	}
	if err := Remove(primary, strings.Repeat("a", 300)); err != nil {
		t.Errorf("a name no disk takes: %v, want it gone", err)
	}
	down := &failingStore{err: errors.New("bucket down")}
	for name, err := range map[string]error{
		"Remove": Remove(down, "k"), "with a fallback": Remove(WithFallback(down, old), key),
		// Its copy is still there, whatever the bucket says.
		"the fallback behind a bucket": Remove(WithFallback(&failingStore{}, down), key),
		"the fallback behind a disk":   Remove(WithFallback(primary, down), key),
	} {
		if !errors.Is(err, down.err) {
			t.Errorf("%s = %v, want the store's own failure", name, err)
		}
	}
}

// A bucket reports a key it never held as deleted, which must not leave the
// copy kept before it took over.
func TestRemove_FlatFileBehindABucket(t *testing.T) {
	old, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := old.Save("legacy", "aGk="); err != nil {
		t.Fatal(err)
	}
	bucket := &failingStore{}
	if err := Remove(WithFallback(bucket, old), "legacy"); err != nil {
		t.Fatal(err)
	}
	if _, err := old.LoadRaw("legacy"); err == nil || !slices.Equal(bucket.keys, []string{"legacy"}) {
		t.Errorf("the flat file is still there, or the bucket was asked for %v", bucket.keys)
	}
}

// The files kept flat are the regular ones named by an id: not the database,
// a folder or a link.
func TestFlatFiles(t *testing.T) {
	dir := t.TempDir()
	when := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	for _, name := range []string{"0kGogHmaqvZ", "architecture-md", "agentrq.db", "a b"} {
		if err := os.WriteFile(filepath.Join(dir, name), nil, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(filepath.Join(dir, name), when, when); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(filepath.Join(dir, "artifacts"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("agentrq.db", filepath.Join(dir, "link")); err != nil {
		t.Fatal(err)
	}
	got, err := FlatFiles(dir)
	if err != nil || len(got) != 2 || got[0].ID != "0kGogHmaqvZ" || got[1].ID != "architecture-md" || !got[0].Saved.Equal(when) {
		t.Errorf("FlatFiles = %+v, %v", got, err)
	}
	if _, err := FlatFiles(filepath.Join(dir, "missing")); err == nil {
		t.Error("no folder, no error")
	}
}

func TestAvatarKey(t *testing.T) {
	want := AvatarPrefix(42) + "0123456789abcdef.png"
	for link, want := range map[string]string{"https://cdn/avatars/" + want: want, "https://lh3.example/photo.png": "", "": "", "https://cdn/0123456789abcdef.png?x": ""} {
		if got := AvatarKey(42, link); got != want {
			t.Errorf("AvatarKey(%q) = %q, want %q", link, got, want)
		}
	}
}

// nestedOnly is a store that cannot say whose a flat file is.
type nestedOnly struct{ Service }

// entry is a regular file whose details come to err.
type entry struct {
	os.DirEntry
	err error
}

func (entry) Name() string                 { return "f" }
func (entry) Type() os.FileMode            { return 0 }
func (e entry) Info() (os.FileInfo, error) { return nil, e.err }

// One deleted since the listing is passed over; any other failure is told, so
// no file is left unrecorded in silence.
func TestFlatFiles_DetailsThatCannotBeRead(t *testing.T) {
	if got, err := flatFiles([]os.DirEntry{entry{err: fs.ErrNotExist}}); err != nil || len(got) != 0 {
		t.Errorf("a file that is gone: %v, %v", got, err)
	}
	if _, err := flatFiles([]os.DirEntry{entry{err: fs.ErrPermission}}); !errors.Is(err, fs.ErrPermission) {
		t.Errorf("err = %v", err)
	}
}

func TestRawAttachmentUsesPrimaryStoreAndLink(t *testing.T) {
	primary, err := NewNestedPublic(t.TempDir(), "https://example.org/files")
	if err != nil {
		t.Fatal(err)
	}
	old, err := NewNested(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	key := AttachmentKey(1, 2, "empty")
	link, err := SaveRawAttachment(WithFlatOwners(primary, old, nil), 1, 2, "empty", []byte{}, "text/plain")
	if err != nil || link != "https://example.org/files/"+key {
		t.Fatalf("link %q, %v", link, err)
	}
	if data, err := primary.LoadRaw(key); err != nil || len(data) != 0 {
		t.Fatalf("primary returned %q, %v", data, err)
	}
	if _, err := old.LoadRaw(key); !NoFile(err) {
		t.Errorf("legacy store returned %v", err)
	}
}
