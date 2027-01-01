// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/gofiber/fiber/v3/middleware/adaptor"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/audit"
	"github.com/agentrq/agentrq/backend/internal/controller/crud"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/service/auth"
	"github.com/agentrq/agentrq/backend/internal/service/signedin"
)

type exportCrud struct {
	crud.Controller
	err      error
	saw      entity.ExportAccountDataRequest
	sections map[string]entity.AccountExportSection
	notes    []addon.DataNote
	// during is run with half of the file written.
	during func(context.Context)
}

func (e *exportCrud) ExportAccountData(ctx context.Context, req entity.ExportAccountDataRequest, write func(*entity.AccountExport) error) (*entity.AccountExported, error) {
	e.saw = req
	at := time.Date(2026, 11, 28, 18, 0, 0, 0, time.UTC)
	if err := write(&entity.AccountExport{Version: entity.AccountExportVersion, ExportedAt: at, Profile: entity.AccountExportProfile{Email: req.Email, Name: req.Name}}); err != nil {
		return nil, err
	}
	if e.during != nil {
		e.during(ctx)
	}
	// It may fail with half of the file written.
	if e.err != nil {
		return nil, e.err
	}
	if err := write(&entity.AccountExport{ExportedAt: at, Sections: e.sections}); err != nil {
		return nil, err
	}
	return &entity.AccountExported{ExportedAt: at, Notes: e.notes}, nil
}

func exportRequest(t *testing.T, c crud.Controller, locals map[string]any) *http.Response {
	t.Helper()
	app := fiber.New()
	app.Use(func(ctx fiber.Ctx) error {
		signedin.Set(ctx, "user-1", "user-1")
		for k, v := range locals {
			ctx.Locals(k, v)
		}
		return ctx.Next()
	})
	h := &handler{crud: c, router: app.Group(""), exports: newExportFiles()}
	h.registerAccountRoutes()
	res, err := app.Test(httptest.NewRequest(http.MethodGet, "/account/export", nil), fiber.TestConfig{Timeout: 30 * time.Second})
	if err != nil {
		t.Fatalf("GET /account/export: %v", err)
	}
	return res
}

func TestExportAccountData_DownloadsTheAccountsDataAsAFile(t *testing.T) {
	c := &exportCrud{}
	res := exportRequest(t, c, map[string]any{"user_email": "ada@example.com", "user_name": "Ada"})
	if res.StatusCode != http.StatusOK || res.Header.Get(fiber.HeaderContentType) != "application/gzip" || res.Header.Get(fiber.HeaderContentEncoding) != "" {
		t.Fatalf("answered %d %v, want 200 with a gzip file, not a gzip transfer", res.StatusCode, res.Header)
	}
	zr, err := gzip.NewReader(res.Body)
	if err != nil {
		t.Fatalf("the file is not gzip: %v", err)
	}
	body, _ := io.ReadAll(zr)
	if !strings.Contains(string(body), `"profile":{"id":"","email":"ada@example.com","name":"Ada"}`) {
		t.Fatalf("the file holds %s", body)
	}
	if got := res.Header.Get(fiber.HeaderContentDisposition); got != `attachment; filename="agentrq-export-2026-11-28.json.gz"` {
		t.Errorf("Content-Disposition %q", got)
	}
	if got := res.Header.Get(fiber.HeaderCacheControl); got != "no-store" {
		t.Errorf("Cache-Control %q, want no-store", got)
	}
	if c.saw != (entity.ExportAccountDataRequest{UserID: "user-1", PersonID: "user-1", Email: "ada@example.com", Name: "Ada"}) {
		t.Errorf("the controller was asked for %+v", c.saw)
	}
}

func TestExportAccountData_ASessionWithNoEmailOrNameStillExports(t *testing.T) {
	c := &exportCrud{}
	if res := exportRequest(t, c, nil); res.StatusCode != http.StatusOK {
		t.Fatalf("answered %d, want 200", res.StatusCode)
	}
	if c.saw != (entity.ExportAccountDataRequest{UserID: "user-1", PersonID: "user-1"}) {
		t.Errorf("the controller was asked for %+v", c.saw)
	}
}

