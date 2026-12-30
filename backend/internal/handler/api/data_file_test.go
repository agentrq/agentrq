// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/adaptor"
	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/internal/controller/crud"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/service/signedin"
)

type dataFileCrud struct {
	crud.Controller
	saw   entity.DataFileRequest
	notes []addon.DataNote
	err   error
}

func (c *dataFileCrud) ExportDataFile(_ context.Context, rq entity.DataFileRequest, out entity.DataFileOut) (*entity.DataFileExported, error) {
	c.saw = rq
	at := time.Date(2026, 12, 30, 9, 0, 0, 0, time.UTC)
	if err := errors.Join(out.Begin(rq.Kind, 1, at), out.Add("people", "ada"), c.err); err != nil {
		return nil, err
	}
	_, err := out.End()
	return &entity.DataFileExported{ExportedAt: at, Notes: c.notes}, err
}

func dataFileServer(t *testing.T, c *dataFileCrud, i *imports) string {
	t.Helper()
	t.Cleanup(func() { entity.AccountImportMaxMB = entity.DefaultAccountImportMaxMB })
	entity.AccountImportMaxMB = 32
	app := fiber.New(fiber.Config{BodyLimit: 1 << 20})
	r := app.Group("/api/v1", func(c fiber.Ctx) error {
		signedin.Set(c, monoflake.ID(8).String(), monoflake.ID(7).String())
		return c.Next()
	})
	h := &handler{router: r, crud: c, imports: i, uploads: &Uploads{}, exports: newExportFiles()}
	h.registerDataFileRoutes()
	s := httptest.NewServer(h.uploads.Handler(adaptor.FiberApp(app)))
	t.Cleanup(s.Close)
	return s.URL + "/api/v1/data/team"
}

func TestExportDataFile(t *testing.T) {
	c := &dataFileCrud{notes: []addon.DataNote{{Text: "Zoë", Link: "/t", LinkText: "T"}}}
	url := dataFileServer(t, c, nil)
	of := monoflake.ID(500).String()
	res, err := http.Get(url + "/export?of=" + of)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	file, _ := io.ReadAll(res.Body)
	if want := `{"kind":"team","version":1,"exportedAt":"2026-12-30T09:00:00Z","data":{"people":["ada"]}}`; res.StatusCode != http.StatusOK || gunzipped(t, file) != want {
		t.Errorf("answered %d %s", res.StatusCode, gunzipped(t, file))
	}
	if got := res.Header.Get("Content-Disposition"); !strings.Contains(got, "agentrq-team-2026-12-30.json.gz") || res.Header.Get("Content-Type") != "application/gzip" {
		t.Errorf("sent as %q", got)
	}
	if got := res.Header.Get(_exportNotesHeader); got != `[{"text":"Zo\u00eb","link":"/t","linkText":"T"}]` {
		t.Errorf("noted %s", got)
	}
	if c.saw != (entity.DataFileRequest{Kind: "team", Of: 500, UserID: 7, PersonID: 8}) {
		t.Errorf("asked for %+v", c.saw)
	}

	c.err, c.notes = &addon.Refusal{Status: http.StatusForbidden, Message: "only its admins may"}, nil
	res, body := importCall(t, http.MethodGet, url+"/export", nil)
	if res.StatusCode != http.StatusForbidden || !strings.Contains(body, "only its admins may") || res.Header.Get("Content-Type") != fiber.MIMEApplicationJSON || c.saw.Of != 0 {
		t.Errorf("answered %d %s", res.StatusCode, body)
	}
}

// A file larger than any other body the API takes reaches the import, with what
// it is of.
func TestImportDataFile(t *testing.T) {
	i := &imports{job: entity.AccountImportJob{ID: 9, Status: entity.AccountImportQueued}}
	url := dataFileServer(t, nil, i)
	file := bytes.Repeat([]byte("0123456789abcdef"), 5<<20/16)
	res, body := importCall(t, http.MethodPost, url+"/import?confirm=true&approval=a&of="+monoflake.ID(500).String(), bytes.NewReader(file))
	if res.StatusCode != http.StatusAccepted || !bytes.Equal(i.file, file) || i.saw.Kind != "team" || i.saw.Of != 500 || i.saw.UserID != 7 || i.saw.PersonID != 8 || !i.saw.Confirm || i.saw.Approved != "a" {
		t.Errorf("answered %d %s for %+v", res.StatusCode, body, i.saw)
	}
	if res, _ := importCall(t, http.MethodGet, url+"/import", nil); res.StatusCode != http.StatusOK || i.last != (entity.DataFileRequest{Kind: "team", UserID: 7, PersonID: 8}) {
		t.Errorf("the last answered %d of %+v", res.StatusCode, i.last)
	}
}

func TestDataFileRoutes_OfWhatIsNoID(t *testing.T) {
	url := dataFileServer(t, nil, nil)
	for _, route := range []string{"GET /export", "GET /import", "POST /import"} {
		method, path, _ := strings.Cut(route, " ")
		if res, body := importCall(t, method, url+path+"?of=../x", nil); res.StatusCode != http.StatusBadRequest {
			t.Errorf("%s answered %d %s", route, res.StatusCode, body)
		}
	}
}

// The account's own file has routes of its own, which ask for more and count it.
func TestDataFileRoutes_NeverTheAccounts(t *testing.T) {
	url := strings.TrimSuffix(dataFileServer(t, nil, nil), "team") + "account"
	for _, route := range []string{"GET /export", "GET /import", "POST /import"} {
		method, path, _ := strings.Cut(route, " ")
		if res, body := importCall(t, method, url+path+"?of="+monoflake.ID(500).String(), nil); res.StatusCode != http.StatusBadRequest {
			t.Errorf("%s answered %d %s", route, res.StatusCode, body)
		}
	}
}

// Who may not take a file away may not bring one in.
func TestImportDataFile_AsksForTheExportToo(t *testing.T) {
	i := &imports{}
	asked := ""
	url := importServer(t, i, func(scope string) (bool, error) { asked = scope; return false, nil }).URL + "/api/v1/data/team/import"
	if res, body := importCall(t, http.MethodPost, url, strings.NewReader("gz")); res.StatusCode != http.StatusForbidden || asked != "data_file:export" || i.saw.Kind != "" {
		t.Errorf("answered %d %s, asked for %q", res.StatusCode, body, asked)
	}
}

func TestIsFileRoute(t *testing.T) {
	for path, want := range map[string]bool{
		"/api/v1/account/import": true, "/API/v1/account/import/": true, "/api/v1/data/team/import": true, "/api/v1/Data/team/Import/": true,
		"/api/v1/data/import": false, "/api/v1/data//import": false, "/api/v1/data/a/b/import": false, "/api/v1/data/team/export": false, "/api/v1/account": false,
	} {
		if got := isFileRoute(path, _importPath, "/import"); got != want {
			t.Errorf("%s: %v", path, got)
		}
	}
}

func gunzipped(t *testing.T, file []byte) string {
	t.Helper()
	zr, err := gzip.NewReader(bytes.NewReader(file))
	if err != nil {
		t.Fatalf("not gzip: %q", file)
	}
	b, _ := io.ReadAll(zr)
	return string(b)
}

func TestExportDataFile_SwitchedOffIs403(t *testing.T) {
	res, err := http.Get(dataFileServer(t, &dataFileCrud{err: entity.ErrExportOff}, nil) + "/export")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if body, _ := io.ReadAll(res.Body); res.StatusCode != http.StatusForbidden || !strings.Contains(string(body), "switched this export off") {
		t.Errorf("answered %d %s", res.StatusCode, body)
	}
}
