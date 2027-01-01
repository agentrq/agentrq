// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"bytes"
	"context"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/adaptor"
	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/internal/controller/accountimport"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/service/auth"
	"github.com/agentrq/agentrq/backend/internal/service/authz"
	"github.com/agentrq/agentrq/backend/internal/service/signedin"
)

// imports stands in for the controller, reading the file as it does.
type imports struct {
	saw  entity.AccountImportUpload
	file []byte
	read error
	job  entity.AccountImportJob
	err  error
	last entity.DataFileRequest
	at   int
	text string
	// stopped are the account and person StopFiles was called with.
	stopped []int64
}

func (i *imports) Upload(_ context.Context, u entity.AccountImportUpload) (entity.AccountImportJob, error) {
	i.saw = u
	if i.err == nil {
		i.file, i.read = io.ReadAll(u.File)
	}
	return i.job, i.err
}

func (i *imports) Last(_ context.Context, req entity.DataFileRequest) (entity.AccountImportJob, error) {
	i.last = req
	return i.job, i.err
}

func (i *imports) Text(_ context.Context, u entity.AccountImportUpload, at int) (string, error) {
	i.saw, i.at = u, at
	return i.text, i.err
}

func (i *imports) StopFiles(_ context.Context, userID, personID int64) (entity.AccountImportJob, error) {
	i.stopped = []int64{userID, personID}
	return i.job, i.err
}

func (*imports) Run(context.Context) {}

// importServer is the account routes on a real server, for person 8 on
// account 7, with uploads held back; check is an add-on's, nil without one. It
// takes imports of 32 MB, more than Fiber takes of any body.
func importServer(t *testing.T, i *imports, check func(scope string) (bool, error)) *httptest.Server {
	t.Helper()
	t.Cleanup(func() { entity.AccountImportMaxMB = entity.DefaultAccountImportMaxMB })
	entity.AccountImportMaxMB = 32
	app := fiber.New(fiber.Config{BodyLimit: 4 << 20})
	r := app.Group("/api/v1")
	r.Use(func(c fiber.Ctx) error {
		if c.Get("Authorization") == "" {
			return c.SendStatus(http.StatusUnauthorized)
		}
		signedin.Set(c, monoflake.ID(8).String(), monoflake.ID(7).String())
		return c.Next()
	})
	h := &handler{router: r, imports: i, uploads: &Uploads{}}
	if check != nil {
		h.authz = authz.New(&addon.Authz{Check: func(_ context.Context, rq addon.AuthzRequest) (bool, error) { return check(rq.Scope) }}, time.Hour)
		r.Use(func(c fiber.Ctx) error {
			c.Locals(_localIdentity, auth.Identity{PersonID: monoflake.ID(8).String()})
			return c.Next()
		})
	}
	h.registerAccountRoutes()
	h.registerDataFileRoutes()
	s := httptest.NewServer(h.uploads.Handler(adaptor.FiberApp(app)))
	t.Cleanup(s.Close)
	t.Cleanup(func() {
		h.uploads.held.Range(func(any, any) bool { t.Error("an upload is still held"); return false })
	})
	return s
}

func importCall(t *testing.T, method, url string, body io.Reader, headers ...string) (*http.Response, string) {
	t.Helper()
	rq, err := http.NewRequest(method, url, body)
	if err != nil {
		t.Fatal(err)
	}
	rq.Header.Set("Authorization", "me")
	for i := 0; i < len(headers); i += 2 {
		rq.Header.Set(headers[i], headers[i+1])
	}
	res, err := http.DefaultClient.Do(rq)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	b, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	return res, string(b)
}

