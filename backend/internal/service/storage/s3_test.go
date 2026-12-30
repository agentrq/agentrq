// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package storage

import (
	"context"
	"encoding/base64"
	"errors"
	"github.com/mustafaturan/monoflake"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	s3mocks "github.com/agentrq/agentrq/backend/internal/service/mocks/s3"
	"github.com/agentrq/agentrq/backend/internal/service/s3"
	"github.com/golang/mock/gomock"
	"gopkg.in/yaml.v3"
)

func TestS3Storage(t *testing.T) {
	ctrl := gomock.NewController(t)
	client := s3mocks.NewMockService(ctrl)
	s := NewS3(client, "skills")
	b64 := base64.StdEncoding.EncodeToString([]byte("hello"))

	t.Run("SaveIsPrivate", func(t *testing.T) {
		client.EXPECT().PutPrivate(gomock.Any(), "skills", "skill-1", []byte("hello"), "application/octet-stream").
			DoAndReturn(func(ctx context.Context, _, _ string, _ []byte, _ string) (string, error) {
				if _, ok := ctx.Deadline(); !ok {
					t.Error("S3 call has no deadline")
				}
				return "etag", nil
			})
		if err := s.Save("skill-1", b64); err != nil {
			t.Fatal(err)
		}
		client.EXPECT().PutPrivate(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Return("", errors.New("S3 unavailable"))
		if err := s.Save("skill-1", b64); err == nil || err.Error() != "S3 unavailable" {
			t.Errorf("got %v", err)
		}
	})

	t.Run("Load", func(t *testing.T) {
		client.EXPECT().Get(gomock.Any(), "skills", "skill-1").Return([]byte("hello"), nil).Times(2)
		raw, err := s.LoadRaw("skill-1")
		if err != nil || string(raw) != "hello" {
			t.Fatalf("raw: %q, %v", raw, err)
		}
		enc, err := s.Load("skill-1")
		if err != nil || enc != b64 {
			t.Fatalf("load: %q, %v", enc, err)
		}
		client.EXPECT().Get(gomock.Any(), gomock.Any(), gomock.Any()).Return(nil, errors.New("object not found"))
		if _, err := s.Load("skill-1"); err == nil {
			t.Error("want error")
		}
	})

	t.Run("Delete", func(t *testing.T) {
		client.EXPECT().Delete(gomock.Any(), "skills", "skill-1").Return(nil)
		if err := s.Delete("skill-1"); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("Refusals", func(t *testing.T) {
		// No call reaches S3 for any of these; gomock fails the test if one does.
		if err := s.Save("x", "not-base64-!!!"); err == nil {
			t.Error("bad base64 saved")
		}
		for _, id := range []string{"", ".", "..", "../x", "a/../b", "a//b", "/a", "a/"} {
			if err := s.Save(id, b64); err == nil {
				t.Errorf("save %q accepted", id)
			}
			if _, err := s.LoadRaw(id); err == nil {
				t.Errorf("load %q accepted", id)
			}
			if err := s.Delete(id); err == nil {
				t.Errorf("delete %q accepted", id)
			}
		}
	})
}

// A large public blob has longer to go too, and keeps its link.
func TestS3PublicLarge(t *testing.T) {
	client := s3mocks.NewMockService(gomock.NewController(t))
	client.EXPECT().PutPrivate(gomock.Any(), "artifacts", "k", []byte("x"), gomock.Any()).DoAndReturn(func(ctx context.Context, _, _ string, _ []byte, _ string) (string, error) {
		if at, _ := ctx.Deadline(); time.Until(at) < time.Minute {
			t.Error("storing it is cut short")
		}
		return "", nil
	})
	client.EXPECT().PublicURL(gomock.Any(), "artifacts", "k").Return("")
	s := NewS3PublicLarge(client, "artifacts", "https://app.example/storage/artifacts/", time.Hour)
	if link, err := SaveBlob(s, "k", "eA==", ""); err != nil || link != "https://app.example/storage/artifacts/k" {
		t.Errorf("answered %q, %v", link, err)
	}
}

// A large blob has longer to go and come; deleting it does not.
func TestS3Large(t *testing.T) {
	client := s3mocks.NewMockService(gomock.NewController(t))
	s := NewS3Large(client, "imports", time.Hour)
	long := func(ctx context.Context) bool { at, ok := ctx.Deadline(); return ok && time.Until(at) > time.Minute }
	client.EXPECT().PutPrivate(gomock.Any(), "imports", "k", []byte("x"), gomock.Any()).DoAndReturn(func(ctx context.Context, _, _ string, _ []byte, _ string) (string, error) {
		if !long(ctx) {
			t.Error("storing it is cut short")
		}
		return "", nil
	})
	client.EXPECT().Get(gomock.Any(), "imports", "k").DoAndReturn(func(ctx context.Context, _, _ string) ([]byte, error) {
		if !long(ctx) {
			t.Error("reading it is cut short")
		}
		return []byte("x"), nil
	})
	client.EXPECT().Delete(gomock.Any(), "imports", "k").DoAndReturn(func(ctx context.Context, _, _ string) error {
		if long(ctx) {
			t.Error("a store that hangs is waited for")
		}
		return nil
	})
	if err := SaveRaw(s, "k", []byte("x"), ""); err != nil {
		t.Error(err)
	}
	if _, err := s.LoadRaw("k"); err != nil {
		t.Error(err)
	}
	if err := s.Delete("k"); err != nil {
		t.Error(err)
	}
}

func TestS3PublicStorage(t *testing.T) {
	ctrl := gomock.NewController(t)
	client := s3mocks.NewMockService(ctrl)
	s := NewS3Public(client, "attachments", "https://app.example/storage/artifacts/")
	b64 := base64.StdEncoding.EncodeToString([]byte("png"))
	id := monoflake.ID(3).String()
	key := AttachmentKey(1, 2, id)

	client.EXPECT().PutPrivate(gomock.Any(), "attachments", key, []byte("png"), "image/png").Return("etag", nil)
	client.EXPECT().PublicURL(gomock.Any(), "attachments", key).Return("https://cdn/attachments/" + key)
	got, err := SaveAttachment(s, 1, 2, id, b64, "image/png")
	if err != nil || got != "https://cdn/attachments/"+key {
		t.Fatalf("got %q, %v", got, err)
	}

	// A type a browser could run, or none, is stored as a download.
	for _, ct := range []string{"", "text/html", "image/svg+xml", "application/javascript"} {
		client.EXPECT().PutPrivate(gomock.Any(), "attachments", key, []byte("png"), "application/octet-stream").Return("etag", nil)
		client.EXPECT().PublicURL(gomock.Any(), "attachments", key).Return("u")
		if _, err := SaveAttachment(s, 1, 2, id, b64, ct); err != nil {
			t.Fatal(err)
		}
	}

	// A failed upload has no link.
	client.EXPECT().PutPrivate(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Return("", errors.New("S3 unavailable"))
	if got, err := SaveAttachment(s, 1, 2, id, b64, "image/png"); err == nil || got != "" {
		t.Fatalf("got %q, %v", got, err)
	}

	// Plain Save keeps working, as the fork and cleanup paths rely on the Service interface.
	client.EXPECT().PutPrivate(gomock.Any(), "attachments", "a4", []byte("png"), "application/octet-stream").Return("etag", nil)
	if err := s.Save("a4", b64); err != nil {
		t.Fatal(err)
	}
}

// With no publicUrl the bucket is private, and every link is the server's:
// one saved, and one an agent is handed for a file stored with a bucket link.
func TestS3PublicStorageServedByTheServer(t *testing.T) {
	ctrl := gomock.NewController(t)
	client := s3mocks.NewMockService(ctrl)
	client.EXPECT().PublicURL(gomock.Any(), gomock.Any(), gomock.Any()).Return("").AnyTimes()
	s := WithFallback(NewS3Public(client, "artifacts", "https://app.example/storage/artifacts"), NewS3(client, "old"))
	key := AttachmentKey(1, 2, monoflake.ID(3).String())
	want := "https://app.example/storage/artifacts/" + key

	client.EXPECT().PutPrivate(gomock.Any(), "artifacts", key, []byte("png"), "image/png").Return("etag", nil)
	if got, err := SaveBlob(s, key, base64.StdEncoding.EncodeToString([]byte("png")), "image/png"); err != nil || got != want {
		t.Fatalf("saved at %q, %v; want %q", got, err, want)
	}
	// A reader sent to the bucket gets none of the server's sandbox headers,
	// so a page is stored as a type no browser runs.
	client.EXPECT().PutPrivate(gomock.Any(), "artifacts", key, []byte("<b>"), "application/octet-stream").Return("etag", nil)
	if _, err := SaveBlob(s, key, base64.StdEncoding.EncodeToString([]byte("<b>")), "text/html"); err != nil {
		t.Fatal(err)
	}
	if got := ReadURL(s, key, "https://s3/b/artifacts/"+key); got != want {
		t.Fatalf("got %q, want the server's link in place of the bucket's", got)
	}
	if got := ReadURL(s, "../db", "https://s3/stored"); got != "https://s3/stored" {
		t.Fatalf("got %q, want a key that is no key given no link of the server's", got)
	}
}

// A reader of a file in the bucket is sent to a link signed for the moment,
// and a key that is no key is never signed.
func TestS3PublicStorageRedirectURL(t *testing.T) {
	ctrl := gomock.NewController(t)
	client := s3mocks.NewMockService(ctrl)
	s := WithFallback(NewS3Public(client, "skills", "https://app.example/storage/skills"), NewS3(client, "old"))
	key := "u-1/skill-2/" + monoflake.ID(3).String()

	client.EXPECT().Has(gomock.Any(), "skills", key).Return(true, nil)
	client.EXPECT().SignedURL(gomock.Any(), "skills", key, "text/plain", time.Minute).
		DoAndReturn(func(ctx context.Context, _, _, _ string, _ time.Duration) (string, error) {
			if _, ok := ctx.Deadline(); !ok {
				t.Error("signing has no deadline")
			}
			return "https://s3/signed", nil
		})
	r, ok := s.(Redirector)
	if !ok {
		t.Fatal("a bucket store wrapped in a fallback no longer redirects")
	}
	if got, err := r.RedirectURL(key, "text/plain", time.Minute); err != nil || got != "https://s3/signed" {
		t.Fatalf("got %q, %v", got, err)
	}
	if _, err := r.RedirectURL("../db", "", time.Minute); err == nil {
		t.Fatal("a key that is no key was signed")
	}

	// A key the bucket does not hold is not signed, and neither is one it
	// cannot be asked about: both are left to LoadRaw.
	client.EXPECT().Has(gomock.Any(), "skills", key).Return(false, nil)
	if got, err := r.RedirectURL(key, "", time.Minute); err != nil || got != "" {
		t.Fatalf("missing: got %q, %v", got, err)
	}
	client.EXPECT().Has(gomock.Any(), "skills", key).Return(false, errors.New("403"))
	if got, err := r.RedirectURL(key, "", time.Minute); err == nil || got != "" {
		t.Fatalf("unknown: got %q, %v", got, err)
	}

	// A fallback over a store that keeps its bytes has nowhere to send a reader.
	local, err := NewNestedPublic(t.TempDir(), "u")
	if err != nil {
		t.Fatal(err)
	}
	if got, err := WithFallback(local, local).(Redirector).RedirectURL(key, "", time.Minute); err != nil || got != "" {
		t.Fatalf("got %q, %v, want none", got, err)
	}
}

// With a publicUrl, links are the bucket's, and a stored one is kept.
func TestS3PublicStorageWithAPublicBase(t *testing.T) {
	ctrl := gomock.NewController(t)
	client := s3mocks.NewMockService(ctrl)
	s := WithFallback(NewS3Public(client, "artifacts", "https://app.example/storage/artifacts"), NewS3(client, "old"))
	key := AttachmentKey(1, 2, monoflake.ID(3).String())

	client.EXPECT().PublicURL(gomock.Any(), "artifacts", key).Return("https://cdn/artifacts/" + key).Times(2)
	if got := PublicURL(s, key); got != "https://cdn/artifacts/"+key {
		t.Fatalf("got %q", got)
	}
	if got := ReadURL(s, key, "https://cdn/stored"); got != "https://cdn/stored" {
		t.Fatalf("got %q, want the stored link", got)
	}

	// Neither a private store nor one wrapping it has links to move.
	for _, svc := range []Service{NewS3(client, "x"), WithFallback(NewS3(client, "x"), NewS3(client, "y"))} {
		if got := ReadURL(svc, key, "https://h/stored"); got != "https://h/stored" {
			t.Fatalf("got %q, want the stored link as it is", got)
		}
	}
}

// fakeBucket is a path-style S3 endpoint holding objects in memory.
type fakeBucket struct {
	mu        sync.Mutex
	objects   map[string][]byte
	acls      []string
	checksums []string
	types     []string
}

func (b *fakeBucket) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !strings.HasPrefix(r.Header.Get("Authorization"), "AWS4-HMAC-SHA256 Credential=ak/") {
		http.Error(w, "unsigned", http.StatusForbidden)
		return
	}
	switch r.Method {
	case http.MethodPut:
		data, _ := io.ReadAll(r.Body)
		b.objects[r.URL.Path] = data
		b.acls = append(b.acls, r.Header.Get("X-Amz-Acl"))
		b.types = append(b.types, r.Header.Get("Content-Type"))
		sums := r.Header.Get("X-Amz-Trailer")
		for h := range r.Header {
			if strings.HasPrefix(h, "X-Amz-Checksum-") {
				sums += h
			}
		}
		b.checksums = append(b.checksums, sums)
		w.Header().Set("ETag", `"e"`)
	case http.MethodGet:
		data, ok := b.objects[r.URL.Path]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`<Error><Code>NoSuchKey</Code></Error>`))
			return
		}
		_, _ = w.Write(data)
	case http.MethodDelete:
		delete(b.objects, r.URL.Path)
		w.WriteHeader(http.StatusNoContent)
	}
}

