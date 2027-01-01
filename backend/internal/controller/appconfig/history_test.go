// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package appconfig

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"gorm.io/gorm"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/agentrq/agentrq/backend/internal/service/config"
)

func loaded(t *testing.T, db *gorm.DB, yaml string, check func(config.Service) error) Controller {
	t.Helper()
	c := newTestController(t, db, testBase(t, yaml), check)
	if _, err := c.Load(context.Background()); err != nil {
		t.Fatal(err)
	}
	return c
}

func save(t *testing.T, c Controller, key, value string) {
	t.Helper()
	if _, err := c.Update(context.Background(), entity.UpdateAppConfigurationRequest{Key: key, Value: json.RawMessage(value), Reason: "why " + value, AdminID: 7}); err != nil {
		t.Fatal(err)
	}
}

func histories(t *testing.T, c Controller) *entity.AppConfigurationHistories {
	t.Helper()
	h, err := c.Histories(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return h
}

// The first config is version 1; a save keeps it as that, and makes 2.
func TestASaveKeepsTheVersionItReplaced(t *testing.T) {
	db := testDB(t)
	c := loaded(t, db, baseYAML, nil)
	if h := histories(t, c); h.CurrentVersion != 1 || len(h.Histories) != 0 {
		t.Fatalf("before a save: %+v", h)
	}
	var before []model.AppConfiguration
	db.Order("config_key").Find(&before)

	save(t, c, "smtp", `{"host":"mail2","port":587}`)
	h := histories(t, c)
	if h.CurrentVersion != 2 || len(h.Histories) != 1 {
		t.Fatalf("after a save: %+v", h)
	}
	got := h.Histories[0]
	if got.Version != 1 || got.OverriddenBy != 7 || got.OverrideReason != `why {"host":"mail2","port":587}` ||
		time.Since(got.OverriddenAt) > time.Minute || got.OverriddenAt.Location() != time.UTC {
		t.Errorf("history = %+v", got)
	}

	// The whole config as it was stored, still encrypted.
	var row model.AppConfigurationHistory
	db.First(&row)
	var blocks map[string]model.AppConfigurationHistoryBlock
	if err := json.Unmarshal(row.Val, &blocks); err != nil || len(blocks) != len(before) {
		t.Fatalf("val = %s, %v", row.Val, err)
	}
	for _, r := range before {
		if blocks[r.ConfigKey] != (model.AppConfigurationHistoryBlock{Val: r.Val, Nonce: r.Nonce}) {
			t.Errorf("%s = %+v, want %+v", r.ConfigKey, blocks[r.ConfigKey], r)
		}
	}
	if strings.Contains(string(row.Val), "mail") || strings.Contains(string(row.Val), "jwtSecret") {
		t.Errorf("val shows a setting: %s", row.Val)
	}

	// Saving the same again makes no version.
	save(t, c, "smtp", `{"port":587,"host":"mail2"}`)
	if h := histories(t, c); h.CurrentVersion != 2 {
		t.Errorf("an unchanged save made version %d", h.CurrentVersion)
	}
}

func TestTwentyFiveVersionsAreKept(t *testing.T) {
	c := loaded(t, testDB(t), baseYAML, nil)
	for i := range 27 {
		save(t, c, "smtp", fmt.Sprintf(`{"port":%d}`, i))
	}
	h := histories(t, c)
	if h.CurrentVersion != 28 || len(h.Histories) != 25 || h.Histories[0].Version != 27 || h.Histories[24].Version != 3 {
		t.Errorf("current %d, %d kept", h.CurrentVersion, len(h.Histories))
	}
}

func TestAChangesReasonIsOptionalAndFits(t *testing.T) {
	ctx := context.Background()
	c := loaded(t, testDB(t), baseYAML, nil)
	port := 0
	update := func(reason string) error {
		port++
		_, err := c.Update(ctx, entity.UpdateAppConfigurationRequest{Key: "smtp", Value: json.RawMessage(fmt.Sprintf(`{"port":%d}`, port)), Reason: reason})
		return err
	}
	rollback := func(reason string) error {
		_, err := c.Rollback(ctx, entity.RollbackAppConfigurationRequest{Version: 1, Reason: reason})
		return err
	}
	if err := update(strings.Repeat("ş", 255)); err != nil {
		t.Fatalf("a reason of 255 characters: %v", err)
	}
	if err := update(strings.Repeat("a", 256)); !isRefused(err, "the reason is too long: at most 255 characters") {
		t.Errorf("a reason of 256: %v", err)
	}
	if err := rollback(strings.Repeat("a", 245)); !isRefused(err, "the reason is too long: at most 244 characters") {
		t.Errorf("a rollback's reason of 245: %v", err)
	}
	if err := rollback(" " + strings.Repeat("ş", 244) + " "); err != nil {
		t.Fatalf("a rollback's reason of 244: %v", err)
	}
	if got := histories(t, c); got.Histories[0].OverrideReason != "[ROLLBACK] "+strings.Repeat("ş", 244) || got.CurrentVersion != 3 {
		t.Errorf("histories = %+v", got)
	}
	// Without one, the history says so: nothing, or the prefix alone.
	for _, reason := range []string{"", " \n"} {
		if err := update(reason); err != nil {
			t.Fatalf("a save for %q: %v", reason, err)
		}
		if got := histories(t, c).Histories[0].OverrideReason; got != "" {
			t.Errorf("a save for %q is kept with %q", reason, got)
		}
		if err := rollback(reason); err != nil {
			t.Fatalf("a rollback for %q: %v", reason, err)
		}
		if got := histories(t, c).Histories[0].OverrideReason; got != "[ROLLBACK]" {
			t.Errorf("a rollback for %q is kept with %q", reason, got)
		}
	}
}

func TestARollbackPutsAVersionBackAsANewOne(t *testing.T) {
	ctx := context.Background()
	db := testDB(t)
	var saved []string
	c, err := New(Params{DB: dbConn{db}, Base: testBase(t, baseYAML), Key: testKey, Check: func(config.Service) error { return nil },
		Saved: func(key string, _ config.Service) bool { saved = append(saved, key); return false }})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Load(ctx); err != nil {
		t.Fatal(err)
	}
	first := plainRows(t, db)
	save(t, c, "smtp", `{"host":"mail2"}`)
	save(t, c, "auth", `{"jwtSecret":"new"}`)
	saved = nil

	rs, err := c.Rollback(ctx, entity.RollbackAppConfigurationRequest{Version: 1, Reason: "mail is down", AdminID: 9})
	if err != nil {
		t.Fatal(err)
	}
	if got := plainRows(t, db); fmt.Sprint(got) != fmt.Sprint(first) {
		t.Errorf("the config is %v, want %v", got, first)
	}
	// For the audit trail, a secret only as set.
	if want := `{"auth":[{"field":"jwtSecret","before":"••••••••","after":"••••••••"}],"smtp":[{"field":"host","before":"mail2","after":"mail"},{"field":"port","before":null,"after":587}]}`; string(rs.Changes) != want {
		t.Errorf("Changes = %s, want %s", rs.Changes, want)
	}
	if !slices.Equal(saved, []string{"auth", "smtp"}) {
		t.Errorf("Saved was told of %v", saved)
	}
	h := histories(t, c)
	if h.CurrentVersion != 4 || h.Histories[0].Version != 3 || h.Histories[0].OverriddenBy != 9 || h.Histories[0].OverrideReason != "[ROLLBACK] mail is down" {
		t.Errorf("histories = %+v", h)
	}

	// The version rolled back from can be put back too.
	if _, err := c.Rollback(ctx, entity.RollbackAppConfigurationRequest{Version: 3, Reason: "it was not the mail"}); err != nil {
		t.Fatal(err)
	}
	if got := plainRows(t, db); got["auth"] != `{"jwtSecret":"new"}` || !strings.Contains(got["smtp"], "mail2") {
		t.Errorf("the config is %v", got)
	}
}

// A release between a version and its rollback may add and drop settings and
// blocks.
func TestARollbackKeepsTheSettingsAddedSince(t *testing.T) {
	db := testDB(t)
	old := loaded(t, db, "smtp:\n  host: mail\n  legacy: true\ngone:\n  a: 1\n", nil)
	save(t, old, "smtp", `{"host":"mail2","legacy":true}`)

	c := loaded(t, db, "smtp:\n  host: mail\n  tls: off\npano:\n  size: 1\n", nil)
	save(t, c, "smtp", `{"host":"mail3","tls":"on"}`)
	save(t, c, "pano", `{"size":2}`)
	if _, err := c.Rollback(context.Background(), entity.RollbackAppConfigurationRequest{Version: 1, Reason: "back"}); err != nil {
		t.Fatal(err)
	}
	got := plainRows(t, db)
	if got["smtp"] != `{"host":"mail","legacy":true,"tls":"on"}` || got["pano"] != `{"size":2}` || got["gone"] != `{"a":1}` {
		t.Errorf("the config is %v", got)
	}
}

func TestARollbackRefused(t *testing.T) {
	ctx := context.Background()
	rq := entity.RollbackAppConfigurationRequest{Version: 1, Reason: "back"}
	// two is a config at version 2, which differs from version 1.
	two := func(t *testing.T, base config.Service, check func(config.Service) error) (*gorm.DB, Controller) {
		db := testDB(t)
		save(t, loaded(t, db, baseYAML, nil), "smtp", `{"host":"mail2","port":587}`)
		return db, newTestController(t, db, base, check)
	}

	t.Run("a version not kept", func(t *testing.T) {
		_, c := two(t, testBase(t, baseYAML), nil)
		if _, err := c.Rollback(ctx, entity.RollbackAppConfigurationRequest{Version: 2, Reason: "back"}); !errors.Is(err, base.ErrNotFound) {
			t.Fatalf("Rollback: %v", err)
		}
	})
	t.Run("the config in use", func(t *testing.T) {
		_, c := two(t, testBase(t, baseYAML), nil)
		save(t, c, "smtp", `{"host":"mail","port":587}`)
		if _, err := c.Rollback(ctx, rq); !isRefused(err, "the config in use is already the same") {
			t.Fatalf("Rollback: %v", err)
		}
	})
	t.Run("a config Check refuses", func(t *testing.T) {
		db, c := two(t, testBase(t, baseYAML), func(config.Service) error { return errors.New("smtp.host: gone") })
		if _, err := c.Rollback(ctx, rq); !isRefused(err, "smtp.host: gone") {
			t.Fatalf("Rollback: %v", err)
		}
		if got := plainRows(t, db)["smtp"]; got != `{"host":"mail2","port":587}` {
			t.Errorf("a refused rollback was stored: %s", got)
		}
	})
	t.Run("a base it cannot read", func(t *testing.T) {
		_, c := two(t, failingConfig{testBase(t, baseYAML)}, nil)
		if _, err := c.Rollback(ctx, rq); err == nil || !strings.HasSuffix(err.Error(), ": unreadable") {
			t.Fatalf("Rollback: %v", err)
		}
	})
	t.Run("a version that is not JSON", func(t *testing.T) {
		db, c := two(t, testBase(t, baseYAML), nil)
		db.Model(&model.AppConfigurationHistory{}).Where("version = 1").Update("val", []byte("{"))
		if _, err := c.Rollback(ctx, rq); !errors.Is(err, errHistoryUnread) {
			t.Fatalf("Rollback: %v", err)
		}
	})
	t.Run("a version under another key", func(t *testing.T) {
		db, c := two(t, testBase(t, baseYAML), nil)
		db.Model(&model.AppConfigurationHistory{}).Where("version = 1").Update("val", []byte(`{"smtp":{"val":"00","nonce":"00"}}`))
		if _, err := c.Rollback(ctx, rq); !errors.Is(err, errHistoryUnread) || !strings.Contains(err.Error(), "cannot decrypt it") {
			t.Fatalf("Rollback: %v", err)
		}
	})
	t.Run("no config", func(t *testing.T) {
		db, c := two(t, testBase(t, baseYAML), nil)
		db.Migrator().DropTable(&model.AppConfiguration{})
		if _, err := c.Rollback(ctx, rq); err == nil || !strings.HasPrefix(err.Error(), "read config: ") {
			t.Fatalf("Rollback: %v", err)
		}
	})
	t.Run("no history", func(t *testing.T) {
		db, c := two(t, testBase(t, baseYAML), nil)
		db.Migrator().DropTable(&model.AppConfigurationHistory{})
		if _, err := c.Rollback(ctx, rq); err == nil {
			t.Fatal("Rollback succeeded")
		}
		if _, err := c.Histories(ctx); err == nil {
			t.Fatal("Histories succeeded")
		}
	})
	t.Run("a write the database refuses", func(t *testing.T) {
		db, c := two(t, testBase(t, baseYAML), nil)
		db.Callback().Create().Before("gorm:create").Register("refuse", func(tx *gorm.DB) { tx.AddError(errors.New("disk full")) })
		if _, err := c.Rollback(ctx, rq); err == nil || err.Error() != "disk full" {
			t.Fatalf("Rollback: %v", err)
		}
	})
}

// A save of a block stored first by a rollback's version has nothing of it now.
func TestARollbackPutsBackABlockNoLongerStored(t *testing.T) {
	db := testDB(t)
	c := loaded(t, db, baseYAML, nil)
	save(t, c, "memory", `{"maxFileSize":1}`)
	db.Where("config_key = ?", "smtp").Delete(&model.AppConfiguration{})
	if _, err := c.Rollback(context.Background(), entity.RollbackAppConfigurationRequest{Version: 1, Reason: "back"}); err != nil {
		t.Fatal(err)
	}
	if got := plainRows(t, db)["smtp"]; got != `{"host":"mail","port":587}` {
		t.Errorf("smtp = %s", got)
	}
}

// Another admin's save between the read and the write is never overwritten.
func TestASaveOnAConfigChangedMeanwhileIsRefused(t *testing.T) {
	ctx := context.Background()
	db := testDB(t)
	var meanwhile func()
	c := loaded(t, db, baseYAML, func(config.Service) error {
		if f := meanwhile; f != nil {
			meanwhile = nil
			f()
		}
		return nil
	})
	meanwhile = func() { save(t, c, "memory", `{"maxFileSize":5}`) }
	_, err := c.Update(ctx, entity.UpdateAppConfigurationRequest{Key: "smtp", Value: json.RawMessage(`{"port":1}`), Reason: "why"})
	if !isRefused(err, errChangedSince.Error()) {
		t.Fatalf("Update: %v", err)
	}
	if got := plainRows(t, db); got["memory"] != `{"maxFileSize":5}` || got["smtp"] != `{"host":"mail","port":587}` {
		t.Errorf("the config is %v", got)
	}
	if h := histories(t, c); h.CurrentVersion != 2 {
		t.Errorf("version %d", h.CurrentVersion)
	}
}

// No answer carries a secret as saved: not the list, a save's own, a refused
// one, one from an old page, the history or a rollback.
func TestNoAnswerCarriesASavedSecret(t *testing.T) {
	ctx := context.Background()
	const first, second = "first-secret-of-this-test", "second-secret-of-this-test"
	refuse := false
	c := loaded(t, testDB(t), baseYAML+"\nmirror:\n  sources: []\n", func(cfg config.Service) error {
		var smtp struct{ Host string }
		if refuse {
			return cfg.Populate("smtp", &struct{ Port []int }{})
		}
		return cfg.Populate("smtp", &smtp)
	})
	var answers []any
	keep := func(v any, err error) {
		answers = append(answers, v)
		if err != nil {
			answers = append(answers, err.Error())
		}
	}
	put := func(key, value, revision string) error {
		saved, err := c.Update(ctx, entity.UpdateAppConfigurationRequest{Key: key, Value: json.RawMessage(value), Revision: revision, Reason: "why", AdminID: 7})
		keep(saved, err)
		return err
	}
	for _, secret := range []string{first, second} {
		if err := errors.Join(
			put("smtp", `{"host":"mail","port":587,"password":"`+secret+`","relay":{"token":"`+secret+`"}}`, ""),
			put("mirror", `{"sources":[{"id":"a","password":"`+secret+`"}]}`, ""),
		); err != nil {
			t.Fatal(err)
		}
	}
	if put("smtp", `{"host":"mail2","password":"`+SecretMask+`"}`, "an-old-one") == nil {
		t.Fatal("a save from an old page went through")
	}
	refuse = true
	if put("smtp", `{"host":"mail3","password":"`+SecretMask+`"}`, "") == nil {
		t.Fatal("a refused save went through")
	}
	refuse = false
	keep(c.List(ctx))
	keep(c.Histories(ctx))
	keep(c.Rollback(ctx, entity.RollbackAppConfigurationRequest{Version: 2, Reason: "back", AdminID: 7}))
	keep(c.List(ctx))
	for _, a := range answers {
		sent, err := json.Marshal(a)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(sent), first) || strings.Contains(string(sent), second) {
			t.Errorf("an answer carries a secret: %s", sent)
		}
	}
	if all, _ := json.Marshal(answers); !strings.Contains(string(all), SecretMask) {
		t.Error("no answer says that a secret is set")
	}
}