func TestImportAccountData(t *testing.T) {
	at := time.Date(2026, 12, 29, 10, 0, 0, 0, time.UTC)
	i := &imports{job: entity.AccountImportJob{AccountImportResult: entity.AccountImportResult{Imported: entity.AccountImported{Tasks: 2, Skipped: []string{"x"}, Approval: "a+b"}}}}
	url := importServer(t, i, nil).URL + "/api/v1/account/import"

	// Larger than any other body the API takes, and not Fiber's to read.
	file := bytes.Repeat([]byte("0123456789abcdef"), 5<<20/16)
	res, body := importCall(t, http.MethodPost, url, bytes.NewReader(file))
	want := `{"import":{"status":"checked","counts":{"workspaces":0,"tasks":2,"messages":0,"memories":0,"presets":0,"panoDocs":0,"settings":0,"events":0,"triggers":0,"workflows":0,"skills":0,"activeTriggers":[],"activeSteps":[],"addOns":[],"schedules":[],"activeTriggerTexts":[],"activeStepTexts":[],"scheduleTexts":[],"scheduleTimes":[],"completedTasks":[],"completedTaskTexts":[],"completedWorkspaces":[],"shown":[],"agentTexts":[],"files":{"fetch":0,"from":[],"left":[]},"unchanged":0,"skipped":["x"]},"files":null,"reasons":[],"notes":[],"addOnNotes":[],"approval":"a+b"},"maxBytes":33554432}`
	if res.StatusCode != http.StatusOK || body != want || res.Header.Get("Content-Type") != fiber.MIMEApplicationJSON {
		t.Errorf("answered %d %s", res.StatusCode, body)
	}
	if i.saw.UserID != 7 || i.saw.PersonID != 8 || i.saw.Confirm || i.saw.Size != int64(len(file)) || !bytes.Equal(i.file, file) || i.read != nil {
		t.Errorf("uploaded for %d by %d, confirmed %v: %d of %d bytes, %v", i.saw.UserID, i.saw.PersonID, i.saw.Confirm, len(i.file), i.saw.Size, i.read)
	}

	i.job = entity.AccountImportJob{ID: 9, Status: entity.AccountImportQueued, CreatedAt: at}
	// Of no said length, and with a name for another's upload.
	res, body = importCall(t, http.MethodPost, url+"/?confirm=true&approval=a%2Bb", io.MultiReader(strings.NewReader("gz")), _uploadHeader, "guess")
	want = `{"import":{"id":"00000000009","status":"queued","createdAt":"2026-12-29T10:00:00Z","counts":null,"files":null,"reasons":[],"notes":[],"addOnNotes":[],"approval":""},"maxBytes":33554432}`
	if res.StatusCode != http.StatusAccepted || body != want || !i.saw.Confirm || i.saw.Approved != "a+b" || i.saw.Size != -1 || string(i.file) != "gz" {
		t.Errorf("answered %d %s, confirmed %v, read %q of %d", res.StatusCode, body, i.saw.Confirm, i.file, i.saw.Size)
	}
}

// One text of a checked file, which is sent again for it.
func TestImportAccountData_OneText(t *testing.T) {
	i := &imports{text: "# <all>"}
	url := importServer(t, i, nil).URL + "/api/v1/account/import?approval=a%2Bb&text="
	for q, at := range map[string]int{"3": 3, "0": 0, "x": -1} {
		res, body := importCall(t, http.MethodPost, url+q, strings.NewReader("gz"))
		if res.StatusCode != http.StatusOK || body != `{"text":"# \u003call\u003e"}` || i.at != at || i.saw.Approved != "a+b" || i.saw.UserID != 7 || i.saw.PersonID != 8 {
			t.Errorf("text %s: answered %d %s, asked for %d of %+v", q, res.StatusCode, body, i.at, i.saw)
		}
	}
	i.err = entity.ErrNotFound
	if res, body := importCall(t, http.MethodPost, url+"9", strings.NewReader("gz")); res.StatusCode != http.StatusNotFound {
		t.Errorf("answered %d %s", res.StatusCode, body)
	}
}

func TestImportAccountData_Refused(t *testing.T) {
	i := &imports{}
	url := importServer(t, i, nil).URL + "/api/v1/account/import"
	for name, tc := range map[string]struct {
		err    error
		status int
		body   string
	}{
		"busy":    {&entity.AccountImportError{Status: http.StatusConflict, Message: "running"}, http.StatusConflict, `{"error":{"message":"running","code":409}}`},
		"a cap":   {&entity.AccountImportError{Status: http.StatusTooManyRequests, Message: "often", RetryAt: time.Date(2026, 12, 29, 10, 0, 0, 0, time.UTC)}, http.StatusTooManyRequests, `{"error":{"message":"often","code":429,"retryAt":"2026-12-29T10:00:00Z"}}`},
		"a rule":  {&entity.AccountImportRefused{Problems: []string{"a", "b"}}, http.StatusUnprocessableEntity, `{"error":{"message":"This file cannot be imported: a (and 1 more)","code":422,"reasons":["a","b"]}}`},
		"a fault": {errors.New("disk"), http.StatusInternalServerError, `{"error":{"message":"internal server error","code":500}}`},
	} {
		i.err = tc.err
		// Its answer is read though the file was not, by a client that sends all
		// of it first.
		res, body := importCall(t, http.MethodPost, url, bytes.NewReader(make([]byte, 8<<20)))
		if res.StatusCode != tc.status || body != tc.body {
			t.Errorf("%s: answered %d %s", name, res.StatusCode, body)
		}
		// The web app would stop every call of its own until then.
		if after := res.Header.Get("Retry-After"); after != "" {
			t.Errorf("%s: Retry-After: %s", name, after)
		}
	}
	// Nobody signed in, nothing is read, and the browser hears why.
	i.saw = entity.AccountImportUpload{}
	rq, _ := http.NewRequest(http.MethodPost, url, bytes.NewReader(make([]byte, 8<<20)))
	res, err := http.DefaultClient.Do(rq)
	if err != nil || res.StatusCode != http.StatusUnauthorized || i.saw.File != nil {
		t.Errorf("signed out: %v, %v", res, err)
	}
	if err == nil {
		res.Body.Close()
	}
}

