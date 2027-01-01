// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package accountimport

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/iotest"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/addon/addontest"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	mapper "github.com/agentrq/agentrq/backend/internal/mapper/api"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/agentrq/agentrq/backend/internal/service/storage"
)

const (
	account = int64(7)
	person  = int64(8)
	boom    = err("the database is down")
)

type conn struct{ db *gorm.DB }

func (c conn) Conn(context.Context) *gorm.DB { return c.db }
func (c conn) Close(context.Context)         {}

// store is the real repository, but for the calls a test has fail, or do
// something first.
type store struct {
	base.Repository
	fail map[string]error
	// creating runs before a job is stored.
	creating func()
	beats    atomic.Int64
}

func (s *store) HasAccountImportJob(ctx context.Context, of base.FileOf) (bool, error) {
	if err := s.fail["active"]; err != nil {
		return false, err
	}
	return s.Repository.HasAccountImportJob(ctx, of)
}

func (s *store) AccountImportJobTimes(ctx context.Context, of base.FileOf, since time.Time) ([]time.Time, error) {
	if err := s.fail["times"]; err != nil {
		return nil, err
	}
	return s.Repository.AccountImportJobTimes(ctx, of, since)
}

func (s *store) CreateAccountImportJob(ctx context.Context, j model.AccountImportJob) (bool, error) {
	if err := s.fail["create"]; err != nil {
		return false, err
	}
	if s.creating != nil {
		s.creating()
	}
	return s.Repository.CreateAccountImportJob(ctx, j)
}

func (s *store) ClaimAccountImportJob(ctx context.Context, now, stale time.Time) (model.AccountImportJob, bool, error) {
	if err := s.fail["claim"]; err != nil {
		return model.AccountImportJob{}, false, err
	}
	return s.Repository.ClaimAccountImportJob(ctx, now, stale)
}

func (s *store) FinishAccountImportJob(ctx context.Context, id int64, attempts int, fileKey string, status int16, result string, now time.Time) (bool, error) {
	if err := s.fail["finish"]; err != nil {
		return false, err
	}
	return s.Repository.FinishAccountImportJob(ctx, id, attempts, fileKey, status, result, now)
}

func (s *store) RequeueAccountImportJob(ctx context.Context, id int64, attempts, spent int, now, _ time.Time) (bool, error) {
	// Due at once, so that a test need not wait; TestAnImportIsTriedAgainLater
	// is about when.
	return true, errors.Join(s.fail["requeue"], func() error {
		_, err := s.Repository.RequeueAccountImportJob(ctx, id, attempts, spent, now, now)
		return err
	}())
}

func (s *store) HeartbeatAccountImportJob(ctx context.Context, id int64, attempts int, now time.Time) error {
	s.beats.Add(1)
	return errors.Join(s.fail["beat"], s.Repository.HeartbeatAccountImportJob(ctx, id, attempts, now))
}

// importer stands in for the crud controller.
type importer struct {
	check, bring func(ctx context.Context, req entity.AccountImportRequest) (entity.AccountImported, error)
	// busy is how many files are worked on now, and most how many ever were.
	busy, most atomic.Int64
	// Those of an add-on's file: what was asked, and what it answers.
	asked          []entity.DataFileRequest
	files          []entity.DataFileImportRequest
	mayNot, failed error
	ended          []endedFile
	imported       entity.AccountImported
}

func (i *importer) run(ctx context.Context, req entity.AccountImportRequest, f func(context.Context, entity.AccountImportRequest) (entity.AccountImported, error)) (entity.AccountImported, error) {
	i.most.Store(max(i.most.Load(), i.busy.Add(1)))
	defer i.busy.Add(-1)
	if f == nil && req.File == nil {
		return entity.AccountImported{}, &entity.AccountImportRefused{Problems: []string{"it is no export"}}
	}
	if f == nil {
		return entity.AccountImported{Tasks: len(req.File.Tasks)}, nil
	}
	return f(ctx, req)
}

func (i *importer) CheckAccountImport(ctx context.Context, req entity.AccountImportRequest) (entity.AccountImported, error) {
	return i.run(ctx, req, i.check)
}

func (i *importer) ImportAccountData(ctx context.Context, req entity.AccountImportRequest) (entity.AccountImported, error) {
	return i.run(ctx, req, i.bring)
}

func (i *importer) MayImportDataFile(_ context.Context, req entity.DataFileRequest) error {
	i.asked = append(i.asked, req)
	return i.mayNot
}