type s3Config map[string]any

func (c s3Config) Populate(key string, out any) error {
	b, _ := yaml.Marshal(c[key])
	return yaml.Unmarshal(b, out)
}
func (s3Config) Env() string          { return "test" }
func (s3Config) App() string          { return "AgentRQ" }
func (s3Config) AppShortName() string { return "agentrq" }
func (s3Config) Version() string      { return "v0" }
func (s3Config) Keys() []string       { return nil }

// TestS3Storage_RealClient runs the adapter through the real AWS SDK against
// a local endpoint, so the key layout and the missing public ACL are what a
// bucket actually receives.
func TestS3Storage_RealClient(t *testing.T) {
	bucket := &fakeBucket{objects: map[string][]byte{}}
	srv := httptest.NewServer(bucket)
	defer srv.Close()
	client, err := s3.New(s3.Params{Config: s3Config{"s3": map[string]any{
		"endpoint": srv.URL, "accessKey": "ak", "secretAccessKey": "sk", "region": "us-east-1", "bucket": "b",
	}}})
	if err != nil {
		t.Fatal(err)
	}
	s := NewS3(client, "skills")

	const key = "w-1/skill-2/3"
	if err := s.Save(key, base64.StdEncoding.EncodeToString([]byte("# tdd"))); err != nil {
		t.Fatal(err)
	}
	if got := string(bucket.objects["/b/skills/"+key]); got != "# tdd" {
		t.Fatalf("bucket holds %q at /b/skills/%s: %v", got, key, bucket.objects)
	}
	if len(bucket.acls) != 1 || bucket.acls[0] != "" {
		t.Errorf("a skill was uploaded with ACL %q", bucket.acls)
	}
	// Some S3-compatible stores reject the SDK's default flexible checksums.
	if len(bucket.checksums) != 1 || bucket.checksums[0] != "" {
		t.Errorf("upload asked for checksum %q", bucket.checksums)
	}
	raw, err := s.LoadRaw(key)
	if err != nil || string(raw) != "# tdd" {
		t.Fatalf("load: %q, %v", raw, err)
	}
	if err := s.Delete(key); err != nil {
		t.Fatal(err)
	}
	// A missing object is fs.ErrNotExist, as a missing file on disk is.
	if _, err := s.LoadRaw(key); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("a deleted skill loads with %v, want fs.ErrNotExist", err)
	}
}

