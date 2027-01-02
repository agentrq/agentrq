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
)

// An add-on moves everything of an account to another: that one has its
// workspaces and their tasks, the one it left is empty and still works, and the
// agent connected to it there is refused.
func TestAnAddOnMovesAnAccount(t *testing.T) {
	const bobsAPI = int64(4242)
	for _, onPostgres := range []bool{false, true} {
		t.Run(fmt.Sprintf("postgres=%v", onPostgres), func(t *testing.T) {
			var heard []string
			mover := addon.AddOn{
				Name: "mover", Block: "mover", Defaults: []byte("enabled: false\n"),
				Hooks: addon.Hooks{
					WorkspaceMoved: func(*gorm.DB, int64, int64, int64) error { heard = append(heard, "a workspace"); return nil },
					WorkspaceMerged: func(_ *gorm.DB, userID, workspaceID, otherID int64) error {
						heard = append(heard, fmt.Sprint(userID == bob, workspaceID == api, otherID == bobsAPI))
						return nil
					},
					AccountMoved: func(tx *gorm.DB, from, to int64) error {
						var left int64
						err := tx.Table("workspaces").Where("user_id = ?", from).Count(&left).Error
						heard = append(heard, fmt.Sprint(from == alice, to == bob, left))
						return err
					},
				},
				Build: func(addon.Host) (addon.Parts, error) { return addon.Parts{}, nil },
			}
			s := start(t, Options{AddOns: []addon.AddOn{mover}, Postgres: onPostgres})
			host, ctx := s.Host("mover"), context.Background()
			yes := func(*gorm.DB) error { return nil }
			tasks := "/workspaces/" + b62(api) + "/tasks"

			status, body := s.Call(alice, "POST", tasks, `{"task":{"createdBy":"human","assignee":"human","title":"Ship it","body":"b"}}`)
			var made taskAnswer
			if err := json.Unmarshal([]byte(body), &made); err != nil || made.Task.ID == "" {
				t.Fatalf("%d %s", status, body)
			}
			s.AddWorkspace(bobsAPI, bob, "api")
			status, body = s.Call(bob, "POST", "/workspaces/"+b62(bobsAPI)+"/tasks", `{"task":{"createdBy":"human","assignee":"human","title":"Bob's own","body":"b"}}`)
			var bobs taskAnswer
			if err := json.Unmarshal([]byte(body), &bobs); err != nil || bobs.Task.ID == "" {
				t.Fatalf("%d %s", status, body)
			}
			agent := s.Agent(alice, api)
			if text, refused := agent.Tool("memory", "save", map[string]any{"name": "memory.md", "content": "remember"}); refused {
				t.Fatal(text)
			}

			move := addon.AccountMove{FromUserID: alice, ToUserID: bob, SupervisorName: "supervisor (Acme)"}
			no := errors.New("not theirs")
			if err := host.MoveAccount(ctx, move, func(*gorm.DB) error { return no }); !errors.Is(err, no) {
				t.Errorf("the check says no: %v", err)
			}
			var refusal *addon.Refusal
			if err := host.MoveAccount(ctx, addon.AccountMove{FromUserID: alice, ToUserID: alice}, yes); !errors.As(err, &refusal) || refusal.Status != http.StatusConflict {
				t.Errorf("to itself: %v", err)
			}
			if got, err := host.AccountMove(ctx, alice); err != nil || got.State != addon.AccountMoveNone || len(heard) != 0 {
				t.Errorf("after what was refused it is %+v: %v, and heard %v", got, err, heard)
			}

			// Both have a workspace of one name, so the person is to see that first.
			if err := host.MoveAccount(ctx, move, yes); !errors.As(err, &refusal) || refusal.Status != http.StatusConflict {
				t.Errorf("with a merge nobody saw: %v", err)
			}
			merges, err := host.AccountMerges(ctx, move)
			if err != nil || len(merges) != 1 || merges[0] != (addon.WorkspaceMerge{WorkspaceID: api, OtherID: bobsAPI, Name: "api"}) {
				t.Fatalf("the merges are %+v: %v", merges, err)
			}
			move.Merges = merges
			if err := host.MoveAccount(ctx, move, yes); err != nil {
				t.Fatal(err)
			}
			// Gone once every row has followed.
			for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(20 * time.Millisecond) {
				got, err := host.AccountMove(ctx, alice)
				if err != nil || got.State == addon.AccountMoveFailed || time.Now().After(deadline) {
					t.Fatalf("the move is %+v: %v", got, err)
				}
				if got.State == addon.AccountMoveNone {
					break
				}
			}
			if len(heard) != 2 || heard[0] != "true true 0" || heard[1] != "true true true" {
				t.Errorf("heard %v", heard)
			}
			if status, body := s.Call(bob, "GET", tasks+"/"+bobs.Task.ID, ""); status != http.StatusOK || !strings.Contains(body, "Bob's own") {
				t.Errorf("Bob reads a task of Bob's in the merged workspace as %d %s", status, body)
			}
			if status, body := s.Call(bob, "GET", "/workspaces/"+b62(bobsAPI), ""); status != http.StatusOK || !strings.Contains(body, b62(api)) {
				t.Errorf("the link to the one that is gone answers %d %s", status, body)
			}
			if resets, err := host.WorkspaceIDResets(ctx, time.Time{}); err != nil || len(resets) != 1 || resets[0].OldID != bobsAPI || resets[0].NewID != api || resets[0].UserID != bob {
				t.Errorf("the id resets are %+v: %v", resets, err)
			}
			if status, body := s.Call(bob, "GET", tasks+"/"+made.Task.ID, ""); status != http.StatusOK || !strings.Contains(body, "Ship it") {
				t.Errorf("Bob reads %d %s", status, body)
			}
			if text, refused := s.Agent(bob, api).Tool("memory", "load", map[string]any{}); refused || !strings.Contains(text, "remember") {
				t.Errorf("Bob's agent reads the memory as %q, refused %v", text, refused)
			}
			if status, body := s.Call(alice, "GET", tasks+"/"+made.Task.ID, ""); status != http.StatusNotFound {
				t.Errorf("Alice still reads the task: %d %s", status, body)
			}
			if status, body := s.Call(alice, "GET", "/workspaces", ""); status != http.StatusOK || strings.Contains(body, b62(api)) {
				t.Errorf("Alice's workspaces: %d %s", status, body)
			}
			if status, body := s.Call(alice, "POST", "/workspaces", `{"workspace":{"name":"anew"}}`); status >= 300 {
				t.Errorf("Alice cannot start anew: %d %s", status, body)
			}
			if status := stillAnswered(s, agent); status != http.StatusUnauthorized {
				t.Errorf("Alice's agent is answered %d", status)
			}
		})
	}
}

// stillAnswered is what s answers an agent that connected before.
func stillAnswered(s *Server, agent *Agent) int {
	r := httptest.NewRequest(http.MethodPost, "http://localhost/mcp/workspace", strings.NewReader(`{"jsonrpc":"2.0","id":99,"method":"tools/list"}`))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Accept", "application/json, text/event-stream")
	r.Header.Set("Authorization", "Bearer "+agent.token)
	r.Header.Set("Mcp-Session-Id", agent.session)
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	return w.Code
}