func (i *importer) CheckDataFile(_ context.Context, req entity.DataFileImportRequest) (entity.AccountImported, error) {
	i.files = append(i.files, req)
	return i.imported, nil
}

func (i *importer) ImportDataFile(_ context.Context, req entity.DataFileImportRequest) (entity.AccountImported, error) {
	i.files = append(i.files, req)
	return i.imported, i.failed
}

func (i *importer) DataFileImported(_ context.Context, req entity.DataFileImportRequest, n entity.AccountImported, failed error) {
	i.ended = append(i.ended, endedFile{req, n, failed})
}

func (*importer) DataFileNames(kind string) (entity.DataFileNames, bool) {
	return entity.DataFileNames{Name: "a team's export", Where: "in the settings of a team", PerDay: 3}, kind == "team"
}

type endedFile struct {
	req entity.DataFileImportRequest
	n   entity.AccountImported
	err error
}

type sentEmail struct {
	to            int64
	subject, body string
}

// files is the store on disk, but for the calls a test has fail.
type files struct {
	storage.Service
	saveErr, loadErr, deleteErr error
	deleting                    func()
}

func (f *files) Save(key, data string) error {
	return errors.Join(f.saveErr, f.Service.Save(key, data))
}

func (f *files) LoadRaw(key string) ([]byte, error) {
	if f.loadErr != nil {
		return nil, f.loadErr
	}
	return f.Service.LoadRaw(key)
}

func (f *files) Delete(key string) error {
	if f.deleting != nil {
		f.deleting()
	}
	if f.deleteErr != nil {
		return f.deleteErr
	}
	return f.Service.Delete(key)
}

// stored are the files that are in the store, by key.
func (e *env) stored(t *testing.T) map[string][]byte {
	t.Helper()
	dir := filepath.Join(filepath.Dir(e.db.Dialector.(*sqlite.Dialector).DSN), "imports")
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	all := map[string][]byte{}
	for _, f := range entries {
		if all[f.Name()], err = os.ReadFile(filepath.Join(dir, f.Name())); err != nil {
			t.Fatal(err)
		}
	}
	return all
}

type env struct {
	*controller
	db       *gorm.DB
	store    *store
	files    *files
	importer *importer
	mu       sync.Mutex
	emails   []sentEmail
	events   []string
	mailErr  error
	// now is how far the files of an import are, and stopped whose they are no
	// longer fetched for.
	now      entity.AccountImportFilesNow
	stopped  []int64
	filesErr error
}

// itsFiles stands in for what fetches the files.
type itsFiles struct{ *env }

func (f itsFiles) Now(context.Context, int64, int64) (entity.AccountImportFilesNow, error) {
	return f.now, f.filesErr
}

func (f itsFiles) Stop(_ context.Context, userID int64) error {
	f.stopped = append(f.stopped, userID)
	return f.filesErr
}

func newEnv(t *testing.T) *env {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "import.db")+"?_pragma=synchronous(0)&_pragma=busy_timeout(5000)"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if c, err := db.DB(); err == nil {
			_ = c.Close()
		}
	})
	if err := errors.Join(db.AutoMigrate(&model.AccountImportJob{}, &model.DeletedFile{}, &model.AccountMove{}), addontest.Accounts{}.Migrate(db),
		addontest.Accounts{}.Create(db, addon.Account{ID: account, Email: "ada@example.com"})); err != nil {
		t.Fatal(err)
	}
	return newEnvOn(t, db)
}

func newEnvOn(t *testing.T, db *gorm.DB) *env {
	t.Helper()
	dir := filepath.Dir(db.Dialector.(*sqlite.Dialector).DSN)
	disk, err := storage.NewNested(filepath.Join(dir, "imports"))
	if err != nil {
		t.Fatal(err)
	}
	e := &env{db: db, files: &files{Service: disk}, store: &store{Repository: base.NewWithAccounts(conn{db}, func() addon.Accounts { return addontest.Accounts{} }), fail: map[string]error{}}, importer: &importer{}}
	var id atomic.Int64
	id.Store(time.Now().UnixNano())
	e.controller = New(Params{
		Repository: e.store, Store: e.files, Importer: e.importer, Read: mapper.FromAccountImportFileToEntity, ReadDataFile: mapper.FromDataFileToEntity,
		NextID: func() int64 { return id.Add(1) }, Files: itsFiles{e},
		Email: func(_ context.Context, to int64, subject, body string) error {
			e.mu.Lock()
			defer e.mu.Unlock()
			e.emails = append(e.emails, sentEmail{to, subject, body})
			return e.mailErr
		},
		Emit: func(_ context.Context, ev entity.CRUDEvent) {
			e.mu.Lock()
			defer e.mu.Unlock()
			if ev.Action != entity.ActionAccountImport || ev.UserID != account || ev.ResourceID != account || ev.WorkspaceID != 0 {
				panic("not an import's event")
			}
			e.events = append(e.events, ev.SubAction)
		},
	}).(*controller)
	return e
}

