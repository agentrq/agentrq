// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"context"
	"errors"
	"net/http"
	"reflect"
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/addon"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	mapper "github.com/agentrq/agentrq/backend/internal/mapper/api"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
)

// The file's ids, made as another server's generator makes them.
var (
	importAt   = time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	importSite = importAt.Sub(time.Unix(1717200000, 0)).Milliseconds()<<23 | 7
	importTask = importAt.Sub(time.Unix(1717200000, 0)).Milliseconds()<<23 | 8
)

// importFileOf is an export of a workspace with a task and a memory, as the
// server downloads one.
func importFileOf(version int) []byte {
	at := importAt
	return mapper.FromAccountExportResponseEntityToHTTPResponse(&entity.AccountExport{
		Version:    version,
		ExportedAt: at.Add(time.Hour),
		Workspaces: []entity.AccountExportWorkspace{{ID: importSite, Name: "Site", CreatedAt: at}},
		Memories:   []entity.AccountExportMemory{{WorkspaceID: importSite, Name: "memory.md", Content: "# site", UpdatedAt: at}},
		Tasks:      []entity.AccountExportTask{{ID: importTask, WorkspaceID: importSite, Title: "Fix", Status: "completed", CreatedBy: "human", Assignee: "agent", CreatedAt: at, UpdatedAt: at}},
	})
}

// An add-on's host checks and imports an account's data export.
func TestAnAddOnsHostImportsAnAccount(t *testing.T) {
	p := &parts{}
	withAddOns(t, p.addOn())
	a := newTestApp(t, partsOn(t))
	repo := base.New(a.db)
	ctx := context.Background()
	if _, err := repo.CreateUser(ctx, model.User{ID: pinUserID, Email: "pins@example.com", Name: "Pins"}); err != nil {
		t.Fatal(err)
	}

	want := addon.AccountImport{Workspaces: 1, Tasks: 1, Memories: 1}
	if n, err := p.host.CheckAccountImport(ctx, pinUserID, importFileOf(1)); err != nil || !reflect.DeepEqual(n, want) {
		t.Fatalf("CheckAccountImport = %+v, %v; want %+v", n, err, want)
	}
	if ws, _ := repo.ListWorkspaces(ctx, pinUserID, true); len(ws) != 0 {
		t.Fatalf("a check wrote %+v", ws)
	}
	if n, err := p.host.ImportAccount(ctx, pinUserID, "run-1", importFileOf(1)); err != nil || !reflect.DeepEqual(n, want) {
		t.Fatalf("ImportAccount = %+v, %v; want %+v", n, err, want)
	}
	// The same run again finds it done; another is refused, the file in.
	if n, err := p.host.ImportAccount(ctx, pinUserID, "run-1", importFileOf(1)); err != nil || !reflect.DeepEqual(n, want) {
		t.Errorf("the run again = %+v, %v; want %+v", n, err, want)
	}
	var again *addon.Refusal
	if _, err := p.host.ImportAccount(ctx, pinUserID, "run-2", importFileOf(1)); !errors.As(err, &again) {
		t.Errorf("another run of the file = %v, want a refusal", err)
	}
	ws, err := repo.ListWorkspaces(ctx, pinUserID, true)
	if err != nil || len(ws) != 1 || ws[0].Name != "Site" || ws[0].ID == importSite {
		t.Fatalf("workspaces %+v, %v: want the file's under a new id", ws, err)
	}
	if task, err := repo.GetTask(ctx, ws[0].ID, importTask, pinUserID); err != nil || task.Title != "Fix" {
		t.Errorf("task %+v, %v: want the file's under its id", task, err)
	}
	// The memory tool's rule holds: the configured one, not a stand-in.
	if m, err := repo.GetMemory(ctx, pinUserID, ws[0].ID, "memory.md"); err != nil || m.Content != "# site" {
		t.Errorf("memory %+v, %v", m, err)
	}

	var refusal *addon.Refusal
	if _, err := p.host.ImportAccount(ctx, pinUserID, "", importFileOf(2)); !errors.As(err, &refusal) || refusal.Status != http.StatusUnprocessableEntity ||
		len(refusal.Reasons) != 1 || refusal.Reasons[0] != "it is a version 2 export; this server reads version 1" {
		t.Errorf("a version 2 file = %v", err)
	}
	if _, err := p.host.ImportAccount(ctx, pinUserID+1, "", importFileOf(1)); !errors.Is(err, addon.ErrNotFound) {
		t.Errorf("an import into no account = %v", err)
	}
}

func TestImportAccount(t *testing.T) {
	ctx := context.Background()
	counted := func(context.Context, int64, *entity.AccountExport) (entity.AccountImported, error) {
		return entity.AccountImported{Workspaces: 1, Tasks: 2, Messages: 3, Memories: 4, Presets: 5, PanoDocs: 6, Settings: 7, Unchanged: 8, Skipped: []string{"s"}}, nil
	}
	if n, err := importAccount(ctx, 1, importFileOf(1), counted); err != nil ||
		!reflect.DeepEqual(n, addon.AccountImport{Workspaces: 1, Tasks: 2, Messages: 3, Memories: 4, Presets: 5, PanoDocs: 6, Settings: 7, Unchanged: 8, Skipped: []string{"s"}}) {
		t.Errorf("importAccount = %+v, %v", n, err)
	}
	var refusal *addon.Refusal
	if _, err := importAccount(ctx, 1, []byte("not json"), func(_ context.Context, _ int64, f *entity.AccountExport) (entity.AccountImported, error) {
		if f != nil {
			t.Errorf("a file that is not JSON was read as %+v", f)
		}
		return entity.AccountImported{}, &entity.AccountImportRefused{Problems: []string{"it is not an AgentRQ data export"}}
	}); !errors.As(err, &refusal) || refusal.Reasons[0] != "it is not an AgentRQ data export" ||
		refusal.Message != "This file cannot be imported: it is not an AgentRQ data export" {
		t.Errorf("a file that is not an export = %v", err)
	}
	failing := errors.New("disk full")
	fails := func(context.Context, int64, *entity.AccountExport) (entity.AccountImported, error) {
		return entity.AccountImported{}, failing
	}
	if _, err := importAccount(ctx, 1, importFileOf(1), fails); !errors.Is(err, failing) {
		t.Errorf("a failed import = %v, want its error", err)
	}
}
