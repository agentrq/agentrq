// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"testing"

	"github.com/agentrq/agentrq/backend/addon"
	view "github.com/agentrq/agentrq/backend/internal/data/view/api"
	"github.com/agentrq/agentrq/backend/internal/service/auth"
	"github.com/mustafaturan/monoflake"
)

// Two channels switched at the same moment, by two saves that each carry the
// whole list and name their own switch, must both stay. On Postgres the two
// saves go to two servers of one database.
func TestTwoChannelSwitchesAtOnceBothStay(t *testing.T) {
	for name, use := range configDatabases(t) {
		t.Run(name, func(t *testing.T) {
			use(t)
			accounts, signIn := keepingAccounts(t), signingIn(t)
			a := newTestApp(t, accounts, signIn)
			servers := []*App{a, a}
			if name == "postgres" {
				servers[1] = newTestApp(t, accounts, signIn)
			}
			checkTwoChannelSwitches(t, servers)
		})
	}
}

func checkTwoChannelSwitches(t *testing.T, servers []*App) {
	if err := testAccounts().Create(servers[0].db.Conn(t.Context()), addon.Account{ID: contractUser, Email: "contract@example.com", Name: "Contract"}); err != nil {
		t.Fatal(err)
	}
	token, err := auth.NewTokenService(auth.TokenConfig{APISecret: "acp-test-secret", MCPSecret: "acp-test-secret"}).
		CreateToken(monoflake.ID(contractUser).String(), monoflake.ID(contractUser).String(), "contract@example.com", "Contract", "")
	if err != nil {
		t.Fatal(err)
	}
	send := func(a *App, method, path string, body any) *httptest.ResponseRecorder {
		raw, err := json.Marshal(body)
		if err != nil {
			t.Error(err)
		}
		r := httptest.NewRequest(method, "http://localhost/api/v1"+path, bytes.NewReader(raw))
		r.Header.Set("Content-Type", "application/json")
		r.AddCookie(&http.Cookie{Name: "at", Value: token})
		w := httptest.NewRecorder()
		a.server.(http.Handler).ServeHTTP(w, r)
		return w
	}
	created := send(servers[0], http.MethodPost, "/workspaces", map[string]any{"workspace": map[string]any{"name": "channels"}})
	if created.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", created.Code, created.Body)
	}
	id := field(t, created.Body.Bytes(), "workspace.id")
	save := func(a *App, settings map[string]any) {
		w := send(a, http.MethodPatch, "/workspaces/"+id, map[string]any{"workspace": map[string]any{"notificationSettings": settings}})
		if w.Code != http.StatusOK {
			t.Errorf("save: %d %s", w.Code, w.Body)
		}
	}
	stored := func() []string {
		var got view.GetWorkspaceResponse
		if err := json.Unmarshal(send(servers[1], http.MethodGet, "/workspaces/"+id, nil).Body.Bytes(), &got); err != nil {
			t.Fatal(err)
		}
		if got.Workspace.NotificationSettings == nil {
			return nil
		}
		channels := slices.Clone(got.Workspace.NotificationSettings.Channels)
		slices.Sort(channels)
		return channels
	}
	expect := func(what string, want ...string) {
		t.Helper()
		if got := stored(); !slices.Equal(got, want) {
			t.Fatalf("%s: channels are %q, want %q", what, got, want)
		}
	}

	// Each save's list is the one its page holds: its own switch turned, the
	// other channel as it was before the round.
	const rounds = 40
	lost := 0
	for i := range rounds {
		on := i%2 == 0
		var wg sync.WaitGroup
		for n, channel := range []string{"email", "sms"} {
			other := []string{"sms", "email"}[n]
			list := []string{}
			if !on {
				list = append(list, other)
			}
			if on {
				list = append(list, channel)
			}
			wg.Add(1)
			go func() {
				defer wg.Done()
				save(servers[n], map[string]any{"channels": list, "channelSwitches": map[string]bool{channel: on}})
			}()
		}
		wg.Wait()
		want := []string{}
		if on {
			want = []string{"email", "sms"}
		}
		if !slices.Equal(stored(), want) {
			lost++
			save(servers[0], map[string]any{"channels": want})
		}
	}
	if lost > 0 {
		t.Fatalf("a channel switch was lost in %d of %d rounds", lost, rounds)
	}

	// A page of an earlier release sends the list alone, and it is the list.
	save(servers[0], map[string]any{"channels": []string{"email"}})
	expect("a list alone", "email")

	// No switch named: the list is only what stands where none is stored.
	save(servers[0], map[string]any{"channels": []string{"sms"}, "channelSwitches": map[string]bool{}})
	expect("no switch named", "email")

	// Turning on what is on, and off what is off, changes nothing.
	save(servers[0], map[string]any{"channelSwitches": map[string]bool{"email": true, "sms": false}})
	expect("switches as they are", "email")

	save(servers[0], map[string]any{"channelSwitches": map[string]bool{"email": false}})
	expect("a switch with no list")
}