// Whoever may not export the account's data may not import any, and a check
// that fails is no yes.
func TestImportAccountData_AsksAboutTheExportToo(t *testing.T) {
	for name, tc := range map[string]struct {
		ok     bool
		err    error
		status int
	}{
		"may":         {true, nil, http.StatusOK},
		"may not":     {false, nil, http.StatusForbidden},
		"no answer":   {false, errors.New("off"), http.StatusServiceUnavailable},
		"no database": {false, driver.ErrBadConn, http.StatusServiceUnavailable},
	} {
		i := &imports{}
		var asked []string
		url := importServer(t, i, func(scope string) (bool, error) { asked = append(asked, scope); return tc.ok, tc.err }).URL + "/api/v1/account/import"
		res, body := importCall(t, http.MethodPost, url, strings.NewReader("gz"))
		if res.StatusCode != tc.status || len(asked) != 1 || asked[0] != "account:export" || (i.saw.File != nil) != tc.ok {
			t.Errorf("%s: answered %d %s, asked about %v", name, res.StatusCode, body, asked)
		}
	}
}

func TestGetAccountImport(t *testing.T) {
	at := time.Date(2026, 12, 29, 10, 0, 0, 0, time.UTC)
	i := &imports{job: entity.AccountImportJob{ID: 9, Status: entity.AccountImportFailed, CreatedAt: at, FinishedAt: &at, AccountImportResult: entity.AccountImportResult{Reasons: []string{"no"}}}}
	url := importServer(t, i, nil).URL + "/api/v1/account/import"
	if res, body := importCall(t, http.MethodGet, url, nil); res.StatusCode != http.StatusOK || i.last != (entity.DataFileRequest{Kind: "account", UserID: 7, PersonID: 8}) ||
		body != `{"import":{"id":"00000000009","status":"failed","createdAt":"2026-12-29T10:00:00Z","finishedAt":"2026-12-29T10:00:00Z","counts":null,"files":null,"reasons":["no"],"notes":[],"addOnNotes":[],"approval":""},"maxBytes":33554432}` {
		t.Errorf("answered %d %s of %+v", res.StatusCode, body, i.last)
	}
	i.job.FilesNow = entity.AccountImportFilesNow{Waiting: 3}
	if _, body := importCall(t, http.MethodGet, url, nil); !strings.Contains(body, `"counts":null,"files":{"waiting":3,"in":0,"missing":[]}`) {
		t.Errorf("with an earlier one's files under way: %s", body)
	}
	i.err = entity.ErrNotFound
	if res, body := importCall(t, http.MethodGet, url, nil); res.StatusCode != http.StatusOK || body != `{"import":null,"maxBytes":33554432}` {
		t.Errorf("without one: %d %s", res.StatusCode, body)
	}
	i.err = errors.New("disk")
	if res, _ := importCall(t, http.MethodGet, url, nil); res.StatusCode != http.StatusInternalServerError {
		t.Errorf("with the database away: %d", res.StatusCode)
	}
}

