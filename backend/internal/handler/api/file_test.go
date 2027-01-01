// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"encoding/base64"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/internal/controller/crud"
	s3mocks "github.com/agentrq/agentrq/backend/internal/service/mocks/s3"
	"github.com/agentrq/agentrq/backend/internal/service/storage"
	"github.com/gofiber/fiber/v3"
	"github.com/golang/mock/gomock"
)

// publicFileApp serves the public file routes, through the real controller,
// from a storage dir laid out as the server lays it out, with a secret beside
// the two served directories and a symlink out of one of them.
type publicFiles struct {
	dir                       string
	app                       *fiber.App
	crud                      crud.Controller
	attKey, htmlKey, skillKey string
	avatarKey                 string
}

func publicFileApp(t *testing.T) publicFiles {
	t.Helper()
	dir := t.TempDir()
	write := func(path, content string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0644); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(dir, "agentrq.db"), "SECRET DATABASE")
	write(filepath.Join(dir, "00000000009"), "legacy flat attachment")

	atts, err := storage.NewNestedPublic(filepath.Join(dir, "artifacts"), "u")
	if err != nil {
		t.Fatal(err)
	}
	skills, err := storage.NewNestedPublic(filepath.Join(dir, "skills"), "u")
	if err != nil {
		t.Fatal(err)
	}
	avatars, err := storage.NewNestedPublic(filepath.Join(dir, "avatars"), "u")
	if err != nil {
		t.Fatal(err)
	}
	enc := func(v string) string { return base64.StdEncoding.EncodeToString([]byte(v)) }
	f := publicFiles{
		dir:       dir,
		attKey:    storage.AttachmentKey(1, 2, monoflake.ID(3).String()),
		htmlKey:   storage.AttachmentKey(1, 2, monoflake.ID(4).String()),
		skillKey:  "u-00000000001/skill-00000000002/" + monoflake.ID(6).String(),
		avatarKey: "u-00000000001/0123456789abcdef.png",
	}
	for key, content := range map[string]string{
		f.attKey:  "\x89PNG\r\n\x1a\n image",
		f.htmlKey: "<html><script>alert(1)</script></html>",
	} {
		if err := atts.Save(key, enc(content)); err != nil {
			t.Fatal(err)
		}
	}
	if err := skills.Save(f.skillKey, enc("# <b>skill</b>")); err != nil {
		t.Fatal(err)
	}
	if err := avatars.Save(f.avatarKey, enc("\x89PNG\r\n\x1a\n picture")); err != nil {
		t.Fatal(err)
	}
	// A link-shaped name that is a symlink to the database.
	escape := filepath.Join(dir, "artifacts", "w-00000000001", "00000000002", "00000000007")
	if err := os.Symlink(filepath.Join(dir, "agentrq.db"), escape); err != nil {
		t.Fatal(err)
	}

	f.app = fiber.New()
	f.crud = crud.New(crud.Params{Storage: storage.WithFallback(atts, mustFlat(t, dir)), SkillStorage: skills, AvatarStorage: avatars})
	h := &handler{crud: f.crud}
	h.registerPublicFileRoutes(f.app)
	return f
}