func gzipped(t testing.TB, r io.Reader) []byte {
	t.Helper()
	var b bytes.Buffer
	w, _ := gzip.NewWriterLevel(&b, gzip.BestSpeed)
	if _, err := io.Copy(w, r); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func export(t testing.TB) []byte {
	return gzipped(t, strings.NewReader(`{"version":1,"tasks":[{"title":"a"},{"title":"b"}]}`))
}

func upload(gz []byte, confirm bool) entity.AccountImportUpload {
	return entity.AccountImportUpload{Kind: addon.AccountFileKind, UserID: account, PersonID: person, File: bytes.NewReader(gz), Size: int64(len(gz)), Confirm: confirm}
}

// queued uploads and approves an export.
func (e *env) queued(t *testing.T) entity.AccountImportJob {
	t.Helper()
	j, err := e.Upload(context.Background(), upload(export(t), true))
	if err != nil || j.ID == 0 || j.Status != entity.AccountImportQueued || j.File.Key != "" || j.File.Secret != nil {
		t.Fatalf("queued %+v, %v", j, err)
	}
	return j
}

// toDelete is how many files the clean-up is to delete, now or later.
func (e *env) toDelete(t *testing.T) int64 {
	t.Helper()
	var n int64
	if err := e.db.Model(&model.DeletedFile{}).Count(&n).Error; err != nil {
		t.Fatal(err)
	}
	return n
}

func (e *env) last(t *testing.T) entity.AccountImportJob {
	t.Helper()
	j, err := e.Last(context.Background(), entity.DataFileRequest{Kind: addon.AccountFileKind, UserID: account})
	if err != nil {
		t.Fatal(err)
	}
	return j
}

func refusedAs(t *testing.T, err error, status int, message string) *entity.AccountImportError {
	t.Helper()
	var refused *entity.AccountImportError
	if !errors.As(err, &refused) || refused.Status != status || refused.Message != message {
		t.Fatalf("answered %v, want %d %q", err, status, message)
	}
	return refused
}

// Whoever approves an older server's file reads first what it does not have.
func TestACheckSaysWhatAnOlderFileLacks(t *testing.T) {
	e := newEnv(t)
	e.OneWriter = true
	for _, older := range []bool{false, true} {
		e.importer.check = func(context.Context, entity.AccountImportRequest) (entity.AccountImported, error) {
			return entity.AccountImported{Older: older, Unlinked: true}, nil
		}
		want := []string{noteUnlinked, noteOneWriter}
		if older {
			want = []string{noteOlder, noteOneWriter}
		}
		if checked, err := e.Upload(context.Background(), upload(export(t), false)); err != nil || !slices.Equal(checked.Notes, want) {
			t.Errorf("older %v: checked %+v, %v", older, checked, err)
		}
	}
}

// Whoever approves an import into a server on SQLite reads first that others
// wait for it.
func TestACheckSaysWhatAnImportCostsAServerWithOneWriter(t *testing.T) {
	e := newEnv(t)
	for _, one := range []bool{false, true} {
		e.OneWriter = one
		checked, err := e.Upload(context.Background(), upload(export(t), false))
		if err != nil || slices.Contains(checked.Notes, noteOneWriter) != one || len(checked.Notes) > 1 {
			t.Errorf("one writer %v: checked %+v, %v", one, checked, err)
		}
	}
}

func TestAnImportFromUploadToEmail(t *testing.T) {
	e := newEnv(t)
	if _, err := e.Last(context.Background(), entity.DataFileRequest{Kind: addon.AccountFileKind, UserID: account}); !errors.Is(err, entity.ErrNotFound) {
		t.Errorf("the last import of none: %v", err)
	}
	checked, err := e.Upload(context.Background(), upload(export(t), false))
	if err != nil || checked.Status != entity.AccountImportChecked || checked.ID != 0 || checked.Imported.Tasks != 2 {
		t.Fatalf("checked %+v, %v", checked, err)
	}
	if _, err := e.Last(context.Background(), entity.DataFileRequest{Kind: addon.AccountFileKind, UserID: account}); !errors.Is(err, entity.ErrNotFound) {
		t.Errorf("a check kept something: %v", err)
	}
	job := e.queued(t)
	e.importer.bring = func(_ context.Context, req entity.AccountImportRequest) (entity.AccountImported, error) {
		if req.UserID != account || req.PersonID != person || req.JobID != job.ID || len(req.File.Tasks) != 2 {
			t.Errorf("imported %+v", req)
		}
		return entity.AccountImported{Tasks: 2, HeldTasks: 6, Unchanged: 3, Skipped: []string{`task "c" is left out`}, Schedules: []string{"Daily"}, AddOns: []entity.AccountImportedCount{{Label: "Teams", Count: 4}},
			Triggers: 1, Skills: 5, ActiveTriggers: []string{"Test it, on event deployed in Site"}, ActiveSteps: []string{"Tell, of release"},
			CompletedTasks: []string{"Weekly, starts workflow release"}, CompletedWorkspaces: []string{"Site: notifications"},
			Files: entity.AccountImportFiles{Fetch: 8, NoLink: 1}}, nil
	}
	e.workQueue(context.Background())
	got := e.last(t)
	if got.ID != job.ID || got.Status != entity.AccountImportDone || got.FinishedAt == nil || got.Imported.Tasks != 2 || len(got.Reasons) != 0 {
		t.Errorf("the job ended as %+v", got)
	}
	var row model.AccountImportJob
	if err := e.db.Take(&row, job.ID).Error; err != nil || row.FileKey != "" || row.FileSecret != nil || row.FileSum != sum(export(t)) || row.FileSize != int64(len(export(t))) || row.ByUserID != person {
		t.Errorf("the row is %+v, %v: want no file", row, err)
	}
	if left := e.stored(t); len(left) != 0 || e.toDelete(t) != 0 {
		t.Errorf("the store has %v, and %d rows say so", left, e.toDelete(t))
	}
	if want := []string{"queued", "imported"}; !slices.Equal(e.events, want) {
		t.Errorf("counted %v, want %v", e.events, want)
	}
	if len(e.emails) != 1 || e.emails[0].to != person || e.emails[0].subject != doneEmail.subject {
		t.Fatalf("emailed %+v", e.emails)
	}
	for _, want := range []string{"\n  Tasks: 2\n", "\n  Teams: 4\n", "3 records were left as they were", "\nLeft out, as they are in another account on this server: 6 tasks. ", "Anything else this import left out cannot", "  - task \"c\" is left out\n", "  - Daily\n", "\n  Triggers: 1\n", "\n  Skills: 5\n", "\n  - Test it, on event deployed in Site\n", "\n  - Tell, of release\n", "\n  - Weekly, starts workflow release\n", "\n  - Site: notifications\n",
		"that follow: 8. They", "\n  - 1 file without a link this server can follow: download it from the old server\n", "Some things do not come along"} {
		if !strings.Contains(e.emails[0].body, want) {
			t.Errorf("the email misses %q:\n%s", want, e.emails[0].body)
		}
	}
	if strings.HasPrefix(e.emails[0].body, "\n") || strings.Contains(e.emails[0].body, "Copyright") {
		t.Errorf("the email starts %q", e.emails[0].body[:20])
	}
}

// How far the files are is said once the import is done, and a stop answers it.
func TestTheFilesOfAnImport(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	e.now = entity.AccountImportFilesNow{Waiting: 2, In: 1}
	e.queued(t)
	// Those of an earlier import.
	if j := e.last(t); j.Status != entity.AccountImportQueued || !reflect.DeepEqual(j.FilesNow, e.now) {
		t.Errorf("before it ran: %+v", j.FilesNow)
	}
	e.workQueue(ctx)
	if j := e.last(t); !reflect.DeepEqual(j.FilesNow, e.now) {
		t.Errorf("once done: %+v", j.FilesNow)
	}
	if j, err := e.StopFiles(ctx, account, person); err != nil || !slices.Equal(e.stopped, []int64{account}) || !reflect.DeepEqual(j.FilesNow, e.now) {
		t.Errorf("stopped %v, %+v, %v", e.stopped, j.FilesNow, err)
	}
	e.filesErr = errors.New("away")
	if _, err := e.StopFiles(ctx, account, person); !errors.Is(err, e.filesErr) {
		t.Errorf("a stop that failed: %v", err)
	}
	if _, err := e.Last(ctx, entity.DataFileRequest{Kind: addon.AccountFileKind, UserID: account}); !errors.Is(err, e.filesErr) {
		t.Errorf("a count that failed: %v", err)
	}
}

func TestAnUploadThatIsNoExportIsRefused(t *testing.T) {
	// Fewer bytes than its size says, and one more than an upload may be.
	long := io.MultiReader(bytes.NewReader(gzipMagic), io.LimitReader(zeros{}, int64(entity.AccountImportMaxUpload())))
	broken := export(t)
	broken = broken[:len(broken)-6]
	for name, tc := range map[string]struct {
		file    io.Reader
		size    int64
		status  int
		message string
	}{
		"empty":                  {strings.NewReader(""), 0, http.StatusUnprocessableEntity, msgNotGzip},
		"plain JSON":             {strings.NewReader(`{"version":1}`), -1, http.StatusUnprocessableEntity, msgNotGzip},
		"a broken start":         {strings.NewReader("\x1f\x8bnope"), 6, http.StatusUnprocessableEntity, msgCorrupt},
		"a broken end":           {bytes.NewReader(broken), int64(len(broken)), http.StatusUnprocessableEntity, msgCorrupt},
		"cut short":              {io.MultiReader(bytes.NewReader(gzipMagic), iotest.ErrReader(io.ErrUnexpectedEOF)), 100, http.StatusBadRequest, msgCut},
		"too large and says so":  {iotest.ErrReader(errors.New("read")), int64(entity.AccountImportMaxUpload()) + 1, http.StatusRequestEntityTooLarge, msgTooLarge()},
		"too large, says not":    {long, -1, http.StatusRequestEntityTooLarge, msgTooLarge()},
		"unpacks to a great lot": {bytes.NewReader(gzipped(t, io.LimitReader(zeros{}, int64(entity.AccountImportMaxUnpacked())+1))), -1, http.StatusUnprocessableEntity, msgUnpacksLarge()},
	} {
		e := newEnv(t)
		_, err := e.Upload(context.Background(), entity.AccountImportUpload{Kind: addon.AccountFileKind, UserID: account, PersonID: person, File: tc.file, Size: tc.size, Confirm: true})
		var refused *entity.AccountImportError
		if !errors.As(err, &refused) || refused.Status != tc.status || refused.Message != tc.message {
			t.Errorf("%s: answered %v, want %d %q", name, err, tc.status, tc.message)
		}
		if e.importer.most.Load() != 0 {
			t.Errorf("%s: it was read as an export", name)
		}
		if want := []string{"refused"}; tc.size <= int64(entity.AccountImportMaxUpload()) && !slices.Equal(e.events, want) {
			t.Errorf("%s: counted %v", name, e.events)
		}
	}
	if got := msgTooLarge(); got != "This server takes imports of up to 16 MB, and this file is larger. Write to the people who run this server: they can let it take larger ones" {
		t.Errorf("said %q", got)
	}
	if got := msgUnpacksLarge(); got != "The file unpacks to more than 128 MB, the most this server takes. Write to the people who run this server: they can let it take larger ones" {
		t.Errorf("said %q", got)
	}
}

type zeros struct{}

func (zeros) Read(p []byte) (int, error) { clear(p); return len(p), nil }

// A file the account's rules refuse is refused with them; a gzip of anything
// else reads as no export, which they refuse too.
func TestACheckThatRefuses(t *testing.T) {
	e := newEnv(t)
	rules := &entity.AccountImportRefused{Problems: []string{"no"}}
	e.importer.check = func(_ context.Context, req entity.AccountImportRequest) (entity.AccountImported, error) {
		if req.File != nil || req.JobID != 0 {
			t.Errorf("checked %+v", req)
		}
		return entity.AccountImported{}, rules
	}
	if _, err := e.Upload(context.Background(), upload(gzipped(t, strings.NewReader("[]")), true)); err != rules {
		t.Errorf("answered %v", err)
	}
	e.importer.check = func(context.Context, entity.AccountImportRequest) (entity.AccountImported, error) {
		return entity.AccountImported{}, boom
	}
	if _, err := e.Upload(context.Background(), upload(export(t), true)); err != boom {
		t.Errorf("answered %v", err)
	}
	if want := []string{"refused"}; !slices.Equal(e.events, want) {
		t.Errorf("counted %v, want %v: the server's failure is not the file's", e.events, want)
	}
}

func TestOneImportAtATimeAndSoManyADay(t *testing.T) {
	before := MaxPerDay
	t.Cleanup(func() { MaxPerDay = before })
	e, ctx := newEnv(t), context.Background()
	e.queued(t)
	if refused := refusedAs(t, func() error { _, err := e.Upload(ctx, upload(export(t), false)); return err }(), http.StatusConflict, msgBusy); !refused.RetryAt.IsZero() {
		t.Errorf("busy until %v", refused.RetryAt)
	}
	e.workQueue(ctx)
	first := e.last(t).CreatedAt
	e.queued(t)
	e.workQueue(ctx)
	again := func() error { _, err := e.Upload(ctx, upload(export(t), false)); return err }
	if refused := refusedAs(t, again(), http.StatusTooManyRequests, "You can import 2 times a day"); !refused.RetryAt.Equal(first.Add(24 * time.Hour)) {
		t.Errorf("retry at %v, want a day after %v", refused.RetryAt, first)
	}
	MaxPerDay = 1
	refusedAs(t, again(), http.StatusTooManyRequests, "You can import 1 time a day")
	MaxPerDay = 0
	if err := again(); err != nil {
		t.Errorf("no cap: %v", err)
	}
}

// Of two uploads that both found no job under way one is stored: here the
// other's, which a worker has claimed already.
func TestTwoUploadsAtOnce(t *testing.T) {
	e := newEnv(t)
	e.store.creating = func() {
		e.db.Create(&model.AccountImportJob{ID: 1, UserID: account, Status: model.AccountImportRunning})
	}
	_, err := e.Upload(context.Background(), upload(export(t), true))
	refusedAs(t, err, http.StatusConflict, msgBusy)
	var ids []int64
	if err := e.db.Model(&model.AccountImportJob{}).Pluck("id", &ids).Error; err != nil || !slices.Equal(ids, []int64{1}) {
		t.Errorf("left %v, %v", ids, err)
	}
	if len(e.events) != 0 {
		t.Errorf("counted %v", e.events)
	}
}

func TestAnUploadWithTheDatabaseAway(t *testing.T) {
	for _, op := range []string{"active", "times", "create"} {
		e := newEnv(t)
		e.store.fail[op] = boom
		if _, err := e.Upload(context.Background(), upload(export(t), true)); !errors.Is(err, boom) {
			t.Errorf("%s: %v", op, err)
		}
	}
}

// An account has one upload in at a time, so it cannot take all the room.
func TestOneUploadAnAccount(t *testing.T) {
	e, ctx := newEnv(t), context.Background()
	reading, sent := make(chan struct{}), make(chan struct{})
	gz := export(t)
	u := upload(gz, false)
	u.File = io.MultiReader(readerFunc(func([]byte) (int, error) { close(reading); <-sent; return 0, io.EOF }), bytes.NewReader(gz))
	var first sync.WaitGroup
	first.Go(func() {
		if _, err := e.Upload(ctx, u); err != nil {
			t.Error(err)
		}
	})
	<-reading
	_, err := e.Upload(ctx, upload(gz, false))
	refusedAs(t, err, http.StatusConflict, msgOneFile)
	other := upload(gz, false)
	other.UserID = account + 1
	otherDone := make(chan struct{})
	go func() {
		defer close(otherDone)
		if _, err := e.Upload(ctx, other); err != nil {
			t.Errorf("another account's: %v", err)
		}
	}()
	<-otherDone
	close(sent)
	first.Wait()
	if _, err := e.Upload(ctx, upload(gz, false)); err != nil {
		t.Errorf("the next one: %v", err)
	}
}

type readerFunc func([]byte) (int, error)

func (f readerFunc) Read(p []byte) (int, error) { return f(p) }

// An export says what an import would not take of it, and nothing of one that
// comes in whole.
func TestTooLargeToImport(t *testing.T) {
	e := &entity.AccountExport{Sections: map[string]entity.AccountExportSection{"teams": {Data: []byte("{}")}}}
	notes := func(size, unpacked int) []string {
		// In two parts, as an export hands them.
		var tally Tally
		first := *e
		first.Tasks, first.Sections = nil, nil
		tally.Add(&first)
		tally.Add(&entity.AccountExport{Tasks: e.Tasks, Sections: e.Sections})
		var said []string
		for _, n := range tally.TooLargeToImport(size, unpacked) {
			said = append(said, n.Text)
		}
		return said
	}
	if notes := notes(entity.AccountImportMaxUpload(), entity.AccountImportMaxUnpacked()); notes != nil {
		t.Errorf("an ordinary file has %q", notes)
	}
	e.Tasks = make([]entity.AccountExportTask, entity.AccountImportMaxRecords)
	e.Tasks[0].Messages = make([]entity.AccountExportMessage, entity.AccountImportMaxMessages+1)
	e.SkillFiles, e.Tasks = make([]entity.AccountExportSkillFile, entity.AccountImportMaxSkillFiles+1), e.Tasks[:entity.AccountImportMaxRecords-entity.AccountImportMaxSkillFiles-1]
	e.Sections["projects"] = entity.AccountExportSection{Data: make([]byte, entity.AccountImportMaxSectionBytes+1)}
	many := e.Tasks[:entity.AccountImportMaxSchedules+1]
	for i := range many {
		many[i].Status = "cron"
	}
	e.Tasks = e.Tasks[:len(e.Tasks)-2*(entity.AccountImportMaxSteps+1)-1]
	e.Triggers, e.WorkflowSteps = make([]entity.AccountExportTrigger, entity.AccountImportMaxTriggers+1), make([]entity.AccountExportWorkflowStep, entity.AccountImportMaxSteps+1)
	e.Events = []entity.AccountExportEvent{{ID: 1, PayloadGuidelines: strings.Repeat("g", entity.AccountImportMaxShownText/2)}}
	e.Triggers[0].EmitEventID, e.WorkflowSteps[0].EmitEventID = 1, 1
	want := []string{
		"This file is larger than 16 MB, which is as much as a server takes unless its admin has raised it: ask the admin of the new server to set AGENTRQ_ACCOUNT_IMPORT_MAX_MB to 33 or more before you import it",
		"This file cannot be imported: it has 500001 messages, and an import takes up to 500000",
		"This file cannot be imported: it has 100002 records beside its messages, and an import takes up to 100000",
		"An import would leave out some skills of this file: they have 10001 files, and an import takes up to 10000",
		"An import would leave out some triggers of this file: it has 1001, and an import takes up to 1000",
		"An import would leave out some workflow steps of this file: it has 1001, and an import takes up to 1000",
		"An import would leave out some schedules of this file: it has 1001, and an import takes up to 1000",
		"An import would leave out some triggers, workflows or schedules of this file: their texts are more than 2 MB together",
		fmt.Sprintf("An import would leave out the projects of this file: they are larger than %d MB", entity.AccountImportMaxSectionBytes>>20),
	}
	if notes := notes(entity.AccountImportMaxUpload()+1, entity.AccountImportMaxUnpacked()+1); !slices.Equal(notes, want) {
		t.Errorf("notes %q", notes)
	}
}

// A server reads one file at a time, checks and imports alike, and holds two
// uploads at most; the next is asked to come back.
func TestAServerWorksOnOneFileAtATime(t *testing.T) {
	before := roomWait
	roomWait = 50 * time.Millisecond
	t.Cleanup(func() { roomWait = before })
	e := newEnv(t)
	leaveWork, _ := e.Work.Take(context.Background(), 0)
	busy := func() {
		t.Helper()
		_, err := e.Upload(context.Background(), upload(export(t), false))
		refusedAs(t, err, http.StatusConflict, msgNoRoom)
	}
	busy()
	leaveWork()
	var leave []func()
	for range uploads {
		out, _ := e.room.Take(context.Background(), 0)
		leave = append(leave, out)
	}
	busy()
	for _, out := range leave {
		out()
	}
	if len(e.events) != 0 {
		t.Errorf("counted %v: the file was not refused", e.events)
	}

	roomWait = 10 * time.Second
	e.queued(t)
	slow := func(context.Context, entity.AccountImportRequest) (entity.AccountImported, error) {
		time.Sleep(20 * time.Millisecond)
		return entity.AccountImported{}, nil
	}
	e.importer.check, e.importer.bring = slow, slow
	var all sync.WaitGroup
	all.Go(func() { e.workQueue(context.Background()) })
	for i := range int64(4) {
		all.Go(func() {
			u := upload(export(t), false)
			u.UserID = 100 + i
			if _, err := e.Upload(context.Background(), u); err != nil {
				t.Error(err)
			}
		})
	}
	all.Wait()
	if most := e.importer.most.Load(); most != 1 {
		t.Errorf("%d files were worked on at once", most)
	}
}

// The approval of what a file would run here goes from the check to the
// upload that confirms it, and with the job to the import.
func TestAnImportRunsAsItWasApproved(t *testing.T) {
	e := newEnv(t)
	approval := "a"
	e.importer.check = func(context.Context, entity.AccountImportRequest) (entity.AccountImported, error) {
		return entity.AccountImported{Approval: approval}, nil
	}
	var got string
	e.importer.bring = func(_ context.Context, req entity.AccountImportRequest) (entity.AccountImported, error) {
		got = req.Approved
		return entity.AccountImported{}, nil
	}
	checked, err := e.Upload(context.Background(), upload(export(t), false))
	if err != nil || checked.Imported.Approval != "a" {
		t.Fatalf("checked %+v, %v", checked, err)
	}
	confirm := upload(export(t), true)
	confirm.Approved = checked.Imported.Approval
	approval = "b"
	_, err = e.Upload(context.Background(), confirm)
	refusedAs(t, err, http.StatusConflict, msgChanged)
	if _, err := e.Last(context.Background(), entity.DataFileRequest{Kind: addon.AccountFileKind, UserID: account}); !errors.Is(err, entity.ErrNotFound) {
		t.Errorf("it was queued: %v", err)
	}
	approval = "a"
	confirm = upload(export(t), true)
	confirm.Approved = "a"
	if _, err := e.Upload(context.Background(), confirm); err != nil {
		t.Fatal(err)
	}
	e.workQueue(context.Background())
	if got != "a" {
		t.Errorf("imported as %q was approved", got)
	}
}

// A check names every text, with as many of them as its answer has room for;
// each of the others is read from the file sent again, by who was shown it.
func TestTextsThatAreTooLongAreReadOneByOne(t *testing.T) {
	e := newEnv(t)
	long := strings.Repeat("a", entity.AccountImportMaxInlineText)
	e.importer.check = func(context.Context, entity.AccountImportRequest) (entity.AccountImported, error) {
		return entity.AccountImported{Approval: "a", AgentTexts: []entity.AccountImportText{{Kind: "memory", Title: "1", Text: "one"}, {Title: "2", Text: long}, {Title: "3"}, {Title: "4", Text: "four"}}}, nil
	}
	ctx := context.Background()
	j, err := e.Upload(ctx, upload(export(t), false))
	want := []entity.AccountImportText{{Kind: "memory", Title: "1", Text: "one"}, {Title: "2", Apart: true}, {Title: "3"}, {Title: "4", Text: "four"}}
	if err != nil || !reflect.DeepEqual(j.Imported.AgentTexts, want) {
		t.Fatalf("answered %.200v, %v", j.Imported.AgentTexts, err)
	}
	ask := func(approved string, at int) (string, error) {
		u := upload(export(t), false)
		u.Approved = approved
		return e.Text(ctx, u, at)
	}
	if text, err := ask("a", 1); err != nil || text != long {
		t.Errorf("read %d bytes, %v", len(text), err)
	}
	for _, at := range []int{-1, 4} {
		if _, err := ask("a", at); !errors.Is(err, entity.ErrNotFound) {
			t.Errorf("text %d: %v", at, err)
		}
	}
	_, err = ask("b", 1)
	refusedAs(t, err, http.StatusConflict, msgChanged)
	if _, err := e.Last(ctx, entity.DataFileRequest{Kind: addon.AccountFileKind, UserID: account}); !errors.Is(err, entity.ErrNotFound) {
		t.Errorf("reading a text left an import: %v", err)
	}
}

// A server set to take larger files does.
func TestAServerThatTakesLargerFiles(t *testing.T) {
	entity.AccountImportMaxMB = 33
	t.Cleanup(func() { entity.AccountImportMaxMB = entity.DefaultAccountImportMaxMB })
	if got := StoreWithin(); got != 162*time.Second {
		t.Errorf("its bucket has %v for one", got)
	}
	e := newEnv(t)
	for size, want := range map[int64]int{33 << 20: http.StatusUnprocessableEntity, 33<<20 + 1: http.StatusRequestEntityTooLarge} {
		_, err := e.Upload(context.Background(), entity.AccountImportUpload{Kind: addon.AccountFileKind, UserID: account, PersonID: account, Size: size, File: strings.NewReader("no gzip")})
		var refused *entity.AccountImportError
		if !errors.As(err, &refused) || refused.Status != want {
			t.Errorf("%d bytes: %v, want %d", size, err, want)
		}
	}
}
