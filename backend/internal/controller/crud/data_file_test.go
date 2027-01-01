// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"reflect"
	"strings"
	"testing"
	"time"

	"gorm.io/gorm"

	"github.com/agentrq/agentrq/backend/addon"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	mapper "github.com/agentrq/agentrq/backend/internal/mapper/api"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/agentrq/agentrq/backend/internal/service/bigwork"
)

const (
	fileTeam = int64(500)
	fileJob  = int64(900)
)

// fileRec is an add-on's kind of file, a team's: its presets, recording what it
// was handed.
type fileRec struct {
	mayExport, mayImport, exportErr, checkErr, writeErr error
	exportPanics                                        bool
	exported                                            []addon.DataFileExported
	in                                                  []addon.DataFileImport
	out                                                 addon.DataFileResult
	during                                              func()
	without                                             []string
}

func (r *fileRec) kind() addon.DataFile {
	return addon.DataFile{
		Kind: "team", Version: 2, Name: "a team's export", Where: "in the settings of a team", PerDay: 2,
		MayExport: func(context.Context, addon.DataFileQuery) error { return r.mayExport },
		MayImport: func(context.Context, addon.DataFileQuery) error { return r.mayImport },
		Export: func(ctx context.Context, q addon.DataFileQuery, w addon.DataFileWriter) ([]addon.DataNote, error) {
			r.without = addon.ExportWithout(ctx)
			if r.exportPanics {
				panic("export")
			}
			if r.during != nil {
				r.during()
			}
			err := errors.Join(w.Set("team", map[string]any{"name": "Core"}), w.Add("people"), w.Add("texts", "a", "b"), w.Add("texts", "c"), r.exportErr)
			return []addon.DataNote{{Text: "Its hooks are not in it", Link: "/hooks", LinkText: "Hooks"}}, err
		},
		Exported: func(ctx context.Context, q addon.DataFileQuery, x addon.DataFileExported) {
			if ctx.Err() != nil || q.Of != fileTeam {
				panic("told with a context that ended, or of another")
			}
			r.exported = append(r.exported, x)
		},
		Check: func(_ *gorm.DB, in addon.DataFileImport) (addon.DataFileResult, error) {
			r.in = append(r.in, in)
			return r.out, r.checkErr
		},
		Write: func(tx *gorm.DB, in addon.DataFileImport) (addon.DataFileResult, error) {
			r.in = append(r.in, in)
			return r.out, errors.Join(tx.Create(&model.Preset{ID: in.JobID + 7, UserID: in.AccountID, Name: "team", Body: string(in.Data)}).Error, r.writeErr)
		},
	}
}

func newFileEnv(t *testing.T) (*importEnv, *fileRec) {
	t.Helper()
	e := newImportEnv(t, true, "")
	if err := e.db.AutoMigrate(&model.AccountExport{}, &model.AccountImportJob{}, &model.AccountMove{}); err != nil {
		t.Fatal(err)
	}
	r := &fileRec{out: addon.DataFileResult{
		Counts: []addon.AccountDataCount{{Label: "Projects", N: 2}}, Unchanged: 1,
		Shown: []addon.DataList{{Label: "People", Items: []string{"ada@example.com"}}},
		Texts: []addon.DataText{{Label: "mission", Title: "Core", Text: "Do it"}},
		Notes: []addon.DataNote{{Text: "n"}},
	}}
	e.c.addOns.DataFiles = []addon.DataFile{r.kind()}
	e.c.bigWork = bigwork.New(1)
	return e, r
}

func teamOf(of int64) entity.DataFileRequest {
	return entity.DataFileRequest{Kind: "team", Of: of, UserID: impUser, PersonID: impUser}
}

func teamFile() *entity.DataFile {
	return &entity.DataFile{Kind: "team", Version: 1, ExportedAt: impAt, Data: json.RawMessage(`{"people":[]}`)}
}

func (e *importEnv) runningJob(t *testing.T) {
	t.Helper()
	if err := e.db.Save(&model.AccountImportJob{ID: fileJob, UserID: impUser, Kind: "team", ThingID: fileTeam, Status: model.AccountImportRunning, Attempts: 1}).Error; err != nil {
		t.Fatal(err)
	}
}

