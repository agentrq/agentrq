// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package servertest

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"gorm.io/gorm"

	"github.com/agentrq/agentrq/backend/addon"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/service/idgen"
)

// jotter is an add-on that keeps one note of each workspace, and exports and
// imports them: what docs/ADDONS.md asks of one.
type jot struct {
	ID          int64 `gorm:"primaryKey"`
	UserID      int64
	WorkspaceID int64
	Text        string
}

func (jot) TableName() string { return "addon_jotter_jots" }

type jotData struct {
	WorkspaceID int64  `json:"workspaceId"`
	Text        string `json:"text"`
}

func jotter(db func() *gorm.DB) addon.AddOn {
	in := func(tx *gorm.DB, in addon.AccountDataImport, write bool) (addon.AccountDataResult, error) {
		var jots []jotData
		if err := json.Unmarshal(in.Data, &jots); err != nil {
			return addon.AccountDataResult{}, &addon.Refusal{Status: http.StatusUnprocessableEntity, Message: "its notes cannot be read"}
		}
		n := 0
		for _, j := range jots {
			here, ok := in.Workspaces[j.WorkspaceID]
			if j.Text == "refuse" {
				return addon.AccountDataResult{}, &addon.Refusal{Status: http.StatusUnprocessableEntity, Message: "a note is refused", Reasons: []string{"a note is refused"}}
			}
			if !ok || j.Text == "" {
				continue
			}
			n++
			if write {
				if err := tx.Create(&jot{ID: time.Now().UnixNano(), UserID: in.AccountID, WorkspaceID: here, Text: j.Text}).Error; err != nil {
					return addon.AccountDataResult{}, err
				}
			}
		}
		return addon.AccountDataResult{Counts: []addon.AccountDataCount{{Label: "Notes", N: n}}}, nil
	}
	return addon.AddOn{
		Name: "jotter", Block: "jotter", Defaults: []byte("enabled: false\n"), Models: []any{&jot{}},
		Build: func(addon.Host) (addon.Parts, error) {
			return addon.Parts{AccountData: &addon.AccountData{
				Version: 1,
				Export: func(ctx context.Context, accountID int64) (json.RawMessage, error) {
					var rows []jot
					if err := db().Where("user_id = ?", accountID).Find(&rows).Error; err != nil {
						return nil, err
					}
					out := []jotData{}
					for _, r := range rows {
						out = append(out, jotData{r.WorkspaceID, r.Text})
					}
					return json.Marshal(out)
				},
				Check: func(tx *gorm.DB, i addon.AccountDataImport) (addon.AccountDataResult, error) { return in(tx, i, false) },
				Write: func(tx *gorm.DB, i addon.AccountDataImport) (addon.AccountDataResult, error) { return in(tx, i, true) },
			}}, nil
		},
	}
}

type importAnswer struct {
	Import *struct {
		ID, Status, Approval string
		Counts               *struct {
			Workspaces, Tasks, Messages, Unchanged int
			Skipped                                []string
			AddOns                                 []struct {
				Label string
				Count int
			}
		}
		Reasons []string
	}
	Error struct {
		Message string
		Reasons []string
	}
}

// upload sends file as Alice's account's import.
func (s *Server) upload(userID int64, file, query string) (int, importAnswer) {
	s.t.Helper()
	r := httptest.NewRequest(http.MethodPost, Origin+"/api/v1/account/import"+query, strings.NewReader(file))
	s.SignIn(r, userID)
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	var a importAnswer
	if err := json.Unmarshal(w.Body.Bytes(), &a); err != nil {
		s.t.Fatalf("answered %d %s", w.Code, w.Body)
	}
	return w.Code, a
}

// imported waits for the account's import to end.
func (s *Server) imported(userID int64) importAnswer {
	s.t.Helper()
	for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		status, raw := s.Call(userID, http.MethodGet, "/account/import", "")
		var a importAnswer
		if err := json.Unmarshal([]byte(raw), &a); err != nil || status != http.StatusOK || a.Import == nil {
			s.t.Fatalf("answered %d %s", status, raw)
		}
		if a.Import.Status == "done" || a.Import.Status == "failed" {
			return a
		}
		if time.Now().After(deadline) {
			s.t.Fatalf("still %s", a.Import.Status)
		}
	}
}

