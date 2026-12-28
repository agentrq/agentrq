// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/mustafaturan/monoflake"
	"gorm.io/gorm"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/addon/addontest"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/service/auth"
	"github.com/agentrq/agentrq/backend/internal/service/config"
)

// Two servers on one database may empty an account at once: both succeed, one
// account's rows are gone on both, and the other's stay.
func TestEmptyingOnTwoServers(t *testing.T) {
	for _, dialect := range []string{"sqlite", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			var hosts []addon.Host
			const alice, bob = int64(482467435371298817), int64(482467435371298818)
			withAddOns(t, addontest.AccountsAddOn(), addontest.SignInAddOn(), addon.AddOn{Name: "emptier", Block: "emptier", Build: func(h addon.Host) (addon.Parts, error) {
				hosts = append(hosts, h)
				return addon.Parts{}, nil
			}})
			on := func(cfg *Config) {
				yes := []byte("enabled: true\n")
				svc, err := config.Overlay(cfg.ConfigSvc, map[string][]byte{"addontest": yes, addontest.SignInAddOn().Block: yes, "emptier": yes})
				if err != nil {
					t.Fatal(err)
				}
				cfg.ConfigSvc = svc
			}
			var servers []*App
			var first config.Service
			if dialect == "postgres" {
				dsn := freshPostgres(t)
				for range 2 {
					servers = append(servers, newTestApp(t, on, onPostgres(t, dsn, map[string][]byte{}), func(cfg *Config) { first = cfg.ConfigSvc }))
				}
			} else {
				servers = append(servers, newTestApp(t, on, func(cfg *Config) { first = cfg.ConfigSvc }))
				shared := first
				servers = append(servers, newTestApp(t, on, func(cfg *Config) {
					db, err := openMigratedDatabase(shared)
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
			db := hosts[0].DB(context.Background())
			// Each account's workspaces, and many tasks, so the two overlap.
			for i, user := range []int64{alice, bob} {
				if err := testAccounts().Create(db, addon.Account{ID: user, Email: fmt.Sprintf("%d@example.com", i)}); err != nil {
					t.Fatal(err)
				}
				rows := []any{&model.Workspace{ID: int64(100 + i), UserID: user, Name: "w"}}
				for j := range 200 {
					rows = append(rows, &model.Task{ID: int64(1000*(i+1) + j), UserID: user, WorkspaceID: int64(100 + i), Title: "t"})
				}
				for _, row := range rows {
					if err := db.Create(row).Error; err != nil {
						t.Fatal(err)
					}
				}
			}
			count := func(m any, user int64) (n int64) {
				if err := db.Model(m).Where("user_id = ?", user).Count(&n).Error; err != nil {
					t.Fatal(err)
				}
				return n
			}

			var wg sync.WaitGroup
			errs := make([]error, len(hosts))
			for i, h := range hosts {
				wg.Go(func() { errs[i] = h.EmptyAccount(context.Background(), alice, func(*gorm.DB) error { return nil }) })
			}
			wg.Wait()
			for i, err := range errs {
				if err != nil {
					t.Errorf("server %d: %v", i, err)
				}
			}
			if got := [4]int64{count(&model.Workspace{}, alice), count(&model.Task{}, alice), count(&model.Workspace{}, bob), count(&model.Task{}, bob)}; got != [4]int64{0, 0, 1, 200} {
				t.Errorf("workspaces and tasks left: %v", got)
			}

			token, err := auth.NewTokenService(auth.TokenConfig{APISecret: "acp-test-secret", MCPSecret: "acp-test-secret"}).
				CreateToken(monoflake.ID(alice).String(), monoflake.ID(alice).String(), "0@example.com", "", "")
			if err != nil {
				t.Fatal(err)
			}
			for i, a := range servers {
				r := httptest.NewRequest(http.MethodGet, "http://localhost/api/v1/workspaces", nil)
				r.AddCookie(&http.Cookie{Name: "at", Value: token})
				w := httptest.NewRecorder()
				a.Handler().ServeHTTP(w, r)
				if w.Code != http.StatusOK || strings.Contains(w.Body.String(), monoflake.ID(100).String()) {
					t.Errorf("server %d answers %d %s", i, w.Code, w.Body)
				}
			}
		})
	}
}