func TestExportAccountData_AFailedReadIsNoFile(t *testing.T) {
	res := exportRequest(t, &exportCrud{err: errors.New("database unavailable")}, nil)
	if res.StatusCode != http.StatusInternalServerError || res.Header.Get(fiber.HeaderContentType) != "application/json" {
		t.Fatalf("answered %d, want 500", res.StatusCode)
	}
	if got := res.Header.Get(fiber.HeaderContentDisposition); got != "" {
		t.Errorf("a failure was offered as a download: %q", got)
	}
}

func TestExportAccountData_PastTheCapIs429WithWhenToRetry(t *testing.T) {
	retry := time.Date(2026, 12, 30, 9, 30, 0, 0, time.UTC)
	res := exportRequest(t, &exportCrud{err: &entity.AccountExportThrottled{Limit: 2, RetryAt: retry}}, nil)
	body, _ := io.ReadAll(res.Body)
	if res.StatusCode != http.StatusTooManyRequests || !strings.Contains(string(body), `"message":"Your data can be exported 2 times a day"`) ||
		!strings.Contains(string(body), `"retryAt":"2026-12-30T09:30:00Z"`) {
		t.Fatalf("answered %d %s, want 429 with the cap and when", res.StatusCode, body)
	}
	// With one, the web app stops all its calls until then.
	if got := res.Header.Get(fiber.HeaderRetryAfter); got != "" {
		t.Errorf("Retry-After %q, want none", got)
	}
	if got := res.Header.Get(fiber.HeaderContentDisposition); got != "" {
		t.Errorf("a refusal was offered as a download: %q", got)
	}
}

// The export is of the account the session is on, which the middleware asks the
// add-on about every time: one they may not work on is refused.
func TestExportAccountData_IsOfTheAccountWorkedOn(t *testing.T) {
	person, theirs, gone := monoflake.ID(5).String(), monoflake.ID(9).String(), monoflake.ID(11).String()
	for name, tc := range map[string]struct {
		account string
		none    bool
		status  int
		asked   entity.ExportAccountDataRequest
		says    string
	}{
		"their own": {account: person, status: 200, asked: entity.ExportAccountDataRequest{UserID: person, PersonID: person}},
		"one they work on": {account: theirs, status: 200,
			asked: entity.ExportAccountDataRequest{UserID: theirs, PersonID: person, OrganizationName: "Engine Works"}, says: "Engine Works"},
		"a stranger's":             {account: monoflake.ID(10).String(), status: 403},
		"one they were taken from": {account: gone, status: 403},
		"with no account left":     {account: person, none: true, status: 200, asked: entity.ExportAccountDataRequest{UserID: person, PersonID: person}},
	} {
		t.Run(name, func(t *testing.T) {
			tokens := auth.NewTokenService(auth.TokenConfig{APISecret: "api", MCPSecret: "mcp"})
			c := &exportCrud{}
			h := &handler{crud: c, exports: newExportFiles(), tokenSvc: tokens, addOnAuthn: &addon.Authn{NoAccount: &addon.NoAccount{}},
				authn: auth.NewAddOnAuthenticator(tokens, 0, func(context.Context, string) (auth.Identity, error) {
					who := auth.Identity{PersonID: person}
					if tc.account != person {
						who.OrganizationName = "Engine Works"
					}
					return who, nil
				}, func(_ context.Context, _, account string) (bool, error) { return account == theirs, nil },
					func(context.Context, string) (bool, error) { return tc.none, nil })}
			app := fiber.New()
			app.Use(h.authMiddleware())
			h.router = app.Group("")
			h.registerAccountRoutes()
			app.Get("/auth/user", h.getAuthenticatedUser()).Name(_routeNameAuthUser)
			token, err := tokens.CreateToken(person, tc.account, "ada@example.com", "Ada", "")
			if err != nil {
				t.Fatal(err)
			}
			get := func(path string) *http.Response {
				req := httptest.NewRequest(http.MethodGet, path, nil)
				req.AddCookie(&http.Cookie{Name: "at", Value: token})
				req.Header.Set(auth.PageAccountHeader, tc.account)
				res, err := app.Test(req, fiber.TestConfig{Timeout: 30 * time.Second})
				if err != nil {
					t.Fatal(err)
				}
				return res
			}
			res := get("/account/export")
			if res.StatusCode != tc.status {
				t.Fatalf("answered %d, want %d", res.StatusCode, tc.status)
			}
			if tc.asked.UserID != "" {
				tc.asked.Email, tc.asked.Name = "ada@example.com", "Ada"
			}
			if c.saw != tc.asked {
				t.Errorf("the controller was asked for %+v, want %+v", c.saw, tc.asked)
			}
			if tc.status != 200 {
				return
			}
			var user struct {
				OrganizationName string `json:"organizationName"`
			}
			if err := json.NewDecoder(get("/auth/user").Body).Decode(&user); err != nil || user.OrganizationName != tc.says {
				t.Errorf("the page is told %q, want %q: %v", user.OrganizationName, tc.says, err)
			}
		})
	}
}

