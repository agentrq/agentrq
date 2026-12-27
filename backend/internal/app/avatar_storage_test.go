// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/agentrq/agentrq/backend/internal/service/config"
	"github.com/agentrq/agentrq/backend/internal/service/image"
	"github.com/agentrq/agentrq/backend/internal/service/s3"
	"github.com/agentrq/agentrq/backend/internal/service/storage"
	"github.com/agentrq/agentrq/backend/storedlink"
)

func TestNewAvatars(t *testing.T) {
	t.Run("keeps no copies without a bucket", func(t *testing.T) {
		for _, doc := range []string{"{}", "s3: {endpoint: 'https://s3.example'}", "s3: {endpoint: ' ', bucket: ' '}"} {
			store, err := newAvatarStorage(newYAMLConfig(t, doc), "https://app.example/storage/avatars")
			if err != nil || store != nil {
				t.Errorf("%s: newAvatarStorage returned %v, %v, want none", doc, store, err)
			}
			if got := newAvatars(store, image.New(), nil); got != nil {
				t.Errorf("%s: newAvatars returned %v, want none", doc, got)
			}
		}
	})

	t.Run("keeps copies in the bucket, AWS's or another's, linked at the server", func(t *testing.T) {
		for _, doc := range []string{
			"s3: {endpoint: 'http://127.0.0.1:9', region: us-east-1, bucket: b}",
			"s3: {region: us-west-2, bucket: b}",
		} {
			store, err := newAvatarStorage(newYAMLConfig(t, doc), "https://app.example/storage/avatars")
			if err != nil || store == nil {
				t.Fatalf("%s: newAvatarStorage returned %v, %v, want a store", doc, store, err)
			}
			if got := storage.PublicURL(store, "u-00000000001/0123456789abcdef.png"); got != "https://app.example/storage/avatars/u-00000000001/0123456789abcdef.png" {
				t.Errorf("%s: a picture is linked at %q", doc, got)
			}
			if got := newAvatars(store, image.New(), nil); got == nil {
				t.Errorf("%s: newAvatars returned none, want an avatar service", doc)
			}
		}
	})

	t.Run("an s3 section that does not read refuses to start", func(t *testing.T) {
		if _, err := newAvatarStorage(newYAMLConfig(t, "s3: [not, a, map]"), ""); err == nil {
			t.Error("newAvatarStorage returned no error, want one")
		}
	})

	t.Run("an S3 client that cannot be built refuses to start", func(t *testing.T) {
		old := newS3
		defer func() { newS3 = old }()
		newS3 = func(s3.Params) (s3.Service, error) { return nil, errors.New("no S3 credentials configured") }
		_, err := newAvatarStorage(newYAMLConfig(t, "s3: {endpoint: 'https://s3.example', bucket: b}"), "")
		if err == nil || err.Error() != "s3: no S3 credentials configured" {
			t.Errorf("newAvatarStorage returned %v, want \"s3: no S3 credentials configured\"", err)
		}
	})

	t.Run("an access key without its secret refuses to start", func(t *testing.T) {
		_, err := newAvatarStorage(newYAMLConfig(t, "s3: {bucket: b, accessKey: ak}"), "")
		if !errors.Is(err, s3.ErrHalfCredentials) {
			t.Errorf("newAvatarStorage returned %v, want ErrHalfCredentials", err)
		}
	})
}

