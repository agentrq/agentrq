// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package servertest

import (
	"context"
	"errors"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"gorm.io/gorm"

	"github.com/agentrq/agentrq/backend/addon"
)

// An add-on empties an account: its work is gone and its agent refused, the
// add-on hears of it, its person still signs in, and another account keeps
// everything.
func TestAnAddOnEmptiesAnAccount(t *testing.T) {
	for _, dialect := range []string{"sqlite", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			var emptied []int64
			hears := addon.AddOn{
				Name: "emptier", Block: "emptier", Defaults: []byte("enabled: false\n"),
				Hooks: addon.Hooks{AccountEmptied: func(_ *gorm.DB, userID int64, _ time.Time) error {
					emptied = append(emptied, userID)
					return nil
				}},
				Build: func(addon.Host) (addon.Parts, error) { return addon.Parts{}, nil },
			}
			s := start(t, Options{AddOns: []addon.AddOn{hears}, Postgres: dialect == "postgres"})
			host := s.Host("emptier")

			agent := s.Agent(alice, api)
			made, refused := agent.Tool("task", "create", map[string]any{"title": "Alice's", "body": "work"})
			if refused {
				t.Fatal(made)
			}
			other := s.Agent(bob, web)
			if made, refused := other.Tool("task", "create", map[string]any{"title": "Bob's", "body": "work"}); refused {
				t.Fatal(made)
			}
			_, before := s.Call(bob, http.MethodGet, "/workspaces", "")

			counts, err := host.AccountContents(context.Background(), alice)
			if err != nil || counts["tasks"] != 1 || counts["workspaces"] == 0 {
				t.Errorf("Alice holds %v, %v", counts, err)
			}
			reopened := errors.New("opened again")
			if err := host.EmptyAccount(context.Background(), alice, func(*gorm.DB) error { return reopened }); !errors.Is(err, reopened) {
				t.Errorf("no longer due: %v", err)
			}
			if after, err := host.AccountContents(context.Background(), alice); err != nil || !maps.Equal(after, counts) {
				t.Errorf("after the look and a refusal Alice holds %v, %v, was %v", after, err, counts)
			}

			if err := host.EmptyAccount(context.Background(), alice, due); err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(emptied, []int64{alice}) {
				t.Errorf("the add-on heard of %v", emptied)
			}
			status, body := s.Call(alice, http.MethodGet, "/workspaces", "")
			if status != http.StatusOK || strings.Contains(body, b62(api)) {
				t.Errorf("Alice is answered %d %s", status, body)
			}
			if status, body := s.Call(alice, http.MethodGet, "/auth/user", ""); status != http.StatusOK || !strings.Contains(body, b62(alice)) {
				t.Errorf("Alice is no longer signed in: %d %s", status, body)
			}
			r := httptest.NewRequest(http.MethodPost, "http://localhost/mcp/workspace",
				strings.NewReader(`{"jsonrpc":"2.0","id":99,"method":"tools/list"}`))
			r.Header.Set("Content-Type", "application/json")
			r.Header.Set("Accept", "application/json, text/event-stream")
			r.Header.Set("Authorization", "Bearer "+agent.token)
			r.Header.Set("Mcp-Session-Id", agent.session)
			w := httptest.NewRecorder()
			s.ServeHTTP(w, r)
			if w.Code == http.StatusOK {
				t.Errorf("Alice's agent is still answered: %d %s", w.Code, w.Body)
			}
			if _, after := s.Call(bob, http.MethodGet, "/workspaces", ""); after != before {
				t.Errorf("Bob's workspaces changed: %s, was %s", after, before)
			}
			if text, refused := other.Tool("workspace", "get", map[string]any{}); refused || !strings.Contains(text, "web") {
				t.Errorf("Bob's agent: %v %s", refused, text)
			}

			// Again is no error, and nothing is heard twice over that matters.
			if err := host.EmptyAccount(context.Background(), alice, due); err != nil {
				t.Errorf("emptied again: %v", err)
			}
			var refusal *addon.Refusal
			if err := host.EmptyAccount(context.Background(), addon.RootAccountID, due); !errors.As(err, &refusal) {
				t.Errorf("root's: %v", err)
			}
			if err := host.EmptyAccount(context.Background(), 12345, due); !errors.Is(err, addon.ErrNotFound) {
				t.Errorf("no such account: %v", err)
			}
		})
	}
}

// due is an account that is still to be emptied.
func due(*gorm.DB) error { return nil }