// What an import would not take of the file is said beside it; an ordinary one
// says nothing.
func TestExportAccountData_SaysWhatAnImportWouldNotTake(t *testing.T) {
	sections := map[string]entity.AccountExportSection{"teams": {Version: 1, Data: []byte("{}")}}
	if got := exportRequest(t, &exportCrud{sections: sections}, nil).Header.Values(_exportNotesHeader); len(got) != 0 {
		t.Errorf("an ordinary file says %q", got)
	}
	sections["projects"] = entity.AccountExportSection{Version: 1, Data: []byte(`"` + strings.Repeat("a", entity.AccountImportMaxSectionBytes) + `"`)}
	res := exportRequest(t, &exportCrud{sections: sections}, nil)
	var notes []struct{ Text string }
	if err := json.Unmarshal([]byte(res.Header.Get(_exportNotesHeader)), &notes); err != nil || len(notes) != 1 || !strings.Contains(notes[0].Text, "leave out the projects") {
		t.Errorf("answered %d with %+v, %v", res.StatusCode, notes, err)
	}
}

// Files wait in memory for who takes them slowly, so there are only so many: a
// place is free again once its file was sent, or failed, and who waits too
// long is told to come again, with nothing asked of the controller.
func TestExportAccountData_HoldsSoManyFiles(t *testing.T) {
	before := _exportWait
	_exportWait = time.Millisecond
	t.Cleanup(func() { _exportWait = before })
	files := newExportFiles()
	app := fiber.New()
	c := &exportCrud{}
	h := &handler{crud: c, router: app.Group(""), exports: files}
	h.registerAccountRoutes()
	get := func() *http.Response {
		res, err := app.Test(httptest.NewRequest(http.MethodGet, "/account/export", nil), fiber.TestConfig{Timeout: 30 * time.Second})
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	for i := range 2 * _exportsHeld {
		c.err = nil
		if i%2 == 1 {
			c.err = errors.New("away")
		}
		if res := get(); (res.StatusCode == http.StatusOK) != (c.err == nil) {
			t.Fatalf("export %d answered %d", i, res.StatusCode)
		}
	}
	for i := range _exportsHeld {
		file, err := files.hold(context.Background(), fmt.Sprint(i))
		if err != nil {
			t.Fatal(err)
		}
		defer file.Close()
	}
	if _, err := files.hold(context.Background(), "0"); !errors.Is(err, entity.ErrAccountExportRunning) {
		t.Errorf("a second of one account: %v", err)
	}
	c.saw = entity.ExportAccountDataRequest{UserID: "nobody"}
	res := get()
	body, _ := io.ReadAll(res.Body)
	if res.StatusCode != http.StatusConflict || !strings.Contains(string(body), "try again in a minute") || c.saw.UserID != "nobody" {
		t.Errorf("answered %d %s, and asked for %+v", res.StatusCode, body, c.saw)
	}
	// It left no claim on the account.
	if _, has := files.of.Load(""); has {
		t.Error("an account that found no room has an export under way")
	}
}

// exportServer is the export route on a real server, as the app serves it.
func exportServer(t *testing.T, c crud.Controller) (string, *exportFiles) {
	t.Helper()
	app := fiber.New()
	h := &handler{crud: c, router: app.Group("/api/v1"), exports: newExportFiles(), uploads: &Uploads{}}
	h.registerAccountRoutes()
	s := httptest.NewServer(h.uploads.Handler(adaptor.FiberApp(app)))
	t.Cleanup(s.Close)
	return s.URL + "/api/v1/account/export", h.exports
}

// free waits until no export holds a place.
func (f *exportFiles) free(t *testing.T) {
	t.Helper()
	for range _exportsHeld {
		leave, ok := f.room.Take(context.Background(), 5*time.Second)
		if !ok {
			t.Fatal("an export kept its place")
		}
		defer leave()
	}
}

// Who leaves while it is written, and one that takes too long, give their
// place and turn up.
func TestExportAccountData_EndsWithWhoAskedForIt(t *testing.T) {
	before := _exportMost
	t.Cleanup(func() { _exportMost = before })
	for name, leaves := range map[string]bool{"who left": true, "too long": false} {
		t.Run(name, func(t *testing.T) {
			_exportMost = time.Minute
			if !leaves {
				_exportMost = 20 * time.Millisecond
			}
			ctx, leave := context.WithCancel(context.Background())
			defer leave()
			c := &exportCrud{err: errors.New("cut short")}
			ended := make(chan struct{})
			c.during = func(ctx context.Context) {
				if leaves {
					leave()
				}
				<-ctx.Done()
				close(ended)
			}
			url, files := exportServer(t, c)
			rq, _ := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
			if res, err := http.DefaultClient.Do(rq); err == nil {
				res.Body.Close()
			}
			select {
			case <-ended:
			case <-time.After(5 * time.Second):
				t.Fatal("it goes on")
			}
			files.free(t)
		})
	}
}

// A download that stops being read gives its place up, and one that is read
// comes whole, with the connection good for the next.
func TestExportAccountData_AStalledDownloadIsCut(t *testing.T) {
	before := _uploadGrace
	t.Cleanup(func() { _uploadGrace = before }) // once the server is closed
	_uploadGrace = 500 * time.Millisecond
	random := make([]byte, 24<<20)
	_, _ = rand.Read(random)
	c := &exportCrud{sections: map[string]entity.AccountExportSection{"teams": {Data: []byte(`"` + hex.EncodeToString(random) + `"`)}}}
	url, files := exportServer(t, c)
	for range 2 {
		res, err := http.Get(url)
		if err != nil {
			t.Fatal(err)
		}
		n, err := io.Copy(io.Discard, res.Body)
		if res.Body.Close(); err != nil || n != res.ContentLength || n < 24<<20 {
			t.Fatalf("read %d of %d bytes, %v", n, res.ContentLength, err)
		}
	}
	res, err := http.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	files.free(t)
}

func TestExportFile_IsReadAsItWasWritten(t *testing.T) {
	left := 0
	begun, ended := 0, []error{}
	f := &exportFile{sum: sha256.New(), leave: func() { left++ }, begun: func() { begun++ }, ended: func(failed error) { ended = append(ended, failed) }}
	var want bytes.Buffer
	for i := range 40 {
		p := bytes.Repeat([]byte{byte(i)}, i*2_000)
		want.Write(p)
		if n, err := f.Write(p); n != len(p) || err != nil {
			t.Fatalf("wrote %d, %v", n, err)
		}
	}
	if f.size != want.Len() || len(f.pieces) != want.Len()/_exportPiece+1 {
		t.Errorf("holds %d bytes in %d pieces, want %d", f.size, len(f.pieces), want.Len())
	}
	got, err := io.ReadAll(f)
	if err != nil || !bytes.Equal(got, want.Bytes()) || len(f.pieces) != 0 {
		t.Errorf("read %d bytes, %v, and %d pieces are left", len(got), err, len(f.pieces))
	}
	if f.Close(); left != 1 {
		t.Error("its place was not given up")
	}
	if f.Close(); begun != 1 || !slices.Equal(ended, []error{nil}) {
		t.Errorf("began %d times, and ended as %v", begun, ended)
	}
}

// brokenBy is an account whose export writes some of its file, then does what
// it says.
type brokenBy struct {
	exportCrud
	then func(ctx context.Context) error
}

func (b *brokenBy) ExportAccountData(ctx context.Context, _ entity.ExportAccountDataRequest, write func(*entity.AccountExport) error) (*entity.AccountExported, error) {
	if b.then == nil {
		return nil, entity.ErrAccountExportBusy
	}
	if err := write(&entity.AccountExport{Profile: entity.AccountExportProfile{Email: "ada@example.com"}}); err != nil {
		return nil, err
	}
	return &entity.AccountExported{}, b.then(ctx)
}

// An export has a line when it starts and one when it ends, taken whole or not,
// and one that never began has none.
func TestExportsAreAudited(t *testing.T) {
	end := func(trail *auditTrail) (map[string]any, int) {
		for range 200 {
			if lines := trail.lines(); len(lines) > 1 {
				return lines[1], len(lines)
			}
			time.Sleep(10 * time.Millisecond)
		}
		return nil, len(trail.lines())
	}
	for name, tc := range map[string]struct {
		then            func(ctx context.Context) error
		lines           int
		outcome, reason string
	}{
		"taken":   {func(context.Context) error { return nil }, 2, "success", ""},
		"failed":  {func(context.Context) error { return errors.New("ada@example.com") }, 2, "failure", "failed"},
		"left":    {func(context.Context) error { return context.Canceled }, 2, "failure", "broken_off"},
		"refused": {nil, 0, "", ""},
	} {
		t.Run(name, func(t *testing.T) {
			trail := captureAudit(t)
			url, files := exportServer(t, &brokenBy{then: tc.then})
			res, err := http.Get(url)
			if err != nil {
				t.Fatal(err)
			}
			raw, _ := io.ReadAll(res.Body)
			res.Body.Close()
			files.free(t)
			if tc.lines == 0 {
				if lines := trail.lines(); len(lines) != 0 {
					t.Errorf("audited as %v", lines)
				}
				return
			}
			last, n := end(trail)
			if first := trail.lines()[0]; n != tc.lines || first["action"] != "account.export.start" || last["action"] != "account.export" || last["outcome"] != tc.outcome {
				t.Fatalf("audited as %v", trail.lines())
			}
			if reason, _ := last["reason"].(string); reason != tc.reason || strings.Contains(fmt.Sprint(trail.lines()), "ada") {
				t.Errorf("audited as %v", trail.lines())
			}
			if tc.outcome == "success" && (last["sha256"] != fmt.Sprintf("%x", sha256.Sum256(raw)) || last["size"] != float64(len(raw))) {
				t.Errorf("a file of %d bytes is audited as %v", len(raw), last)
			}
		})
	}
}

// One not read to its end was broken off, and so is one whose writing panics.
func TestAnExportNotTakenWhole(t *testing.T) {
	trail := captureAudit(t)
	file, err := newExportFiles().hold(context.Background(), "a")
	if err != nil {
		t.Fatal(err)
	}
	exportAudit{start: audit.AccountDataFileExportStart, end: audit.AccountDataFileExport, kind: "team", of: 500}.trail(context.Background(), file)
	_, _ = file.Write([]byte("half of it"))
	_, _ = file.Read(make([]byte, 4))
	file.Close()
	lines := trail.lines()
	if len(lines) != 2 || lines[0]["action"] != "account.data_file.export.start" || lines[1]["reason"] != "broken_off" || lines[1]["kind"] != "team" || lines[1]["of"] != monoflake.ID(500).String() {
		t.Errorf("audited as %v", lines)
	}
}
