// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package accountimport

import (
	"context"
	"errors"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
)

const team = int64(500)

func teamGz(t *testing.T) []byte {
	return gzipped(t, strings.NewReader(`{"kind":"team","version":1,"exportedAt":"2026-12-30T09:00:00Z","data":{"a":1}}`))
}

func teamUpload(gz []byte, confirm bool) entity.AccountImportUpload {
	u := upload(gz, confirm)
	u.Kind, u.Of, u.Approved = "team", team, "yes"
	return u
}

// A team's file goes the way of an account's: checked, approved, and run from
// the queue, with the file, its SHA-256 and the claim handed on, and a mail of
// its own. Telemetry counts accounts' imports alone.
func TestDataFile_IsImported(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	long := strings.Repeat("a", entity.AccountImportMaxInlineText)
	e.importer.imported = entity.AccountImported{
		Approval: "yes", Unchanged: 2, Skipped: []string{"a hook"}, AddOns: []entity.AccountImportedCount{{Label: "Projects", Count: 2}},
		Shown:      []entity.AccountImportedList{{Label: "People", Items: []string{"ada@example.com"}}},
		AgentTexts: []entity.AccountImportText{{Title: "long", Text: long}, {Title: "short", Text: "s"}},
	}
	gz := teamGz(t)
	j, err := e.Upload(ctx, teamUpload(gz, false))
	if err != nil || j.Status != entity.AccountImportChecked || !reflect.DeepEqual(j.Imported.AgentTexts, []entity.AccountImportText{{Title: "long", Apart: true}, {Title: "short", Text: "s"}}) {
		t.Fatalf("checked as %+v, %v", j.Status, err)
	}
	of := entity.DataFileRequest{Kind: "team", Of: team, UserID: account, PersonID: person}
	f := e.importer.files[0]
	if f.DataFileRequest != of || f.JobID != 0 || f.SHA256 != sum(gz) || f.File == nil || string(f.File.Data) != `{"a":1}` {
		t.Errorf("checked %+v", f)
	}

	if j, err = e.Upload(ctx, teamUpload(gz, true)); err != nil || j.Status != entity.AccountImportQueued {
		t.Fatalf("queued %+v, %v", j, err)
	}
	// An import of the team's keeps none out of the account.
	refusedAs(t, func() error { _, err := e.Upload(ctx, teamUpload(gz, false)); return err }(), http.StatusConflict, msgBusy)
	if _, err := e.Upload(ctx, upload(export(t), false)); err != nil {
		t.Errorf("the account's own: %v", err)
	}
	e.workQueue(ctx)
	f = e.importer.files[len(e.importer.files)-1]
	if f.DataFileRequest != of || f.JobID != j.ID || f.Attempts != 1 || f.Approved != "yes" || f.SHA256 != sum(gz) || string(f.File.Data) != `{"a":1}` {
		t.Errorf("ran %+v", f)
	}
	last, err := e.Last(ctx, of)
	if err != nil || last.ID != j.ID || last.Status != entity.AccountImportDone || last.Imported.AddOns[0].Count != 2 || last.Imported.Shown == nil {
		t.Errorf("ended as %+v, %v", last, err)
	}
	if want := []endedFile{{entity.DataFileImportRequest{DataFileRequest: of, SHA256: sum(gz), JobID: j.ID}, e.importer.imported, nil}}; !reflect.DeepEqual(e.importer.ended, want) {
		t.Errorf("the add-on is told %+v", e.importer.ended)
	}
	if len(e.emails) != 1 || len(e.events) != 0 {
		t.Fatalf("sent %d emails and counted %v", len(e.emails), e.events)
	}
	for _, want := range []string{"Your import of a team's export into AgentRQ is done", "Projects: 2", "2 records were left", "- a hook", "People:", "- ada@example.com"} {
		if !strings.Contains(e.emails[0].body, want) {
			t.Errorf("the email lacks %q:\n%s", want, e.emails[0].body)
		}
	}
}

func TestDataFile_EmailsWhyNot(t *testing.T) {
	for name, tc := range map[string]struct {
		err  error
		says string
	}{
		"refused": {&entity.AccountImportRefused{Problems: []string{"two of a name"}}, "- two of a name\n\nFix what it names, or export it again, then import the file once more in the settings of a team."},
		"failed":  {errors.New("away"), "Import the file again later in the settings of a team."},
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			e.importer.imported.Approval, e.importer.failed = "yes", tc.err
			if _, err := e.Upload(context.Background(), teamUpload(teamGz(t), true)); err != nil {
				t.Fatal(err)
			}
			for range maxAttempts {
				e.workQueue(context.Background())
			}
			if len(e.emails) != 1 || !strings.Contains(e.emails[0].body, tc.says) || !strings.Contains(e.emails[0].body, "nothing was imported") {
				t.Errorf("sent %+v", e.emails)
			}
			if ended := e.importer.ended; len(ended) != 1 || ended[0].err != tc.err || len(ended[0].req.SHA256) != 64 {
				t.Errorf("the add-on is told %+v", ended)
			}
		})
	}
}

// Who may not is told before the file is read, and nobody sees how an import of
// what is not theirs went. A team has its own imports of the day.
func TestDataFile_WhoMay(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	refused := errors.New("not yours")
	e.importer.mayNot = refused
	u := teamUpload(nil, false)
	u.File = nil // reading it would panic
	if _, err := e.Upload(ctx, u); !errors.Is(err, refused) {
		t.Errorf("answered %v", err)
	}
	if _, err := e.Last(ctx, entity.DataFileRequest{Kind: "team", Of: team, UserID: account}); !errors.Is(err, refused) {
		t.Errorf("the last import answered %v", err)
	}
	e.importer.mayNot = nil
	refusedAs(t, func() error { _, err := e.Upload(ctx, teamUpload([]byte("PK"), false)); return err }(), http.StatusUnprocessableEntity, msgNoExport)
	for i := range int64(3) {
		// By another of its admins.
		j := model.AccountImportJob{ID: i + 1, UserID: 70 + i, Kind: "team", ThingID: team, Status: model.AccountImportDone, CreatedAt: time.Now().UTC()}
		if err := e.db.Create(&j).Error; err != nil {
			t.Fatal(err)
		}
	}
	if _, err := e.Upload(ctx, teamUpload(teamGz(t), false)); err == nil || err.Error() != "You can import 3 times a day" {
		t.Errorf("the fourth of the day: %v", err)
	}
}