// Links earlier versions saved at a bucket with no publicUrl move to the
// server: at its endpoint, or at AWS's own addresses for it, since an AWS
// endpoint may have been cleared for the default. Only what the bucket
// holds now moves: pictures and icons, and the stores kept in S3. With a
// publicUrl, or no bucket, there were none to move.
func TestMoveBucketLinks(t *testing.T) {
	t.Cleanup(func() { storedlink.SetMoves() })
	const files = "https://app.example/storage"
	bases := []string{
		"https://minio.example/my%20b",
		"https://s3.eu-west-1.amazonaws.com/my%20b",
		"https://s3.amazonaws.com/my%20b",
		"https://my%20b.s3.eu-west-1.amazonaws.com",
		"https://my%20b.s3.amazonaws.com",
	}
	all := []bool{true, true, true, true, true}
	none := []bool{false, false, false, false, false}
	for _, tc := range []struct {
		doc string
		ns  string
		at  []bool
	}{
		{"s3: {endpoint: 'https://minio.example/', region: eu-west-1, bucket: 'my b'}", "avatars", all},
		{"s3: {endpoint: 'https://minio.example/', region: eu-west-1, bucket: 'my b'}", "login-icons", all},
		{"s3: {region: eu-west-1, bucket: 'my b'}", "avatars", []bool{false, true, true, true, true}},
		// A store kept in S3 moves; one kept on disk now keeps its bucket links.
		{"artifacts: {storage: s3}\ns3: {endpoint: 'https://minio.example', region: eu-west-1, bucket: 'my b'}", "artifacts", all},
		{"skills: {storage: ' S3 '}\ns3: {endpoint: 'https://minio.example', region: eu-west-1, bucket: 'my b'}", "skills", all},
		{"pano: {storage: s3}\ns3: {endpoint: 'https://minio.example', region: eu-west-1, bucket: 'my b'}", "pano", all},
		{"artifacts: {storage: local}\ns3: {endpoint: 'https://minio.example', region: eu-west-1, bucket: 'my b'}", "artifacts", none},
		{"s3: {endpoint: 'https://minio.example', bucket: 'my b', publicUrl: 'https://cdn/'}", "avatars", none},
		{"s3: {endpoint: 'https://minio.example'}", "avatars", none},
		{"s3: [not, a, map]", "avatars", none},
	} {
		moveBucketLinks(newYAMLConfig(t, tc.doc), files)
		for i, base := range bases {
			link := base + "/" + tc.ns + "/k"
			want := link
			if tc.at[i] {
				want = files + "/" + tc.ns + "/k"
			}
			if got := storedlink.Read(link); got != want {
				t.Errorf("%s: %s moved to %q, want %q", tc.doc, link, got, want)
			}
		}
	}
}

func TestNewRefusesAnS3ClientForAvatarsThatCannotBeBuilt(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("ENV", "development")
	t.Setenv("AGENTRQ_AUTH_JWT_SECRET", "avatars-test-secret")
	t.Setenv("AGENTRQ_SQLITE_DSN", filepath.Join(dir, "agentrq.db"))
	t.Setenv("AGENTRQ_STORAGE_DIR", dir)
	t.Setenv("AGENTRQ_S3_ENDPOINT", "https://s3.example")
	t.Setenv("AGENTRQ_S3_BUCKET", "b")
	t.Chdir("../../cmd/server")
	old := newS3
	defer func() { newS3 = old }()
	newS3 = func(s3.Params) (s3.Service, error) { return nil, errors.New("no S3 credentials configured") }
	svc, err := config.New()
	if err != nil {
		t.Fatal(err)
	}
	var cfg Config
	for key, dst := range map[string]any{"app": &cfg.App, "auth": &cfg.Auth, "storage": &cfg.Storage, "idgen": &cfg.Idgen} {
		if err := svc.Populate(key, dst); err != nil {
			t.Fatalf("config %s: %v", key, err)
		}
	}
	cfg.ConfigSvc = svc
	if _, err := New(cfg); err == nil || !strings.Contains(err.Error(), "avatars: s3: no S3 credentials configured") {
		t.Fatalf("New = %v, want the avatars' S3 client refused", err)
	}
}

// A running server's push and pictures keep their own guarded clients; only a
// test's stand-ins are reached over the default transport.
func TestOnlyATestReplacesTheOutsideClient(t *testing.T) {
	if got := outsideClient(false); got != nil {
		t.Errorf("a running server is given %v", got)
	}
	if got := outsideClient(true); got == nil || got.Transport != nil || got.Timeout == 0 {
		t.Errorf("a test is given %+v", got)
	}
}
