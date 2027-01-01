// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/internal/service/auth"
	"github.com/agentrq/agentrq/backend/internal/service/config"
)

// An account opened through one server is open on every server on the
// database within seconds, well before the 30 at which each reads the list.
func TestOpeningReachesEveryServer(t *testing.T) {
	for _, dialect := range []string{"sqlite", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			var (
				mu     sync.Mutex
				closed []int64
				hosts  []addon.Host
			)
			const alice = int64(482467435371298817)
			withAddOns(t, addon.AddOn{Name: "closer", Block: "closer", Build: func(h addon.Host) (addon.Parts, error) {
				hosts = append(hosts, h)
				return addon.Parts{ClosedAccounts: &addon.ClosedAccounts{
					List: func(context.Context) ([]int64, error) {
						mu.Lock()
						defer mu.Unlock()
						return closed, nil
					},
					Pages: []string{"/billing"}, Message: "closed",
				}}, nil
			}})
			// Without an add-on that signs people in, only root's session holds.
			signIn := signingIn(t)
			on := func(cfg *Config) {
				signIn(cfg)
				svc, err := config.Overlay(cfg.ConfigSvc, map[string][]byte{"closer": []byte("enabled: true\n")})
				if err != nil {
					t.Fatal(err)
				}
				cfg.ConfigSvc = svc
			}
			var servers []*App
			if dialect == "postgres" {
				dsn := freshPostgres(t)
				for range 2 {
					servers = append(servers, newTestApp(t, on, onPostgres(t, dsn, map[string][]byte{})))
				}
			} else {
				var first config.Service
				servers = append(servers, newTestApp(t, on, func(cfg *Config) { first = cfg.ConfigSvc }))
				servers = append(servers, newTestApp(t, on, func(cfg *Config) {
					db, err := openMigratedDatabase(first)
					if err != nil {
						t.Fatal(err)
					}
					t.Cleanup(func() { db.Close(context.Background()) })
					cfg.DB = db
				}))
			}
			if len(hosts) != 2 {
				t.Fatalf("built %d times", len(hosts))
			}

			token, err := auth.NewTokenService(auth.TokenConfig{APISecret: "acp-test-secret", MCPSecret: "acp-test-secret"}).
				CreateToken(monoflake.ID(alice).String(), monoflake.ID(alice).String(), "a@example.com", "A", "")
			if err != nil {
				t.Fatal(err)
			}
			status := func(a *App) int {
				r := httptest.NewRequest(http.MethodGet, "http://localhost/api/v1/workspaces", nil)
				r.AddCookie(&http.Cookie{Name: "at", Value: token})
				w := httptest.NewRecorder()
				a.Handler().ServeHTTP(w, r)
				return w.Code
			}
			// set changes the list and tells the first server alone, then waits
			// for both to answer want.
			set := func(ids []int64, want int) {
				t.Helper()
				mu.Lock()
				closed = ids
				mu.Unlock()
				if err := hosts[0].ClosedAccountsChanged(context.Background()); err != nil {
					t.Fatal(err)
				}
				for i, a := range servers {
					for until := time.Now().Add(10 * time.Second); status(a) != want; time.Sleep(50 * time.Millisecond) {
						if time.Now().After(until) {
							t.Fatalf("server %d answers %d after 10s, want %d", i, status(a), want)
						}
					}
				}
			}
			set([]int64{alice}, http.StatusForbidden)
			set(nil, http.StatusOK)
		})
	}
}