// TestS3PublicStorage_RealClient checks the object the real SDK uploaded
// went up with its own type and no ACL, and is linked at the server, since
// the bucket has no publicUrl.
func TestS3PublicStorage_RealClient(t *testing.T) {
	bucket := &fakeBucket{objects: map[string][]byte{}}
	srv := httptest.NewServer(bucket)
	defer srv.Close()
	client, err := s3.New(s3.Params{Config: s3Config{"s3": map[string]any{
		"endpoint": srv.URL, "accessKey": "ak", "secretAccessKey": "sk", "region": "us-east-1", "bucket": "b",
	}}})
	if err != nil {
		t.Fatal(err)
	}
	// Workspace 62 and task 63 are 10 and 11 in base62.
	id := monoflake.ID(64).String()
	link, err := SaveAttachment(NewS3Public(client, "attachments", "https://app.example/storage/artifacts"), 62, 63, id, base64.StdEncoding.EncodeToString([]byte("gif")), "image/gif")
	if err != nil {
		t.Fatal(err)
	}
	key := "/b/attachments/w-00000000010/00000000011/" + id
	if want := "https://app.example/storage/artifacts/w-00000000010/00000000011/" + id; link != want {
		t.Errorf("link %q, want the server's %q", link, want)
	}
	if got := string(bucket.objects[key]); got != "gif" {
		t.Errorf("bucket holds %q: %v", got, bucket.objects)
	}
	if len(bucket.types) != 1 || bucket.types[0] != "image/gif" || bucket.acls[0] != "" {
		t.Errorf("uploaded as %q with ACL %q", bucket.types, bucket.acls)
	}
}