// What is exported is what an import reads: the kind first, and the add-on's
// data as it wrote it.
func TestExportDataFile(t *testing.T) {
	e, r := newFileEnv(t)
	var gz bytes.Buffer
	rs, err := e.c.ExportDataFile(context.Background(), teamOf(fileTeam), mapper.NewDataFileWriter(&gz))
	if err != nil || len(rs.Notes) != 1 || rs.Notes[0].Link != "/hooks" {
		t.Fatalf("answered %+v, %v", rs, err)
	}
	size := int64(gz.Len())
	text := unzipped(t, gz.Bytes())
	if want := `,"data":{"team":{"name":"Core"},"people":[],"texts":["a","b","c"]}}`; !strings.HasPrefix(text, `{"kind":"team","version":2,"exportedAt":"`) || !strings.HasSuffix(text, want) {
		t.Errorf("wrote %s", text)
	}
	if len(r.exported) != 1 || r.exported[0].Size != size || r.exported[0].Err != nil || len(r.exported[0].SHA256) != 64 || !reflect.DeepEqual(r.exported[0].Records, map[string]int{"people": 0, "texts": 3}) {
		t.Errorf("the add-on is told %+v", r.exported)
	}
	if n := count(t, e, &model.AccountExport{}, "kind = ? AND thing_id = ? AND user_id = ?", "team", fileTeam, impUser); n != 1 {
		t.Errorf("%d are counted", n)
	}
}