func mustFlat(t *testing.T, dir string) storage.Service {
	t.Helper()
	s, err := storage.New(dir)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// get sends path exactly as written, with nothing cleaned or re-encoded on the way.
func get(t *testing.T, app *fiber.App, path string) (int, http.Header, string) {
	t.Helper()
	req, _ := http.NewRequest(http.MethodGet, "http://agentrq.example", nil)
	req.URL.Opaque = path
	res, err := app.Test(req)
	if err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	defer res.Body.Close()
	body, _ := io.ReadAll(res.Body)
	return res.StatusCode, res.Header, string(body)
}

// An import's upload lies beside the public files and has no link, whatever
// folder a path asks for.
func TestPublicFile_NeverAnImport(t *testing.T) {
	f := publicFileApp(t)
	key := strings.Repeat("0123456789abcdef", 4)
	if err := os.MkdirAll(filepath.Join(f.dir, "imports"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(f.dir, "imports", key), []byte("upload"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"imports/", "artifacts/../imports/", "artifacts/%2e%2e/imports/", "artifacts/", "skills/../../imports/", "avatars/", "login-icons/", "", "artifacts/imports/"} {
		if status, _, body := get(t, f.app, "/storage/"+path+key); status == http.StatusOK || strings.Contains(body, "upload") {
			t.Errorf("%s: %d %q", path, status, body)
		}
	}
}

func TestPublicFile_ServesALink(t *testing.T) {
	f := publicFileApp(t)

	status, h, body := get(t, f.app, "/storage/artifacts/"+f.attKey)
	if status != http.StatusOK || !strings.HasSuffix(body, " image") {
		t.Fatalf("attachment: %d %q", status, body)
	}
	for k, want := range map[string]string{
		"Content-Type":            "image/png",
		"Content-Disposition":     "inline",
		"X-Content-Type-Options":  "nosniff",
		"Content-Security-Policy": "default-src 'none'; img-src 'self'; media-src 'self'; style-src 'unsafe-inline'; sandbox",
	} {
		if got := h.Get(k); got != want {
			t.Errorf("%s = %q, want %q", k, got, want)
		}
	}

	// A skill file is plain text, whatever it holds.
	status, h, body = get(t, f.app, "/storage/skills/"+f.skillKey)
	if status != http.StatusOK || body != "# <b>skill</b>" || h.Get("Content-Type") != "text/plain; charset=utf-8" {
		t.Errorf("skill: %d %q %q", status, body, h.Get("Content-Type"))
	}

	// A sign-in picture, for a bucket the server reads on the reader's behalf.
	status, h, body = get(t, f.app, "/storage/avatars/"+f.avatarKey)
	if status != http.StatusOK || !strings.HasSuffix(body, " picture") || h.Get("Content-Type") != "image/png" {
		t.Errorf("avatar: %d %q %q", status, body, h.Get("Content-Type"))
	}
}

// A file in a private bucket is not streamed: the route redirects to a
// signed link, kept only while it is the one the slot signs, and never one
// that cannot be read.
func TestPublicFile_RedirectsToTheBucket(t *testing.T) {
	client := s3mocks.NewMockService(gomock.NewController(t))
	app := fiber.New()
	h := &handler{crud: crud.New(crud.Params{Storage: storage.NewS3Public(client, "artifacts", "https://app.example/storage/artifacts")})}
	h.registerPublicFileRoutes(app)
	key := storage.AttachmentKey(1, 2, monoflake.ID(3).String())

	client.EXPECT().Has(gomock.Any(), "artifacts", key).Return(true, nil)
	client.EXPECT().SignedURL(gomock.Any(), "artifacts", key, "", gomock.Any()).Return("https://s3.example/b/artifacts/"+key+"?X-Amz-Signature=x", nil)
	status, hdr, _ := get(t, app, "/storage/artifacts/"+key)
	if status != http.StatusFound || hdr.Get("Location") != "https://s3.example/b/artifacts/"+key+"?X-Amz-Signature=x" || hdr.Get("Cache-Control") != "no-store" {
		t.Fatalf("%d, Location %q, Cache-Control %q", status, hdr.Get("Location"), hdr.Get("Cache-Control"))
	}

	signed := "https://s3.example/b/artifacts/" + key + "?X-Amz-Date=" + time.Now().UTC().Format("20060102T150405Z") + "&X-Amz-Expires=3600&X-Amz-Signature=x"
	client.EXPECT().Has(gomock.Any(), "artifacts", key).Return(true, nil)
	client.EXPECT().SignedURL(gomock.Any(), "artifacts", key, "", gomock.Any()).Return(signed, nil)
	status, hdr, _ = get(t, app, "/storage/artifacts/"+key)
	if cc := hdr.Get("Cache-Control"); status != http.StatusFound || (cc != "private, max-age=900" && cc != "private, max-age=899") {
		t.Fatalf("%d, Cache-Control %q", status, cc)
	}

	// A link that is no link is refused before anything is signed.
	if status, _, _ := get(t, app, "/storage/artifacts/agentrq.db"); status != http.StatusNotFound {
		t.Fatalf("got %d", status)
	}
}

func TestPublicFile_HTMLDownloadsRatherThanRenders(t *testing.T) {
	f := publicFileApp(t)
	status, h, _ := get(t, f.app, "/storage/artifacts/"+f.htmlKey)
	if status != http.StatusOK || h.Get("Content-Type") != "application/octet-stream" || h.Get("Content-Disposition") != "attachment" {
		t.Errorf("html served as %d %q, %q", status, h.Get("Content-Type"), h.Get("Content-Disposition"))
	}
}

func TestPublicFile_RefusesEverythingElse(t *testing.T) {
	f := publicFileApp(t)
	attKey, skillKey := f.attKey, f.skillKey
	ws, task, id := splitKey(attKey)
	for _, path := range []string{
		// Not a link at all.
		"/storage/agentrq.db",
		"/storage/00000000009",
		"/api/v1/files/attachments/" + attKey,
		"/storage/artifacts/agentrq.db",
		"/storage/artifacts/../agentrq.db",
		"/storage/artifacts/" + ws + "/../../agentrq.db",
		"/storage/artifacts/%2e%2e/agentrq.db",
		"/storage/artifacts/" + ws + "/" + task + "/..%2f..%2f..%2fagentrq.db",
		"/storage/artifacts/" + ws + "/" + task + "/..%5c..%5cagentrq.db",
		"/storage/artifacts/" + ws + "/" + task + "/" + id + "%00",
		"/storage/artifacts/" + ws + "/" + task + "/" + id + "/",
		"/storage/artifacts/" + ws + "/" + task + "//" + id,
		"/storage/artifacts//" + attKey,
		"/storage//artifacts/" + attKey,
		"/storage/artifacts/" + ws + "/" + task + "/" + id + ".png",
		"/storage/artifacts/" + ws + "/" + task + "/" + id + "x",
		"/storage/artifacts/" + ws + "/" + task + "/" + id[:len(id)-1],
		"/storage/artifacts/" + ws + "/" + task + "/" + id + "-abcdef",
		"/storage/artifacts/" + ws + "/" + task + "/" + id[:5] + "_" + id[6:],
		"/storage/artifacts/" + ws + "/" + task + "/" + strings.ToUpper(id[:1]) + "%41" + id[2:],
		"/storage/artifacts/" + ws + "/" + task,
		"/storage/artifacts/" + ws + "/" + task + "/" + id + "/" + id,
		"/storage/Attachments/" + attKey,
		"/storage/other/" + attKey,
		// A skill key under attachments, and the other way round.
		"/storage/artifacts/" + skillKey,
		// The old name is not a kind.
		"/storage/attachments/" + attKey,
		"/storage/skills/" + attKey,
		// A legacy attachment, kept flat, has no link.
		"/storage/artifacts/00000000009",
		// Link-shaped, but a symlink out of the directory.
		"/storage/artifacts/" + ws + "/" + task + "/00000000007",
		// Link-shaped, and simply not there.
		"/storage/artifacts/" + ws + "/" + task + "/00000000008",
		"/storage/artifacts/" + attKey + "?x=../../agentrq.db",
		// A sign-in picture by a key the server does not make.
		"/storage/avatars/u-00000000001/0123456789abcdef",
		"/storage/avatars/u-00000000001/0123456789ABCDEF.png",
		"/storage/avatars/u-00000000001/0123456789abcdef.svg",
		"/storage/avatars/u-0000000001/0123456789abcdef.png",
		"/storage/avatars/0123456789abcdef.png",
		"/storage/avatars/u-00000000001/../../agentrq.db",
		"/storage/avatars/" + attKey,
		// Link-shaped, and simply not there.
		"/storage/avatars/u-00000000002/0123456789abcdef.png",
	} {
		status, _, body := get(t, f.app, path)
		if path == "/storage/artifacts/"+attKey+"?x=../../agentrq.db" {
			// A query string is not part of the path; the file is served, and nothing else.
			if status != http.StatusOK || strings.Contains(body, "SECRET") {
				t.Errorf("%s: %d %q", path, status, body)
			}
			continue
		}
		if status != http.StatusNotFound || strings.Contains(body, "SECRET") {
			t.Errorf("%s: %d %q", path, status, body)
		}
	}
}

func splitKey(key string) (ws, task, id string) {
	parts := strings.Split(key, "/")
	return parts[0], parts[1], parts[2]
}

// The file routes are registered by New ahead of the auth middleware, and
// only they are: everything under /api/v1 still wants a session.
func TestNew_PublicFilesNeedNoSession(t *testing.T) {
	f := publicFileApp(t)
	app := fiber.New()
	if _, err := New(Params{Crud: f.crud, Router: app.Group(_routeBasePath), Root: app}); err != nil {
		t.Fatal(err)
	}
	if status, _, body := get(t, app, "/storage/artifacts/"+f.attKey); status != http.StatusOK || !strings.HasSuffix(body, " image") {
		t.Errorf("public file: %d %q", status, body)
	}
	if status, _, _ := get(t, app, "/api/v1/workspaces"); status != http.StatusUnauthorized {
		t.Errorf("an API route without a session: %d", status)
	}

	// Without a root router there are no file routes at all.
	bare := fiber.New()
	if _, err := New(Params{Crud: f.crud, Router: bare.Group(_routeBasePath)}); err != nil {
		t.Fatal(err)
	}
	if status, _, _ := get(t, bare, "/storage/artifacts/"+f.attKey); status != http.StatusNotFound {
		t.Errorf("file routes without a root: %d", status)
	}
}

// Safari asks for two bytes of a video first, and plays none that comes whole.
func TestSendFile_AnswersARange(t *testing.T) {
	app := fiber.New()
	app.Get("/f", func(c fiber.Ctx) error { return SendFile(c, "", "clip.mp4", []byte("0123456789")) })

	for _, c := range []struct {
		method, rng, ifRange string
		status               int
		body, contentRange   string
	}{
		{"GET", "", "", 200, "0123456789", ""},
		{"GET", "bytes=0-1", "", 206, "01", "bytes 0-1/10"},
		{"GET", "bytes=4-", "", 206, "456789", "bytes 4-9/10"},
		{"GET", "bytes=-3", "", 206, "789", "bytes 7-9/10"},
		{"GET", "bytes=8-99", "", 206, "89", "bytes 8-9/10"},
		{"GET", "bytes=10-", "", 416, "", "bytes */10"},
		{"GET", "bytes=0-1,4-5", "", 200, "0123456789", ""},
		{"GET", "bytes=5-2", "", 200, "0123456789", ""},
		{"GET", "lines=0-1", "", 200, "0123456789", ""},
		{"GET", "bytes=0-1", `"v1"`, 200, "0123456789", ""},
		{"HEAD", "bytes=0-1", "", 200, "", ""},
	} {
		req, _ := http.NewRequest(c.method, "/f", nil)
		if c.rng != "" {
			req.Header.Set("Range", c.rng)
		}
		if c.ifRange != "" {
			req.Header.Set("If-Range", c.ifRange)
		}
		res, err := app.Test(req)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(res.Body)
		res.Body.Close()
		if res.StatusCode != c.status || string(body) != c.body || res.Header.Get("Content-Range") != c.contentRange {
			t.Errorf("%s %q: %d %q %q", c.method, c.rng, res.StatusCode, body, res.Header.Get("Content-Range"))
		}
		if h := res.Header; h.Get("Accept-Ranges") != "bytes" || h.Get("Content-Type") != "video/mp4" || h.Get("Content-Disposition") != `inline; filename="clip.mp4"` {
			t.Errorf("%s %q: headers %v", c.method, c.rng, h)
		}
	}
}

func TestPublicFile_AnswersARange(t *testing.T) {
	f := publicFileApp(t)
	req, _ := http.NewRequest(http.MethodGet, "http://agentrq.example/storage/skills/"+f.skillKey, nil)
	req.Header.Set("Range", "bytes=0-0")
	res, err := f.app.Test(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if body, _ := io.ReadAll(res.Body); res.StatusCode != http.StatusPartialContent || string(body) != "#" {
		t.Errorf("%d %q", res.StatusCode, body)
	}
}