func TestStopAccountImportFiles(t *testing.T) {
	i := &imports{job: entity.AccountImportJob{ID: 9, Status: entity.AccountImportDone, FilesNow: entity.AccountImportFilesNow{In: 1, Failed: []entity.AccountImportFilesFailed{{Host: "h", Reason: "stopped", Why: "you stopped it", Files: 1, Names: []string{"a.png"}}}}}}
	url := importServer(t, i, nil).URL + "/api/v1/account/import/files/stop"
	res, body := importCall(t, http.MethodPost, url, nil)
	if want := `"files":{"waiting":0,"in":1,"missing":[{"host":"h","why":"you stopped it","files":1,"names":["a.png"]}]}`; res.StatusCode != http.StatusOK || !slices.Equal(i.stopped, []int64{7, 8}) || !strings.Contains(body, want) {
		t.Errorf("answered %d %s for %v", res.StatusCode, body, i.stopped)
	}
	i.err = entity.ErrNotFound
	if res, body := importCall(t, http.MethodPost, url, nil); res.StatusCode != http.StatusOK || !strings.HasPrefix(body, `{"import":null`) {
		t.Errorf("without an import: %d %s", res.StatusCode, body)
	}
}

// One that says it is too large is not read at all, and one that grows too
// large is read no further.
func TestUploadsReadNoMoreThanAnImportTakes(t *testing.T) {
	u := &Uploads{}
	for name, size := range map[string]int64{"says so": int64(entity.AccountImportMaxUpload()) + 1, "grows": -1} {
		body := &counted{}
		rq := httptest.NewRequest(http.MethodPost, _importPath, body)
		rq.ContentLength = size
		u.Handler(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
			if r.ContentLength != 0 || r.Header.Get("Content-Length") != "" || r.Body != http.NoBody {
				t.Errorf("%s: Fiber is given a body of %d", name, r.ContentLength)
			}
		})).ServeHTTP(httptest.NewRecorder(), rq)
		if name == "says so" && body.n != 0 || body.n > int64(entity.AccountImportMaxUpload())+(1<<20) {
			t.Errorf("%s: %d bytes read", name, body.n)
		}
	}
}

// A body that keeps coming is read for up to uploadWait; one that stalls gives
// its place up after _uploadGrace.
func TestAnUploadThatStallsIsCut(t *testing.T) {
	var until []time.Time
	s := &steady{body: &counted{}, rate: _uploadRate, most: uploadWait(), deadline: func(at time.Time) error { until = append(until, at); return nil }}
	read := func(n int) time.Duration {
		if _, err := s.Read(make([]byte, n)); err != nil {
			t.Fatal(err)
		}
		return until[len(until)-1].Sub(s.start)
	}
	if d := read(10 * _uploadRate); d != _uploadGrace {
		t.Errorf("the first read may take %v", d)
	}
	if d := read(1 << 30); d != _uploadGrace+10*time.Second {
		t.Errorf("after ten seconds' worth: %v", d)
	}
	if d := read(1); d != uploadWait() {
		t.Errorf("after a lot: %v, want no more than %v", d, uploadWait())
	}
}

type counted struct{ n int64 }

func (c *counted) Read(p []byte) (int, error) { c.n += int64(len(p)); return len(p), nil }

// Without the holder in front, as in a test of the handlers, the body is
// Fiber's.
func TestUploadsWithoutTheirHolder(t *testing.T) {
	i := &imports{}
	app := fiber.New()
	h := &handler{router: app, imports: i}
	app.Post("/", h.importAccountData())
	res, err := app.Test(httptest.NewRequest(http.MethodPost, "/", strings.NewReader("gz")))
	if err != nil || res.StatusCode != http.StatusOK || string(i.file) != "gz" || i.saw.Size != 2 {
		t.Errorf("answered %v, %v, read %q", res, err, i.file)
	}
	var out map[string]any
	if json.NewDecoder(res.Body).Decode(&out) != nil || out["import"] == nil {
		t.Errorf("answered %v", out)
	}
}

// A server that takes larger files waits longer for them, to the end.
func TestALargerUploadHasLonger(t *testing.T) {
	if uploadWait() != 5*time.Minute {
		t.Errorf("an upload has %v", uploadWait())
	}
	t.Cleanup(func() { entity.AccountImportMaxMB = entity.DefaultAccountImportMaxMB })
	entity.AccountImportMaxMB = 256
	if uploadWait() != 40*time.Minute || importWait() < uploadWait()+accountimport.StoreWithin()+time.Minute {
		t.Errorf("one of 256 MB has %v, its request %v", uploadWait(), importWait())
	}
	entity.AccountImportMaxMB = 1
	if uploadWait() != 5*time.Minute {
		t.Errorf("one of 1 MB has %v", uploadWait())
	}
}
