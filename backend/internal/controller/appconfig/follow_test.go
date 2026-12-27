// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package appconfig

import (
	"context"
	"encoding/json"
	"slices"
	"testing"
	"time"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/service/config"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// A block another server on the database saved is put in use here, once, and
// no longer waits for a restart.
func TestFollowTakesWhatAnotherServerSaved(t *testing.T) {
	db := testDB(t)
	base := testBase(t, baseYAML+"license:\n  edition: \"\"\n  key: \"\"\n")
	ctx := context.Background()
	var told []string
	here, err := New(Params{DB: dbConn{db}, Base: base, Key: testKey, Check: func(config.Service) error { return nil },
		Saved: func(key string, next config.Service) bool {
			var got struct {
				Key string `yaml:"key"`
			}
			_ = next.Populate(key, &got)
			told = append(told, key+"="+got.Key)
			return true
		}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := here.Load(ctx); err != nil {
		t.Fatal(err)
	}
	there := newTestController(t, db, base, nil)
	follow := func() {
		t.Helper()
		if err := here.Follow(ctx, "license"); err != nil {
			t.Fatal(err)
		}
	}
	follow()
	if len(told) != 0 {
		t.Fatalf("told of nothing new: %v", told)
	}
	if _, err := there.Update(ctx, entity.UpdateAppConfigurationRequest{Key: "license", Value: json.RawMessage(`{"edition":"commercial","key":"k2"}`)}); err != nil {
		t.Fatal(err)
	}
	follow()
	follow()
	if len(told) != 1 || told[0] != "license=k2" {
		t.Fatalf("told = %v", told)
	}
	if waiting := here.(*controller).waiting("license", mustStored(t, here)); len(waiting) != 0 {
		t.Errorf("still waits for a restart: %v", waiting)
	}

	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	_ = sqlDB.Close()
	if err := here.Follow(ctx, "license"); err == nil {
		t.Fatal("no error without a database")
	}
}

func mustStored(t *testing.T, c Controller) config.Service {
	t.Helper()
	cfg, err := c.Stored(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

// What was read before a save here was put in use is not put back over it.
func TestFollowLeavesASaveMadeHereMeanwhile(t *testing.T) {
	db := testDB(t)
	base := testBase(t, baseYAML+"license:\n  edition: \"\"\n  key: \"\"\n")
	ctx := context.Background()
	var told int
	here, err := New(Params{DB: dbConn{db}, Base: base, Key: testKey, Check: func(config.Service) error { return nil },
		Saved: func(string, config.Service) bool { told++; return true }})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := here.Load(ctx); err != nil {
		t.Fatal(err)
	}
	save := func(c Controller, key string) {
		t.Helper()
		if _, err := c.Update(ctx, entity.UpdateAppConfigurationRequest{Key: "license", Value: json.RawMessage(`{"edition":"commercial","key":"` + key + `"}`)}); err != nil {
			t.Fatal(err)
		}
	}
	save(newTestController(t, db, base, nil), "there")
	// A save here lands while Follow is reading.
	during := true
	if err := db.Callback().Query().After("gorm:query").Register("test:save_meanwhile", func(*gorm.DB) {
		if during {
			during = false
			here.(*controller).tellSaved("smtp", mustStored(t, here))
		}
	}); err != nil {
		t.Fatal(err)
	}
	told = 0
	if err := here.Follow(ctx, "license"); err != nil || told != 1 {
		t.Fatalf("told %d times, %v", told, err)
	}
	// The next read takes it.
	if err := here.Follow(ctx, "license"); err != nil || told != 2 {
		t.Fatalf("told %d times, %v", told, err)
	}
}

// A build with add-ons takes a save only in part, so the block in use stays.
// A save back to the starting key must still reach the other servers, and one
// save is handed over once.
func TestFollowWhereASaveIsTakenInPart(t *testing.T) {
	db := testDB(t)
	base := testBase(t, baseYAML+"license:\n  edition: commercial\n  key: first\n")
	ctx := context.Background()
	var told []string
	here, err := New(Params{DB: dbConn{db}, Base: base, Key: testKey, Check: func(config.Service) error { return nil },
		Saved: func(_ string, next config.Service) bool {
			var block struct{ Key string }
			_ = next.Populate("license", &block)
			told = append(told, block.Key)
			return false
		}})
	if err != nil {
		t.Fatal(err)
	}
	// Before Load there is nothing to compare with.
	if err := here.Follow(ctx, "license"); err != nil || len(told) != 0 {
		t.Fatalf("handed over %q, %v", told, err)
	}
	if _, err := here.Load(ctx); err != nil {
		t.Fatal(err)
	}
	there := newTestController(t, db, base, nil)
	follow := func() {
		t.Helper()
		if err := here.Follow(ctx, "license"); err != nil {
			t.Fatal(err)
		}
	}
	follow() // nothing new yet
	for _, key := range []string{"second", "first"} {
		if _, err := there.Update(ctx, entity.UpdateAppConfigurationRequest{Key: "license", Value: json.RawMessage(`{"edition":"commercial","key":"` + key + `"}`)}); err != nil {
			t.Fatal(err)
		}
		follow()
		follow()
	}
	if !slices.Equal(told, []string{"second", "first"}) {
		t.Fatalf("handed over %q", told)
	}
	// A database that is away changes nothing: the key last got holds. The
	// read is not logged, as it would be every few seconds.
	failed := &failedQueries{Interface: logger.Discard}
	db.Logger = failed
	if err := db.Migrator().RenameTable(&model.AppConfiguration{}, "gone"); err != nil {
		t.Fatal(err)
	}
	if err := here.Follow(ctx, "license"); err == nil || len(told) != 2 {
		t.Fatalf("handed over %q, %v", told, err)
	}
	if failed.n != 0 {
		t.Errorf("%d queries logged", failed.n)
	}
	if _, err := here.Stored(ctx); err == nil || failed.n != 1 {
		t.Errorf("another read: %d logged, %v", failed.n, err)
	}
}

// failedQueries counts the failed queries GORM is given to log.
type failedQueries struct {
	logger.Interface
	n int
}

func (f *failedQueries) Trace(_ context.Context, _ time.Time, _ func() (string, int64), err error) {
	if err != nil {
		f.n++
	}
}
