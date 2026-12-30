// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/agentrq/agentrq/backend/internal/service/s3"
	"github.com/agentrq/agentrq/backend/internal/service/storage"
)

const importKeyInTest = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

func TestNewImportStorage_OnDisk(t *testing.T) {
	dir := t.TempDir()
	for _, doc := range []string{"{}", "s3: {endpoint: 'https://s3.example'}"} {
		got, err := newImportStorage(newYAMLConfig(t, doc), filepath.Join(dir, importStorageDir))
		if err != nil {
			t.Fatal(err)
		}
		if err := storage.SaveRaw(got, importKeyInTest, []byte("x"), ""); err != nil {
			t.Fatal(err)
		}
		if b, err := os.ReadFile(filepath.Join(dir, importStorageDir, importKeyInTest)); err != nil || string(b) != "x" {
			t.Errorf("%q, %v", b, err)
		}
		if link := storage.PublicURL(got, importKeyInTest); link != "" {
			t.Errorf("its link is %q", link)
		}
	}
}

// With a bucket every instance reads them, whatever the other files use. Should
// it have a public address, what is there cannot be read: accountimport's
// TestAStoredFileTellsNothing.
func TestNewImportStorage_InTheBucket(t *testing.T) {
	var asked []string
	bucket := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, r.Method+" "+r.URL.Path)
		w.WriteHeader(http.StatusOK)
	}))
	defer bucket.Close()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "older"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := newImportStorage(newYAMLConfig(t, "s3: {endpoint: '"+bucket.URL+"', region: us-east-1, bucket: b, accessKey: a, secretAccessKey: s, publicUrl: 'https://cdn.example'}"), dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := storage.SaveRaw(got, importKeyInTest, []byte("x"), ""); err != nil {
		t.Fatal(err)
	}
	if want := "PUT /b/imports/" + importKeyInTest; len(asked) != 1 || asked[0] != want {
		t.Errorf("asked %v, want %s", asked, want)
	}
}

func TestNewImportStorage_RefusesToStart(t *testing.T) {
	if _, err := newImportStorage(newYAMLConfig(t, "s3: [not, a, map]"), t.TempDir()); err == nil {
		t.Error("an s3 section that does not read is taken")
	}
	file := filepath.Join(t.TempDir(), "f")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := newImportStorage(newYAMLConfig(t, "{}"), filepath.Join(file, "d")); err == nil {
		t.Error("a folder that cannot be made is taken")
	}
	old := newS3
	defer func() { newS3 = old }()
	boom := errors.New("boom")
	newS3 = func(s3.Params) (s3.Service, error) { return nil, boom }
	if _, err := newImportStorage(newYAMLConfig(t, "s3: {region: r, bucket: b}"), t.TempDir()); !errors.Is(err, boom) {
		t.Errorf("a client that cannot be made: %v", err)
	}
}
