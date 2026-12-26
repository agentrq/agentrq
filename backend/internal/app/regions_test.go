// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	regionctrl "github.com/agentrq/agentrq/backend/internal/controller/region"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/service/region"
)

// The list is stored and the own region never is; once the server has
// accounts, neither a start nor a save takes another region.
func TestRegionsAcrossStarts(t *testing.T) {
	for name, useDB := range configDatabases(t) {
		t.Run(name, func(t *testing.T) {
			setConfigEnv(t)
			useDB(t)
			ctx := context.Background()
			start := func(own string) (Config, error) {
				t.Helper()
				t.Setenv("AGENTRQ_REGION", own)
				t.Setenv("AGENTRQ_REGION_HOME", "true")
				return Load(bundledConfig(t))
			}
			save := func(cfg Config, list string) error {
				_, err := cfg.AppConfig.Update(ctx, entity.UpdateAppConfigurationRequest{Reason: "why", Key: "regions", Value: json.RawMessage(`{"current":"hack","list":` + list + `}`)})
				return err
			}
			mustStart := func(own string) Config {
				t.Helper()
				cfg, err := start(own)
				if err != nil {
					t.Fatal(err)
				}
				// As the server does once it listens.
				if err := recordRegion(ctx, cfg.RegionCtrl)(); err != nil {
					t.Fatal(err)
				}
				return cfg
			}
			const both = `[{"id":"us","name":"United States"},{"id":"eu","name":"Europe"}]`

			// No own region: a list is refused, and everything else saves.
			cfg := mustStart("")
			if err := save(cfg, both); err == nil || !strings.Contains(err.Error(), "set AGENTRQ_REGION") {
				t.Fatalf("a list with no own region: %v", err)
			}
			if err := save(cfg, `[]`); err != nil {
				t.Fatalf("no regions: %v", err)
			}
			cfg.DB.Close(ctx)

			cfg = mustStart("us")
			if got := cfg.RegionCtrl.Regions(); got.Current != "" || len(got.List) != 0 {
				t.Fatalf("regions before any is listed: %+v", got)
			}
			if err := save(cfg, both); err != nil {
				t.Fatal(err)
			}
			cfg.DB.Close(ctx)

			cfg = mustStart("us")
			if cfg.Regions.Current != "us" || !cfg.Regions.Home {
				t.Fatalf("the own region: %+v", cfg.Regions)
			}
			want := entity.Regions{Current: "us", List: []entity.Region{{ID: "us", Name: "United States"}, {ID: "eu", Name: "Europe"}}}
			if got := cfg.RegionCtrl.Regions(); !reflect.DeepEqual(got, want) {
				t.Fatalf("Regions = %+v", got)
			}
			if err := save(cfg, `[{"id":"eu","name":"Europe"}]`); err == nil || !strings.Contains(err.Error(), region.ErrNotListed.Error()) {
				t.Fatalf("a list without the own region: %v", err)
			}
			cfg.DB.Close(ctx)

			// A start that failed before it listened fixes nothing.
			cfg, err := start("eu")
			if err != nil {
				t.Fatal(err)
			}
			var row model.ServerRegion
			if err := cfg.DB.Conn(ctx).First(&row).Error; err != nil || row.RegionID != "us" {
				t.Fatalf("recorded %q (%v) before the server listened, want us", row.RegionID, err)
			}
			cfg.DB.Close(ctx)

			// No accounts yet: the region may still change.
			cfg = mustStart("eu")
			if err := cfg.DB.Conn(ctx).Create(&model.User{ID: 11, Email: "a@example.com"}).Error; err != nil {
				t.Fatal(err)
			}
			cfg.DB.Close(ctx)
			if _, err := start("us"); !errors.Is(err, regionctrl.ErrChanged) {
				t.Fatalf("another region with accounts: %v", err)
			}

			// Listing none turns regions off; listing them again under
			// another region is refused at the save.
			cfg = mustStart("eu")
			if err := save(cfg, `[]`); err != nil {
				t.Fatal(err)
			}
			cfg.DB.Close(ctx)
			cfg = mustStart("us")
			defer cfg.DB.Close(ctx)
			if err := save(cfg, both); err == nil || !strings.Contains(err.Error(), regionctrl.ErrChanged.Error()) {
				t.Fatalf("a save under another region with accounts: %v", err)
			}
			if _, err := cfg.AppConfig.Update(ctx, entity.UpdateAppConfigurationRequest{Reason: "why", Key: "memory", Value: json.RawMessage(`{"maxFileSize":-1}`)}); err == nil {
				t.Fatal("a block the server could not start with was saved")
			}
		})
	}
}