// An account moves from one server to another, an add-on's section with it:
// checked, approved, and imported behind the answer into the account that asks
// and no other.
func TestAnAccountMovesToAnotherServer(t *testing.T) {
	for _, dialect := range []string{"sqlite", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			var old, s *Server
			old = start(t, Options{AddOns: []addon.AddOn{jotter(func() *gorm.DB { return old.DB() })}, Postgres: dialect == "postgres"})
			ids, err := idgen.New(1)
			old.must(err)
			// Her workspaces, with ids a server makes.
			old.must(old.DB().Exec("DELETE FROM workspaces WHERE user_id = ?", alice).Error)
			site := ids.NextID()
			old.AddWorkspace(site, alice, "site")
			agent := old.Agent(alice, site)
			made, refused := agent.Tool("task", "create", map[string]any{"title": "Alice's", "body": "work"})
			if refused {
				t.Fatal(made)
			}
			old.must(old.DB().Create(&jot{ID: 1, UserID: alice, WorkspaceID: site, Text: "mind the gap"}).Error)
			old.must(old.DB().Create(&jot{ID: 2, UserID: bob, WorkspaceID: web, Text: "bob's own"}).Error)
			status, file := old.Call(alice, http.MethodGet, "/account/export", "")
			if status != http.StatusOK {
				t.Fatalf("the export: %d %s", status, file)
			}

			s = start(t, Options{AddOns: []addon.AddOn{jotter(func() *gorm.DB { return s.DB() })}, Postgres: dialect == "postgres"})
			// Alice's own ids are Alice's on that server too, so her new account is
			// another there.
			const mover = int64(77)
			s.AddUser(mover, "Mover")
			none := fmt.Sprintf(`{"import":null,"maxBytes":%d}`, entity.AccountImportMaxUpload())
			status, checked := s.upload(mover, file, "")
			if status != http.StatusOK || checked.Import.Status != "checked" || checked.Import.Counts.Tasks != 1 || len(checked.Import.Counts.AddOns) != 1 || checked.Import.Counts.AddOns[0].Count != 1 {
				t.Fatalf("checked: %d %+v", status, checked)
			}
			var n int64
			s.must(s.DB().Model(&jot{}).Count(&n).Error)
			if _, raw := s.Call(mover, http.MethodGet, "/account/import", ""); n != 0 || raw != none {
				t.Errorf("a check left %d notes and %s", n, raw)
			}
			// Its workspace's mission is read before it is approved.
			if status, _ := s.upload(mover, file, "?confirm=true"); status != http.StatusConflict {
				t.Errorf("approved unread: %d", status)
			}
			if status, a := s.upload(mover, file, "?confirm=true&approval="+checked.Import.Approval); status != http.StatusAccepted || a.Import.Status != "queued" {
				t.Fatalf("approved: %d %+v", status, a)
			}
			if done := s.imported(mover); done.Import.Status != "done" || done.Import.Counts.Tasks != 1 {
				t.Fatalf("ended as %+v", done.Import)
			}
			var notes []jot
			s.must(s.DB().Find(&notes).Error)
			if len(notes) != 1 || notes[0].UserID != mover || notes[0].WorkspaceID == site || notes[0].Text != "mind the gap" {
				t.Errorf("notes %+v", notes)
			}
			if status, raw := s.Call(mover, http.MethodGet, "/workspaces/"+b62(notes[0].WorkspaceID)+"/tasks", ""); status != http.StatusOK || !strings.Contains(raw, "Alice's") {
				t.Errorf("the note's workspace holds %d %s", status, raw)
			}
			if _, raw := s.Call(alice, http.MethodGet, "/account/import", ""); raw != none {
				t.Errorf("another account is told %s", raw)
			}
			// The same file again is refused, and the reason said.
			if status, a := s.upload(mover, file, ""); status != http.StatusUnprocessableEntity || len(a.Error.Reasons) != 1 || !strings.Contains(a.Error.Reasons[0], "no later than the file you imported last") {
				t.Errorf("again: %d %+v", status, a)
			}
			if line := fmt.Sprint(s.Log()); !strings.Contains(line, "account.import") || strings.Contains(line, "mind the gap") {
				t.Error("the log misses the import, or holds what is in the file")
			}
		})
	}
}

// Whoever may not export the account may not import into it, and somebody
// closed out may do neither.
func TestAnImportAsksForTheExportsRight(t *testing.T) {
	no := map[string]bool{}
	down := false
	s := start(t, Options{AddOns: []addon.AddOn{{
		Name: "decider", Block: "decider", Defaults: []byte("enabled: false\n"), Authorizes: true,
		Build: func(addon.Host) (addon.Parts, error) {
			return addon.Parts{Authz: &addon.Authz{Check: func(_ context.Context, r addon.AuthzRequest) (bool, error) {
				if down {
					return false, errors.New("off")
				}
				return !no[r.Scope], nil
			}}}, nil
		},
	}}})
	for _, scope := range []string{"account:import", "account:export"} {
		no = map[string]bool{scope: true}
		if status, _ := s.upload(alice, "\x1f\x8b", "?confirm=true"); status != http.StatusForbidden {
			t.Errorf("without %s: %d", scope, status)
		}
	}
	no = map[string]bool{}
	if status, a := s.upload(alice, "\x1f\x8b", ""); status != http.StatusUnprocessableEntity {
		t.Errorf("with both: %d %+v", status, a)
	}
	down = true
	if status, _ := s.upload(alice, "\x1f\x8b", ""); status != http.StatusServiceUnavailable {
		t.Errorf("with no answer: %d", status)
	}
}
