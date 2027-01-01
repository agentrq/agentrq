// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/internal/service/s3"
	"github.com/agentrq/agentrq/backend/internal/service/storage"
)

// An add-on's files are kept like the kind it names: on disk under
// addon-files/<name>/, apart from its DataDir, when that kind is on disk; on
// S3 when it is there; none when it names none.
func TestAddOnFiles(t *testing.T) {
	dir := t.TempDir()
	s := &addOnServices{cfg: Config{ConfigSvc: newYAMLConfig(t, "{}")}, storageDir: dir}

	if f, err := s.files(addon.AddOn{Name: "plain"}); err != nil || f != nil {
		t.Fatalf("no kind named: %v, %v", f, err)
	}

	f, err := s.files(addon.AddOn{Name: "teams", FilesLike: "skills"})
	if err != nil || f == nil {
		t.Fatalf("on disk: %v, %v", f, err)
	}
	if err := f.Save("t-1/skill/SKILL.md", []byte("# hi")); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(filepath.Join(dir, addOnFilesDir, "teams", "t-1", "skill", "SKILL.md")); err != nil || string(b) != "# hi" {
		t.Fatalf("on disk %q, %v", b, err)
	}
	if b, err := f.Load("t-1/skill/SKILL.md"); err != nil || string(b) != "# hi" {
		t.Fatalf("load %q, %v", b, err)
	}
	if err := f.Delete("t-1/skill/SKILL.md"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Load("t-1/skill/SKILL.md"); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("a deleted file: %v", err)
	}
	for _, key := range []string{"", "/a", "a/", "a//b", "../a", "a/../b", "a/./b", "a b", "a\\b", "é"} {
		if err := f.Save(key, []byte("x")); err == nil {
			t.Errorf("key %q saved", key)
		}
		if _, err := f.Load(key); err == nil {
			t.Errorf("key %q loaded", key)
		}
		if err := f.Delete(key); err == nil {
			t.Errorf("key %q deleted", key)
		}
	}

	old := newS3
	t.Cleanup(func() { newS3 = old })
	newS3 = func(s3.Params) (s3.Service, error) { return fakeS3{}, nil }
	onS3 := &addOnServices{cfg: Config{ConfigSvc: newYAMLConfig(t, "skills: {storage: s3}")}, storageDir: dir}
	if f, err := onS3.files(addon.AddOn{Name: "teams", FilesLike: "skills"}); err != nil || f == nil {
		t.Fatalf("on S3: %v, %v", f, err)
	} else if _, ok := f.(addOnFiles).svc.(interface {
		SavePublic(string, string, string) (string, error)
	}); ok {
		t.Error("an add-on's files on S3 are public")
	}

	for _, doc := range []string{"skills: {storage: ftp}"} {
		bad := &addOnServices{cfg: Config{ConfigSvc: newYAMLConfig(t, doc)}, storageDir: dir}
		if _, err := bad.files(addon.AddOn{Name: "teams", FilesLike: "skills"}); err == nil || !strings.Contains(err.Error(), "add-on teams files") {
			t.Errorf("%s: %v", doc, err)
		}
	}
}

// An add-on may keep its files only like one of the server's kinds, and the
// config check refuses one that names another.
func TestCheckFilesLike(t *testing.T) {
	for _, kind := range append([]string{""}, clusterBlobStores...) {
		if err := checkFilesLike(addon.AddOn{Name: "a", FilesLike: kind}); err != nil {
			t.Errorf("%q: %v", kind, err)
		}
	}
	if err := checkFilesLike(addon.AddOn{Name: "a", FilesLike: "avatars"}); err == nil {
		t.Error("an unknown kind passes")
	}
	if _, err := (&addOnServices{storageDir: t.TempDir()}).files(addon.AddOn{Name: "a", FilesLike: "avatars"}); err == nil {
		t.Error("files of an unknown kind")
	}
}

// noList is a bucket that refuses a file it does not hold, as one without the
// right to list does.
type noList struct{ storage.Service }

func (b noList) LoadRaw(key string) ([]byte, error) {
	data, err := b.Service.LoadRaw(key)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, s3.ErrAccessDenied
	}
	return data, err
}

// A lost file is fs.ErrNotExist to an add-on on such a bucket too, as Files
// promises: one lost file fails no export.
func TestAddOnFiles_LostInABucketThatDoesNotList(t *testing.T) {
	disk, err := storage.NewNested(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	f := addOnFiles{svc: noList{disk}, refusals: &storage.Refusals{}}
	if err := f.Save("there", []byte("x")); err != nil {
		t.Fatal(err)
	}
	if b, err := f.Load("there"); err != nil || string(b) != "x" {
		t.Errorf("%q, %v", b, err)
	}
	if _, err := f.Load("lost"); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("a lost file: %v", err)
	}
}