// The regions reach the login page through the whole server.
func TestAuthConfigTellsTheRegions(t *testing.T) {
	a := newTestApp(t, func(c *Config) { c.RegionCtrl = startedRegions(t) })
	rec := httptest.NewRecorder()
	a.server.(http.Handler).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "http://localhost/api/v1/auth/config", nil))
	if body := rec.Body.String(); !strings.Contains(body, `"regions":[{"id":"us","name":"United States","appUrl":"`) || !strings.Contains(body, `"region":"us"`) {
		t.Fatalf("auth config = %s", body)
	}
}

// The region is recorded by the server itself, once it listens.
func TestTheServerRecordsItsRegionOnceItListens(t *testing.T) {
	recorded := make(memoryRegions, 1)
	a := newTestApp(t, func(c *Config) {
		c.App.Port = 0
		c.RegionCtrl = startRegions(t, recorded)
	})
	if len(recorded) != 0 {
		t.Fatal("recorded before the server listened")
	}
	go func() { _ = a.Run() }()
	select {
	case id := <-recorded:
		if id != "us" {
			t.Fatalf("recorded %q", id)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the region was never recorded")
	}
}

// memoryRegions receives each region recorded.
type memoryRegions chan string

func (memoryRegions) Recorded(context.Context) (string, error)    { return "", nil }
func (m memoryRegions) Record(_ context.Context, id string) error { m <- id; return nil }
func (memoryRegions) HasAccounts(context.Context) (bool, error)   { return false, nil }

func startedRegions(t *testing.T) regionctrl.Controller {
	t.Helper()
	return startRegions(t, make(memoryRegions, 1))
}

func startRegions(t *testing.T, store memoryRegions) regionctrl.Controller {
	t.Helper()
	c := regionctrl.New(store)
	if err := c.Start(context.Background(), region.Config{Current: "us", List: []region.Region{{ID: "us", Name: "United States"}}}); err != nil {
		t.Fatal(err)
	}
	return c
}

// Google is offered, and its sign-in started, only when the server has a
// client for it: without one Google could only refuse the person.
func TestGoogleSignInNeedsItsClient(t *testing.T) {
	for clientID, want := range map[string]struct {
		enabled bool
		status  int
	}{"": {false, http.StatusForbidden}, "g-client": {true, http.StatusFound}} {
		a := newTestApp(t, func(c *Config) {
			c.Auth.Google.ClientID = clientID
			c.Auth.RootAccessToken = ""
		})
		get := func(path string) *httptest.ResponseRecorder {
			rec := httptest.NewRecorder()
			a.server.(http.Handler).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "http://localhost/api/v1"+path, nil))
			return rec
		}
		var config struct {
			GoogleLoginEnabled bool `json:"googleLoginEnabled"`
		}
		if err := json.Unmarshal(get("/auth/config").Body.Bytes(), &config); err != nil {
			t.Fatal(err)
		}
		if config.GoogleLoginEnabled != want.enabled {
			t.Errorf("client %q: googleLoginEnabled = %v", clientID, config.GoogleLoginEnabled)
		}
		rec := get("/auth/google/login")
		if rec.Code != want.status {
			t.Errorf("client %q: sign-in status = %d, want %d", clientID, rec.Code, want.status)
		}
		if loc := rec.Header().Get("Location"); (loc != "") != want.enabled || (want.enabled && !strings.Contains(loc, "client_id=g-client")) {
			t.Errorf("client %q: sign-in sent to %q", clientID, loc)
		}
	}
}