func TestSaveRawAttachment(t *testing.T) {
	client := s3mocks.NewMockService(gomock.NewController(t))
	s := NewS3Public(client, "attachments", "https://app.example/storage/artifacts")
	key := AttachmentKey(1, 2, "id")
	data := []byte("html")
	client.EXPECT().PutPrivate(gomock.Any(), "attachments", key, data, "application/octet-stream").Return("etag", nil)
	client.EXPECT().PublicURL(gomock.Any(), "attachments", key).Return("https://cdn/" + key)
	if link, err := SaveRawAttachment(s, 1, 2, "id", data, "text/html"); err != nil || link != "https://cdn/"+key {
		t.Fatalf("got %q, %v", link, err)
	}
	if link, err := SaveRawAttachment(s, 1, 2, "../bad", data, "text/html"); err == nil || link != "" {
		t.Fatalf("invalid key got %q, %v", link, err)
	}
	// A store implementing only Service still accepts base64.
	local, err := NewNested(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if link, err := SaveRawAttachment(struct{ Service }{local}, 1, 2, "id", data, "text/html"); err != nil || link != "" {
		t.Fatalf("private store got %q, %v", link, err)
	}
	if b, err := local.LoadRaw(key); err != nil || string(b) != "html" {
		t.Fatalf("stored %q, %v", b, err)
	}
}

// Only a blob known to be in the bucket gets the bucket's link, any other the
// server's own.
func TestShareURL(t *testing.T) {
	for name, tc := range map[string]struct{ public, saved, want string }{
		"no publicUrl":          {"", "https://app.example/storage/a/k", "https://app.example/storage/a/k"},
		"saved under it":        {"https://cdn/a/k", "https://cdn/a/k", "https://cdn/a/k"},
		"saved at the bucket":   {"https://cdn/a/k", "https://s3.example/b/a/k", "https://app.example/storage/a/k"},
		"saved by the server":   {"https://cdn/a/k", "https://app.example/storage/a/k", "https://app.example/storage/a/k"},
		"at its former address": {"https://cdn/a/k", "https://old.example/storage/a/k", "https://app.example/storage/a/k"},
		"no link saved":         {"https://cdn/a/k", "", "https://cdn/a/k"},
	} {
		// One each: a mock keeps to the first answer it was given.
		client := s3mocks.NewMockService(gomock.NewController(t))
		client.EXPECT().PublicURL(gomock.Any(), "a", "k").Return(tc.public).AnyTimes()
		s := WithFallback(NewS3Public(client, "a", "https://app.example/storage/a"), NewS3(client, "old"))
		if got := ShareURL(s, "k", tc.saved); got != tc.want {
			t.Errorf("%s: %q, want %q", name, got, tc.want)
		}
	}
	local, err := NewNestedPublic(t.TempDir(), "https://app.example/storage/a")
	if err != nil {
		t.Fatal(err)
	}
	if got := ShareURL(local, "k", ""); got != "https://app.example/storage/a/k" {
		t.Errorf("on disk: %q", got)
	}
	if got := ShareURL(struct{ Service }{local}, "k", ""); got != "" {
		t.Errorf("a private store: %q", got)
	}
}
