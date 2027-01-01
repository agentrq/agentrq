// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package servertest

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"gorm.io/gorm"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/service/auth"
	"github.com/agentrq/agentrq/backend/internal/service/recovery"
)

// faulty is an add-on whose hook writes, then panics, once armed.
func faulty(armed *atomic.Bool) addon.AddOn {
	return addon.AddOn{
		Name: "faulty", Block: "faulty", Models: []any{&mark{}},
		Build: func(addon.Host) (addon.Parts, error) { return addon.Parts{}, nil },
		Hooks: addon.Hooks{ObjectCreated: func(tx *gorm.DB, o addon.Object) error {
			if err := tx.Create(&mark{ID: o.ID}).Error; err != nil {
				return err
			}
			if armed.CompareAndSwap(true, false) {
				panic("the hook failed")
			}
			return nil
		}},
	}
}

type mark struct {
	ID int64 `gorm:"primaryKey;autoIncrement:false"`
}

func (mark) TableName() string { return "addon_faulty_marks" }

// coreAgent is one session of the account's supervisor, on CoreMCP.
type coreAgent struct {
	s              *Server
	token, session string
}

func (s *Server) coreAgent(userID int64) *coreAgent {
	s.t.Helper()
	token, err := s.tokens.CreateSupervisorToken(b62(userID), "", auth.SupervisorResource, "access")
	s.must(err)
	a := &coreAgent{s: s, token: token}
	a.send("initialize", map[string]any{
		"protocolVersion": "2025-06-18", "capabilities": map[string]any{},
		"clientInfo": map[string]any{"name": "servertest", "version": "1.0.0"},
	})
	return a
}

// send answers the whole response, an error one too.
func (a *coreAgent) send(method string, params map[string]any) string {
	a.s.t.Helper()
	body, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": params})
	a.s.must(err)
	r := httptest.NewRequest(http.MethodPost, "http://localhost/mcp", strings.NewReader(string(body)))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Accept", "application/json, text/event-stream")
	r.Header.Set("Authorization", "Bearer "+a.token)
	if a.session != "" {
		r.Header.Set("Mcp-Session-Id", a.session)
	}
	w := httptest.NewRecorder()
	a.s.ServeHTTP(w, r)
	if id := w.Header().Get("Mcp-Session-Id"); id != "" {
		a.session = id
	}
	if w.Code != http.StatusOK {
		a.s.t.Fatalf("%s answered %d %s", method, w.Code, w.Body)
	}
	return w.Body.String()
}

func (a *coreAgent) createWorkspace(name string) string {
	a.s.t.Helper()
	return a.send("tools/call", map[string]any{"name": "workspace",
		"arguments": map[string]any{"action": "create", "payload": map[string]any{"name": name}}})
}

// A hook that panics fails the one call: its change is rolled back, the log
// has the stack, and the server goes on for that session and another.
func TestAPanicInAHookFailsThatCallAlone(t *testing.T) {
	for _, onPostgres := range []bool{false, true} {
		t.Run(fmt.Sprintf("postgres=%v", onPostgres), func(t *testing.T) {
			var armed atomic.Bool
			s := start(t, Options{Postgres: onPostgres, AddOns: []addon.AddOn{faulty(&armed)}})
			one, two := s.coreAgent(alice), s.coreAgent(alice)
			count := func(of any, where string, args ...any) (n int64) {
				s.must(s.DB().Model(of).Where(where, args...).Count(&n).Error)
				return n
			}
			marks := count(&mark{}, "1 = 1")

			armed.Store(true)
			got := one.createWorkspace("broken")
			if !strings.Contains(got, `"error"`) || !strings.Contains(got, recovery.ErrPanicked.Error()) || strings.Contains(got, "the hook failed") {
				t.Fatalf("the call that panicked answered %s", got)
			}
			// Rolled back: neither the workspace nor what the hook wrote.
			if n := count(&model.Workspace{}, "name = ?", "broken"); n != 0 {
				t.Errorf("%d workspaces were left by the call", n)
			}
			if n := count(&mark{}, "1 = 1"); n != marks {
				t.Errorf("%d rows were left by the hook", n-marks)
			}
			// Nothing is left locked: both write again.
			for i, a := range []*coreAgent{two, one} {
				name := fmt.Sprintf("after-%d", i)
				if got := a.createWorkspace(name); strings.Contains(got, `"error"`) || strings.Contains(got, `"isError":true`) {
					t.Errorf("a call after it answered %s", got)
				}
				if n := count(&model.Workspace{}, "name = ?", name); n != 1 {
					t.Errorf("%s: %d workspaces", name, n)
				}
			}

			var lines []map[string]any
			for _, line := range s.Log() {
				if line["message"] == "recovered from a panic" {
					lines = append(lines, line)
				}
			}
			if len(lines) != 1 {
				t.Fatalf("lines = %v", lines)
			}
			if stack, _ := lines[0]["stack"].(string); lines[0]["level"] != "error" || !strings.Contains(stack, "panic_test.go") {
				t.Errorf("line = %v", lines[0])
			}
		})
	}
}
