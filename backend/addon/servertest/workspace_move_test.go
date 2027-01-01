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

	"gorm.io/gorm"

	"github.com/agentrq/agentrq/backend/addon"
)

// An add-on moves a workspace to another account: that one has its tasks with
// their files, under the same ids, the one it left has nothing of it, and the
// agent connected to it there is refused.
func TestAnAddOnMovesAWorkspace(t *testing.T) {
	for _, onPostgres := range []bool{false, true} {
		t.Run(fmt.Sprintf("postgres=%v", onPostgres), func(t *testing.T) {
			var heard []string
			mover := addon.AddOn{
				Name: "mover", Block: "mover", Defaults: []byte("enabled: false\n"),
				Hooks: addon.Hooks{WorkspaceMoved: func(tx *gorm.DB, id, from, to int64) error {
					var owner int64
					err := tx.Table("workspaces").Select("user_id").Where("id = ?", id).Scan(&owner).Error
					heard = append(heard, fmt.Sprint(id == api, from == alice, to == bob, owner == bob))
					return err
				}},
				Build: func(addon.Host) (addon.Parts, error) { return addon.Parts{}, nil },
			}
			s := start(t, Options{AddOns: []addon.AddOn{mover}, Postgres: onPostgres})
			host, ctx := s.Host("mover"), context.Background()
			yes := func(*gorm.DB) error { return nil }
			tasks := "/workspaces/" + b62(api) + "/tasks"

			status, body := s.Call(alice, "POST", tasks, `{"task":{"createdBy":"human","assignee":"human","title":"Ship it","body":"b","attachments":[{"filename":"a.txt","mimeType":"text/plain","data":"aGVsbG8="}]}}`)
			var made taskAnswer
			if err := json.Unmarshal([]byte(body), &made); err != nil || len(made.Task.Attachments) != 1 {
				t.Fatalf("%d %s", status, body)
			}
			agent := s.Agent(alice, api)
			if text, refused := agent.Tool("memory", "save", map[string]any{"name": "memory.md", "content": "remember"}); refused {
				t.Fatal(text)
			}

			no := errors.New("not theirs")
			if err := host.MoveWorkspace(ctx, api, alice, bob, func(*gorm.DB) error { return no }); !errors.Is(err, no) {
				t.Errorf("the check says no: %v", err)
			}
			if err := host.MoveWorkspace(ctx, api, bob, alice, yes); !errors.Is(err, addon.ErrNotFound) {
				t.Errorf("another account's: %v", err)
			}
			var refusal *addon.Refusal
			if err := host.MoveWorkspace(ctx, api, alice, alice, yes); !errors.As(err, &refusal) || refusal.Status != http.StatusConflict {
				t.Errorf("to its own account: %v", err)
			}
			if len(heard) != 0 {
				t.Errorf("heard of what was refused: %v", heard)
			}

			if err := host.MoveWorkspace(ctx, api, alice, bob, yes); err != nil {
				t.Fatal(err)
			}
			if len(heard) != 1 || heard[0] != "true true true true" {
				t.Errorf("heard %v", heard)
			}
			status, body = s.Call(bob, "GET", tasks+"/"+made.Task.ID, "")
			var read taskAnswer
			if err := json.Unmarshal([]byte(body), &read); err != nil || len(read.Task.Attachments) != 1 || !strings.Contains(body, "Ship it") {
				t.Fatalf("Bob reads %d %s", status, body)
			}
			link := read.Task.Attachments[0].URL
			w := httptest.NewRecorder()
			s.ServeHTTP(w, httptest.NewRequest("GET", "http://localhost"+link[strings.Index(link, "/storage/"):], nil))
			if w.Code != http.StatusOK || w.Body.String() != "hello" {
				t.Errorf("the file's link answers %d %q", w.Code, w.Body)
			}
			if text, refused := s.Agent(bob, api).Tool("memory", "load", map[string]any{}); refused || !strings.Contains(text, "remember") {
				t.Errorf("Bob's agent reads the memory as %q, refused %v", text, refused)
			}
			if status, body := s.Call(alice, "GET", tasks+"/"+made.Task.ID, ""); status != http.StatusNotFound {
				t.Errorf("Alice still reads the task: %d %s", status, body)
			}
			if _, body := s.Call(alice, "GET", "/workspaces", ""); strings.Contains(body, b62(api)) {
				t.Errorf("Alice still has the workspace: %s", body)
			}
			r := httptest.NewRequest(http.MethodPost, "http://localhost/mcp/workspace", strings.NewReader(`{"jsonrpc":"2.0","id":99,"method":"tools/list"}`))
			r.Header.Set("Content-Type", "application/json")
			r.Header.Set("Accept", "application/json, text/event-stream")
			r.Header.Set("Authorization", "Bearer "+agent.token)
			r.Header.Set("Mcp-Session-Id", agent.session)
			w = httptest.NewRecorder()
			s.ServeHTTP(w, r)
			if w.Code == http.StatusOK {
				t.Errorf("Alice's agent is still answered: %s", w.Body)
			}
		})
	}
}