// A team has its own exports of the day, whoever takes them, and one that did
// not come about is none.
func TestExportDataFile_Refused(t *testing.T) {
	before := exportWait
	exportWait = time.Millisecond
	t.Cleanup(func() { exportWait = before })
	e, r := newFileEnv(t)
	export := func() error {
		_, err := e.c.ExportDataFile(context.Background(), teamOf(fileTeam), mapper.NewDataFileWriter(&bytes.Buffer{}))
		return err
	}
	boom := errors.New("boom")
	for name, tc := range map[string]struct {
		set   func()
		want  error
		tells int
	}{
		"not yours": {func() { r.mayExport = addon.ErrNotFound }, addon.ErrNotFound, 0},
		"fails":     {func() { r.exportErr = boom }, boom, 1},
		"panics":    {func() { r.exportPanics = true }, ErrAccountSectionPanic, 1},
		"busy":      {func() { _, _ = e.c.bigWork.Take(context.Background(), 0) }, entity.ErrAccountExportBusy, 0},
	} {
		t.Run(name, func(t *testing.T) {
			*r, e.c.bigWork = fileRec{}, bigwork.New(1)
			tc.set()
			if err := export(); !errors.Is(err, tc.want) {
				t.Errorf("answered %v, want %v", err, tc.want)
			}
			if len(r.exported) != tc.tells || tc.tells == 1 && (r.exported[0].Err == nil || r.exported[0].SHA256 != "") {
				t.Errorf("the add-on is told %+v", r.exported)
			}
			if n := count(t, e, &model.AccountExport{}, "1 = 1"); n != 0 {
				t.Errorf("%d are counted", n)
			}
		})
	}
	*r, e.c.bigWork = fileRec{}, bigwork.New(1)
	// Another account's admin took one; the account's own exports are not in it.
	for _, x := range []model.AccountExport{{ID: 1, UserID: 77, Kind: "team", ThingID: fileTeam}, {ID: 2, UserID: impUser}, {ID: 3, UserID: impUser}} {
		x.CreatedAt = time.Now().UTC().Add(-time.Hour)
		if err := e.db.Create(&x).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := export(); err != nil {
		t.Fatalf("the team's second: %v", err)
	}
	var throttled *entity.AccountExportThrottled
	if err := export(); !errors.As(err, &throttled) || err.Error() != "This can be exported 2 times a day" {
		t.Errorf("the team's third: %v", err)
	}
	req := teamOf(fileTeam)
	req.Kind = "nothing"
	if _, err := e.c.ExportDataFile(context.Background(), req, nil); !errors.Is(err, entity.ErrNotFound) {
		t.Errorf("a kind no add-on has: %v", err)
	}
	if err := e.c.MayImportDataFile(context.Background(), req); !errors.Is(err, entity.ErrNotFound) {
		t.Errorf("an import of it: %v", err)
	}
}

func TestExportDataFile_WritingFails(t *testing.T) {
	e, _ := newFileEnv(t)
	if _, err := e.c.ExportDataFile(context.Background(), teamOf(fileTeam), brokenFile{}); !errors.Is(err, errBroken) {
		t.Errorf("answered %v", err)
	}
}

const errBroken err = "no room"

type brokenFile struct{ entity.DataFileOut }

func (brokenFile) Begin(string, int, time.Time) error { return errBroken }

func TestTooLargeToImport(t *testing.T) {
	for want, size := range map[string]entity.DataFileSize{
		"AGENTRQ_ACCOUNT_IMPORT_MAX_MB to 17 or more": {Size: entity.AccountImportMaxUpload() + 1, Data: entity.AccountImportMaxSectionBytes},
		"unpacks to more than 64 MB":                  {Size: entity.AccountImportMaxUpload() + 1, Data: entity.AccountImportMaxSectionBytes + 1},
	} {
		if notes := tooLargeToImport(size); len(notes) != 1 || !strings.Contains(notes[0].Text, want) {
			t.Errorf("%+v says %+v", size, notes)
		}
	}
}

// What a check finds is what the person approves, and a run writes that once.
func TestImportDataFile(t *testing.T) {
	e, r := newFileEnv(t)
	ctx := context.Background()
	req := entity.DataFileImportRequest{DataFileRequest: teamOf(fileTeam), File: teamFile(), SHA256: "ab"}
	n, err := e.c.CheckDataFile(ctx, req)
	want := entity.AccountImported{
		AddOns: []entity.AccountImportedCount{{Label: "Projects", Count: 2}}, Unchanged: 1, Approval: n.Approval,
		Shown:      []entity.AccountImportedList{{Label: "People", Items: []string{"ada@example.com"}}},
		AgentTexts: []entity.AccountImportText{{Kind: "mission", Title: "Core", Text: "Do it"}}, Notes: r.out.Notes,
	}
	if err != nil || len(n.Approval) != 64 || !reflect.DeepEqual(n, want) {
		t.Fatalf("the check answered %+v, %v", n, err)
	}
	if in := r.in[0]; in.Of != fileTeam || in.AccountID != impUser || in.PersonID != impUser || in.Version != 1 || in.SHA256 != "ab" || in.JobID != 0 || !in.ExportedAt.Equal(impAt) || string(in.Data) != `{"people":[]}` {
		t.Errorf("the add-on was handed %+v", in)
	}

	e.runningJob(t)
	req.JobID, req.Attempts, req.Approved = fileJob, 1, n.Approval
	if got, err := e.c.ImportDataFile(ctx, req); err != nil || !reflect.DeepEqual(got, n) || r.in[2].JobID != fileJob {
		t.Fatalf("the import answered %+v, %v", got, err)
	}
	// Its server ended before it said so: another writes nothing, whatever the
	// add-on would say by now.
	r.mayImport = addon.ErrNotFound
	req.File = nil
	again, err := e.c.ImportDataFile(ctx, req)
	if err != nil || !reflect.DeepEqual(again.AddOns, n.AddOns) || !reflect.DeepEqual(again.Shown, n.Shown) || again.AgentTexts != nil {
		t.Errorf("the run after it answered %+v, %v", again, err)
	}
	if n := count(t, e, &model.Preset{}, "name = ?", "team"); n != 1 || len(r.in) != 3 {
		t.Errorf("%d are written, with the add-on asked %d times", n, len(r.in))
	}
}

// Every part of what is shown is approved: a file that would do anything else
// by the time it is written is refused, and nothing of it stays.
func TestImportDataFile_OtherThanApproved(t *testing.T) {
	for name, change := range map[string]func(*addon.DataFileResult){
		"a count": func(r *addon.DataFileResult) { r.Counts = []addon.AccountDataCount{{Label: "Projects", N: 3}} },
		"a person": func(r *addon.DataFileResult) {
			r.Shown = []addon.DataList{{Label: "People", Items: []string{"eve@example.com"}}}
		},
		"a text": func(r *addon.DataFileResult) {
			r.Texts = []addon.DataText{{Label: "mission", Title: "Core", Text: "Do that"}}
		},
		"left out": func(r *addon.DataFileResult) { r.Skipped = []string{"x"} },
	} {
		t.Run(name, func(t *testing.T) {
			e, r := newFileEnv(t)
			e.runningJob(t)
			req := entity.DataFileImportRequest{DataFileRequest: teamOf(fileTeam), File: teamFile(), JobID: fileJob, Attempts: 1}
			n, err := e.c.CheckDataFile(context.Background(), req)
			if err != nil {
				t.Fatal(err)
			}
			req.Approved = n.Approval
			change(&r.out)
			_, err = e.c.ImportDataFile(context.Background(), req)
			if got := refusal(t, err); !reflect.DeepEqual(got, []string{notApprovedFile}) {
				t.Errorf("refused with %q", got)
			}
			if n := count(t, e, &model.Preset{}, "name = ?", "team"); n != 0 {
				t.Errorf("%d are written", n)
			}
		})
	}
}

func TestImportDataFile_Refused(t *testing.T) {
	boom := errors.New("boom")
	for name, tc := range map[string]struct {
		file *entity.DataFile
		kind string
		set  func(r *fileRec)
		// says is why it is refused; an err is no refusal.
		says string
		err  error
	}{
		"no file":         {says: "it is not a team's export from AgentRQ"},
		"an account's":    {file: &entity.DataFile{Kind: "account"}, says: "it is an account's export; import it in Settings, Profile, Your Data"},
		"an unknown kind": {file: &entity.DataFile{Kind: "moon"}, says: `it is a file of the kind "moon", which this server does not read`},
		"a newer version": {file: &entity.DataFile{Kind: "team", Version: 3}, says: "it is version 3, and this server reads up to version 2"},
		"too large":       {file: &entity.DataFile{Kind: "team", Version: 1, TooLarge: true}, says: "it holds more than 64 MB, the most an import takes"},
		"no time":         {file: &entity.DataFile{Kind: "team", Version: 1}, says: "it has no export time"},
		"from tomorrow":   {file: &entity.DataFile{Kind: "team", Version: 1, ExportedAt: time.Now().Add(24 * time.Hour)}, says: "later than this server's clock"},
		"no data":         {file: &entity.DataFile{Kind: "team", Version: 1, ExportedAt: impAt}, says: "it holds no data"},
		"no such add-on":  {file: teamFile(), kind: "gone", says: "this server no longer has what it is for"},
		"by the add-on":   {file: teamFile(), set: func(r *fileRec) { r.checkErr = &addon.Refusal{Message: "two of a name"} }, says: "two of a name"},
		"names too much": {file: teamFile(), set: func(r *fileRec) {
			r.out.Shown = []addon.DataList{{Items: []string{strings.Repeat("a", entity.AccountImportMaxShownText)}}}
		}, says: "it names more than you can be shown: more than 2 MB"},
		"fails":        {file: teamFile(), set: func(r *fileRec) { r.checkErr = boom }, err: boom},
		"finds no row": {file: teamFile(), set: func(r *fileRec) { r.checkErr = addon.ErrNotFound }, err: errAny},
	} {
		t.Run(name, func(t *testing.T) {
			e, r := newFileEnv(t)
			e.runningJob(t)
			if tc.set != nil {
				tc.set(r)
			}
			req := entity.DataFileImportRequest{DataFileRequest: teamOf(fileTeam), File: tc.file, JobID: fileJob, Attempts: 1}
			if tc.kind != "" {
				req.Kind = tc.kind
			}
			_, checked := e.c.CheckDataFile(context.Background(), req)
			_, written := e.c.ImportDataFile(context.Background(), req)
			for step, err := range map[string]error{"check": checked, "import": written} {
				if tc.err != nil {
					var refused *entity.AccountImportRefused
					if err == nil || errors.As(err, &refused) || errors.Is(err, entity.ErrNotFound) || tc.err != errAny && !errors.Is(err, tc.err) {
						t.Errorf("the %s answered %v, want %v", step, err, tc.err)
					}
					continue
				}
				if got := refusal(t, err); len(got) != 1 || !strings.Contains(got[0], tc.says) {
					t.Errorf("the %s refused it with %q, want %q", step, got, tc.says)
				}
			}
		})
	}
}

const errAny err = "any"

// Who may no longer import it by the time it is written does not, and a write
// that fails, or whose job was taken, leaves nothing.
func TestImportDataFile_NotWritten(t *testing.T) {
	boom := errors.New("boom")
	for name, tc := range map[string]struct {
		set  func(e *importEnv, r *fileRec)
		says string
		err  error
	}{
		"gone":         {set: func(_ *importEnv, r *fileRec) { r.mayImport = addon.ErrNotFound }, says: "is gone, or no longer yours to change"},
		"no admin now": {set: func(_ *importEnv, r *fileRec) { r.mayImport = &addon.Refusal{Message: "only its admins may"} }, says: "only its admins may"},
		"not told":     {set: func(_ *importEnv, r *fileRec) { r.mayImport = boom }, err: boom},
		"fails":        {set: func(_ *importEnv, r *fileRec) { r.writeErr = boom }, err: boom},
		"taken": {set: func(e *importEnv, _ *fileRec) {
			e.db.Model(&model.AccountImportJob{}).Where("id = ?", fileJob).Update("attempts", 2)
		}, err: errAny},
	} {
		t.Run(name, func(t *testing.T) {
			e, r := newFileEnv(t)
			e.runningJob(t)
			req := entity.DataFileImportRequest{DataFileRequest: teamOf(fileTeam), File: teamFile(), JobID: fileJob, Attempts: 1}
			n, err := e.c.CheckDataFile(context.Background(), req)
			if err != nil {
				t.Fatal(err)
			}
			req.Approved = n.Approval
			tc.set(e, r)
			_, err = e.c.ImportDataFile(context.Background(), req)
			if tc.err != nil {
				if err == nil || tc.err != errAny && !errors.Is(err, tc.err) {
					t.Errorf("answered %v, want %v", err, tc.err)
				}
			} else if got := refusal(t, err); len(got) != 1 || !strings.Contains(got[0], tc.says) {
				t.Errorf("refused with %q", got)
			}
			if n := count(t, e, &model.Preset{}, "name = ?", "team"); n != 0 {
				t.Errorf("%d are written", n)
			}
		})
	}
}

func TestDataFileResult_NamesOnlySoManyLeftOut(t *testing.T) {
	var r addon.DataFileResult
	for i := range entity.AccountImportMaxProblems + 2 {
		r.Skipped = append(r.Skipped, fmt.Sprint(i))
	}
	n, err := dataFileResult(addon.DataFileQuery{}, r)
	if err != nil || len(n.Skipped) != entity.AccountImportMaxProblems+1 || n.Skipped[entity.AccountImportMaxProblems] != "and 2 more left out" {
		t.Errorf("answered %q, %v", n.Skipped, err)
	}
}

// A team's file on the account's page is told where it belongs.
func TestImportAccountData_ATeamsFile(t *testing.T) {
	e, _ := newFileEnv(t)
	_, err := e.check(context.Background(), impUser, &entity.AccountExport{Kind: "team"})
	if got := refusal(t, err); !reflect.DeepEqual(got, []string{"it is a team's export; import it in the settings of a team"}) {
		t.Errorf("refused with %q", got)
	}
}

func unzipped(t *testing.T, gz []byte) string {
	t.Helper()
	r, err := gzip.NewReader(bytes.NewReader(gz))
	if err != nil {
		t.Fatal(err)
	}
	b, err := io.ReadAll(r)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// What is stored before the transaction reaches Write, and is dropped unless
// this run wrote it.
func TestImportDataFile_StoresFirst(t *testing.T) {
	boom := errors.New("boom")
	for name, tc := range map[string]struct {
		storeErr, writeErr error
		written, dropped   bool
	}{
		"comes in":        {},
		"was in":          {written: true, dropped: true},
		"was in, no room": {written: true, storeErr: boom, dropped: true},
		"is not written":  {writeErr: boom, dropped: true},
		"is not stored":   {storeErr: boom, dropped: true},
		"commit in doubt": {writeErr: base.ErrCommit},
	} {
		t.Run(name, func(t *testing.T) {
			e, r := newFileEnv(t)
			e.runningJob(t)
			if tc.written {
				e.db.Model(&model.AccountImportJob{}).Where("id = ?", fileJob).Update("result", "{}")
			}
			r.writeErr = tc.writeErr
			d := &e.c.addOns.DataFiles[0]
			var dropped []any
			d.Store = func(_ context.Context, in addon.DataFileImport) (any, error) { return "key " + in.SHA256, tc.storeErr }
			d.Drop = func(_ context.Context, q addon.DataFileQuery, stored any) {
				if q.Of != fileTeam {
					t.Errorf("dropped of %+v", q)
				}
				dropped = append(dropped, stored)
			}
			req := entity.DataFileImportRequest{DataFileRequest: teamOf(fileTeam), File: teamFile(), SHA256: "ab"}
			n, err := e.c.CheckDataFile(context.Background(), req)
			if err != nil || r.in[0].Stored != nil {
				t.Fatalf("the check was given %v, %v", r.in[0].Stored, err)
			}
			req.JobID, req.Attempts, req.Approved = fileJob, 1, n.Approval
			_, err = e.c.ImportDataFile(context.Background(), req)
			if want := errors.Join(tc.storeErr, tc.writeErr); (err == nil) != (want == nil || tc.written) {
				t.Errorf("answered %v, want %v", err, want)
			}
			if last := r.in[len(r.in)-1]; tc.storeErr == nil && !tc.written && last.Stored != "key ab" {
				t.Errorf("Write was given %v", last.Stored)
			}
			if tc.dropped != reflect.DeepEqual(dropped, []any{"key ab"}) || !tc.dropped && dropped != nil {
				t.Errorf("dropped %v", dropped)
			}
		})
	}
}

// What is approved for one team is not for another, however alike.
func TestCheckDataFile_ApprovesOneThing(t *testing.T) {
	e, _ := newFileEnv(t)
	seen := map[string]bool{}
	for _, of := range []int64{fileTeam, fileTeam + 1} {
		n, err := e.c.CheckDataFile(context.Background(), entity.DataFileImportRequest{DataFileRequest: teamOf(of), File: teamFile()})
		if err != nil {
			t.Fatal(err)
		}
		seen[n.Approval] = true
	}
	if len(seen) != 2 {
		t.Errorf("approved as %v", seen)
	}
}

func TestDropStored_WhileStopping(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	dropStored(ctx, addon.DataFile{Drop: func(ctx context.Context, _ addon.DataFileQuery, _ any) {
		if _, bounded := ctx.Deadline(); !bounded || ctx.Err() != nil {
			t.Errorf("dropped with %v", ctx)
		}
		panic("gone")
	}}, addon.DataFileImport{})
}

// How it ended is told with a word for the log.
func TestDataFileImported(t *testing.T) {
	e, _ := newFileEnv(t)
	ctx := context.Background()
	req := entity.DataFileImportRequest{DataFileRequest: teamOf(fileTeam), JobID: fileJob, SHA256: "ab"}
	n := entity.AccountImported{AddOns: []entity.AccountImportedCount{{Label: "Projects", Count: 2}}}
	e.c.DataFileImported(ctx, req, n, nil) // told to nobody
	boom := errors.New("boom")
	var told []addon.DataFileImported
	e.c.addOns.DataFiles[0].Imported = func(_ context.Context, q addon.DataFileQuery, r addon.DataFileImported) {
		if q.Of != fileTeam {
			t.Errorf("told of %+v", q)
		}
		told = append(told, r)
		if r.Err == boom {
			panic("told")
		}
	}
	for err, reason := range map[error]addon.DataFileReason{
		nil: addon.DataFileDone, boom: addon.DataFileFailed,
		&entity.AccountImportRefused{Problems: []string{"x"}}:                                   addon.DataFileRefused,
		&entity.AccountImportRefused{Problems: []string{"x"}, Reason: addon.DataFileNotAllowed}: addon.DataFileNotAllowed,
	} {
		told = nil
		e.c.DataFileImported(ctx, req, n, err)
		if len(told) != 1 || told[0].Reason != reason || told[0].Err != err || told[0].JobID != fileJob || told[0].SHA256 != "ab" || (told[0].Counts == nil) != (err != nil) {
			t.Errorf("%v is told as %+v", err, told)
		}
	}
	req.Kind = "gone"
	e.c.DataFileImported(ctx, req, n, nil)
}
