// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"context"
	"encoding/base64"
	"errors"
	"testing"

	"time"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/agentrq/agentrq/backend/internal/service/storage"
)

// redirecting is a store that sends readers elsewhere, or fails to.
type redirecting struct {
	storage.Service
	link     string
	err      error
	gotType  string
	gotTTL   time.Duration
	gotCalls int
}

func (r *redirecting) RedirectURL(_, contentType string, ttl time.Duration) (string, error) {
	r.gotType, r.gotTTL = contentType, ttl
	r.gotCalls++
	return r.link, r.err
}

// A file in a bucket is not read: the reader is sent to a signed link, a skill
// file's served as plain text. When none can be signed, the bytes still go.
func TestGetPublicFileRedirectsToTheBucket(t *testing.T) {
	local, err := storage.NewNestedPublic(t.TempDir(), "u")
	if err != nil {
		t.Fatal(err)
	}
	const key = "u-00000000001/skill-00000000002/00000000003"
	if err := local.Save(key, base64.StdEncoding.EncodeToString([]byte("# skill"))); err != nil {
		t.Fatal(err)
	}
	req := entity.GetPublicFileRequest{Kind: entity.PublicFileSkills, Key: key}

	store := &redirecting{Service: local, link: "https://s3/signed"}
	res, err := New(Params{SkillStorage: store}).GetPublicFile(context.Background(), req)
	if err != nil || res.RedirectURL != "https://s3/signed" || res.Data != nil {
		t.Fatalf("got %+v, %v, want the signed link", res, err)
	}
	if store.gotType != skillContentType || store.gotTTL != publicFileRedirectTTL {
		t.Errorf("signed as %q for %s", store.gotType, store.gotTTL)
	}

	// Anything but a skill file is served as it was stored.
	avatars := &redirecting{Service: local, link: "https://s3/signed"}
	if _, err := New(Params{AvatarStorage: avatars}).GetPublicFile(context.Background(), entity.GetPublicFileRequest{Kind: entity.PublicFileAvatars, Key: "u-00000000001/0123456789abcdef.png"}); err != nil || avatars.gotType != "" {
		t.Errorf("an avatar signed as %q, %v", avatars.gotType, err)
	}

	for _, store := range []*redirecting{{Service: local, err: errors.New("no credentials")}, {Service: local}} {
		res, err = New(Params{SkillStorage: store}).GetPublicFile(context.Background(), req)
		if err != nil || res.RedirectURL != "" || string(res.Data) != "# skill" {
			t.Fatalf("got %+v, %v, want the bytes", res, err)
		}
	}

	// A key the server does not make is refused before anything is signed.
	store = &redirecting{Service: local, link: "https://s3/signed"}
	if _, err := New(Params{SkillStorage: store}).GetPublicFile(context.Background(), entity.GetPublicFileRequest{Kind: entity.PublicFileSkills, Key: "../agentrq.db"}); !errors.Is(err, base.ErrNotFound) || store.gotCalls != 0 {
		t.Fatalf("%v after %d signings, want not found and none", err, store.gotCalls)
	}
}

// A sign-in picture is read from the avatar store, by its key alone, and is
// not found where the server keeps none.
func TestGetPublicFileReadsASignInPicture(t *testing.T) {
	avatars, err := storage.NewNestedPublic(t.TempDir(), "u")
	if err != nil {
		t.Fatal(err)
	}
	const key = "u-00000000001/0123456789abcdef.png"
	if err := avatars.Save(key, base64.StdEncoding.EncodeToString([]byte("\x89PNG\r\n\x1a\n"))); err != nil {
		t.Fatal(err)
	}
	req := entity.GetPublicFileRequest{Kind: entity.PublicFileAvatars, Key: key}

	res, err := New(Params{AvatarStorage: avatars}).GetPublicFile(context.Background(), req)
	if err != nil || res.ContentType != "image/png" {
		t.Fatalf("got %+v, %v", res, err)
	}
	if _, err := New(Params{}).GetPublicFile(context.Background(), req); !errors.Is(err, base.ErrNotFound) {
		t.Fatalf("with no avatar store: %v, want not found", err)
	}
	req.Key = "u-00000000001/0123456789abcdef.svg"
	if _, err := New(Params{AvatarStorage: avatars}).GetPublicFile(context.Background(), req); !errors.Is(err, base.ErrNotFound) {
		t.Fatalf("a key the server does not make: %v, want not found", err)
	}
}
