// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/addon"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/service/auth"
	"github.com/agentrq/agentrq/backend/internal/service/license"
	"github.com/mustafaturan/monoflake"
)

// limitedLicense is a commercial key that holds, for seats accounts.
type limitedLicense struct {
	license.Service
	seats *atomic.Int64
}

func (l limitedLicense) State(context.Context) license.State {
	return license.State{Edition: license.Commercial, Status: license.StatusOK,
		Key: &license.Key{Type: "commercial", Limits: license.Limits{MaxUsers: int(l.seats.Load())}}}
}

func (l limitedLicense) Limits(context.Context) license.Limits {
	return license.Limits{MaxUsers: int(l.seats.Load())}
}

// With one account too many every account is warned and the admin told the
// numbers. Root takes no place, and deleting an account ends the warning, at
// once on the server that deleted it.
func TestAServerWithMoreAccountsThanItsLicenseWarnsEverybody(t *testing.T) {
	for name, use := range configDatabases(t) {
		t.Run(name, func(t *testing.T) {
			use(t)
			seats := &atomic.Int64{}
			seats.Store(2)
			limited := func(cfg *Config) {
				cfg.Auth.RootAccessToken, cfg.Auth.RootLoginEnabled = testRootToken, true
				cfg.LicenseSvc = limitedLicense{license.New(license.Config{}, nil, nil), seats}
			}
			a := newTestApp(t, keepingAccounts(t), signingIn(t), limited)
			ids := []int64{contractUser, contractUser + 1, contractUser + 2}
			tokens := make([]string, len(ids))
			create := func(i int) {
				id := monoflake.ID(ids[i]).String()
				email := id + "@example.com"
				if err := testAccounts().Create(a.db.Conn(t.Context()), addon.Account{ID: ids[i], Email: email, Name: id}); err != nil {
					t.Fatal(err)
				}
				token, err := auth.NewTokenService(auth.TokenConfig{APISecret: "acp-test-secret", MCPSecret: "acp-test-secret"}).CreateToken(id, id, email, id, "")
				if err != nil {
					t.Fatal(err)
				}
				tokens[i] = token
			}
			as := func(i int, method, path, body string) (int, string) {
				rec := asRequest(a, method, path, body, cookie("at", tokens[i]))
				return rec.Code, rec.Body.String()
			}
			signIn := asRequest(a, http.MethodPost, "/auth/admin/login", `{"rootToken":"`+testRootToken+`"}`, nil)
			if signIn.Code != http.StatusOK {
				t.Fatalf("admin sign-in: %d %s", signIn.Code, signIn.Body)
			}
			admin := func() (accounts *int64) {
				t.Helper()
				rec := asRequest(a, http.MethodGet, "/admin/v1/license", "", func(r *http.Request) {
					for _, c := range signIn.Result().Cookies() {
						r.AddCookie(c)
					}
				})
				var got struct {
					Accounts *int64 `json:"accounts"`
				}
				if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || rec.Code != http.StatusOK {
					t.Fatalf("admin license: %d %s", rec.Code, rec.Body)
				}
				return got.Accounts
			}
			const tooMany = "This server has more people than its license allows."
			warned := func(i int) bool {
				t.Helper()
				status, body := as(i, http.MethodGet, "/api/v1/auth/user", "")
				if status != http.StatusOK {
					t.Fatalf("user: %d %s", status, body)
				}
				return strings.Contains(body, tooMany)
			}
			// Root signs in first: its account takes no place.
			if rec := asRequest(a, http.MethodPost, "/api/v1/auth/root/login", `{"rootToken":"`+testRootToken+`"}`, nil); rec.Code != http.StatusOK {
				t.Fatalf("root sign-in: %d %s", rec.Code, rec.Body)
			}
			create(0)
			create(1)
			if n := admin(); n == nil || *n != 2 || warned(0) || warned(1) {
				t.Fatalf("exactly at the number: admin %v, or a warning", n)
			}

			// One more, as two sign-ups for the last place may leave it.
			create(2)
			if n := admin(); *n != 3 {
				t.Fatalf("admin = %d", *n)
			}
			for i := range ids {
				if !warned(i) {
					t.Errorf("account %d is not warned", i)
				}
			}

			// A key for more people ends it, and one for fewer brings it back.
			seats.Store(3)
			if warned(0) {
				t.Error("warned under a key for all")
			}
			seats.Store(2)
			if !warned(0) {
				t.Error("not warned under a key for fewer")
			}

			// A deleted account takes no place.
			body, _ := json.Marshal(map[string]string{"confirmation": entity.AccountDeletionPhrase})
			if status, got := as(2, http.MethodDelete, "/api/v1/account", string(body)); status != http.StatusNoContent {
				t.Fatalf("delete: %d %s", status, got)
			}
			if warned(0) {
				t.Error("still warned after an account was deleted")
			}
			if n := admin(); *n != 2 {
				t.Errorf("admin = %d after the deletion", *n)
			}

			// A license that sets no number: nothing is said, or counted.
			seats.Store(0)
			if n := admin(); n != nil || warned(0) {
				t.Errorf("with no number: admin %v", n)
			}
		})
	}
}

type followed struct {
	calls atomic.Int32
	fail  atomic.Bool
}

func (f *followed) Follow(_ context.Context, key string) error {
	if key != "license" {
		return errors.New("another block: " + key)
	}
	f.calls.Add(1)
	if f.fail.Load() {
		return errors.New("down")
	}
	return nil
}

// The stored license is read again and again, through failures, until the
// server stops.
func TestFollowLicense(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	f := &followed{}
	f.fail.Store(true)
	followLicense(ctx, f, time.Millisecond)
	await := func(n int32) {
		t.Helper()
		for deadline := time.Now().Add(5 * time.Second); f.calls.Load() < n; time.Sleep(time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatalf("read %d times, want %d", f.calls.Load(), n)
			}
		}
	}
	await(3)
	f.fail.Store(false)
	await(f.calls.Load() + 3)
	cancel()
	time.Sleep(20 * time.Millisecond)
	stopped := f.calls.Load()
	time.Sleep(20 * time.Millisecond)
	if got := f.calls.Load(); got != stopped {
		t.Errorf("read %d more times after the stop", got-stopped)
	}
}
