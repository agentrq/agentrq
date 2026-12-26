// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"
	"testing"

	s3mocks "github.com/agentrq/agentrq/backend/internal/service/mocks/s3"

	"github.com/agentrq/agentrq/backend/internal/service/s3"
	"github.com/agentrq/agentrq/backend/internal/service/storage"
	"github.com/golang/mock/gomock"
)

func TestNewLoginIconStorage(t *testing.T) {
	t.Run("keeps icons on disk, read through the server, without an S3 bucket", func(t *testing.T) {
		dir := t.TempDir()
		for _, doc := range []string{"{}", "s3: {endpoint: 'https://s3.example'}", "s3: {endpoint: ' ', bucket: ' '}"} {
			got, err := newLoginIconStorage(newYAMLConfig(t, doc), filepath.Join(dir, "login-icons"), "https://app.example/storage/login-icons")
			if err != nil {
				t.Fatalf("%s: %v", doc, err)
			}
			if link := storage.PublicURL(got, "0123456789abcdef"); link != "https://app.example/storage/login-icons/0123456789abcdef" {
				t.Errorf("%s: link = %q, want the server's", doc, link)
			}
		}
	})

	t.Run("keeps icons in the bucket when S3 is configured, linked at the server", func(t *testing.T) {
		got, err := newLoginIconStorage(newYAMLConfig(t, "s3: {endpoint: 'http://127.0.0.1:9', region: us-east-1, bucket: b}"), t.TempDir(), "https://app.example/storage/login-icons")
		if err != nil {
			t.Fatal(err)
		}
		if link := storage.PublicURL(got, "0123456789abcdef"); link != "https://app.example/storage/login-icons/0123456789abcdef" {
			t.Errorf("link = %q, want the server's", link)
		}
	})

	t.Run("at the bucket's public base when it has one", func(t *testing.T) {
		got, err := newLoginIconStorage(newYAMLConfig(t, "s3: {region: us-east-1, bucket: b, publicUrl: 'https://cdn.example/'}"), t.TempDir(), "https://app.example/storage/login-icons")
		if err != nil {
			t.Fatal(err)
		}
		if link := storage.PublicURL(got, "0123456789abcdef"); link != "https://cdn.example/login-icons/0123456789abcdef" {
			t.Errorf("link = %q, want the CDN's", link)
		}
	})

	t.Run("an s3 section that does not read refuses to start", func(t *testing.T) {
		if _, err := newLoginIconStorage(newYAMLConfig(t, "s3: [not, a, map]"), t.TempDir(), "u"); err == nil {
			t.Error("newLoginIconStorage returned no error, want one")
		}
	})

	t.Run("an icon kept on disk before there was a bucket is still read there", func(t *testing.T) {
		dir := t.TempDir()
		local, err := storage.NewNestedPublic(dir, "u")
		if err != nil {
			t.Fatal(err)
		}
		if err := local.Save("0123456789abcdef", base64.StdEncoding.EncodeToString([]byte("png"))); err != nil {
			t.Fatal(err)
		}
		client := s3mocks.NewMockService(gomock.NewController(t))
		client.EXPECT().Get(gomock.Any(), "login-icons", "0123456789abcdef").Return(nil, errors.New("NoSuchKey"))
		old := newS3
		defer func() { newS3 = old }()
		newS3 = func(s3.Params) (s3.Service, error) { return client, nil }
		got, err := newLoginIconStorage(newYAMLConfig(t, "s3: {bucket: b}"), dir, "https://app.example/storage/login-icons")
		if err != nil {
			t.Fatal(err)
		}
		if raw, err := got.LoadRaw("0123456789abcdef"); err != nil || string(raw) != "png" {
			t.Errorf("read %q, %v", raw, err)
		}

		// A folder for them that cannot be made stops the start.
		blocker := filepath.Join(t.TempDir(), "file")
		if err := os.WriteFile(blocker, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := newLoginIconStorage(newYAMLConfig(t, "s3: {bucket: b}"), filepath.Join(blocker, "icons"), "u"); err == nil {
			t.Error("a folder that cannot be made was taken")
		}
	})

	t.Run("an S3 client that cannot be built refuses to start", func(t *testing.T) {
		old := newS3
		defer func() { newS3 = old }()
		newS3 = func(s3.Params) (s3.Service, error) { return nil, errors.New("no S3 credentials configured") }
		_, err := newLoginIconStorage(newYAMLConfig(t, "s3: {endpoint: 'https://s3.example', bucket: b}"), t.TempDir(), "u")
		if err == nil || err.Error() != "s3: no S3 credentials configured" {
			t.Errorf("newLoginIconStorage returned %v", err)
		}
	})
}
