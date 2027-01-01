// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package appconfig

import (
	"context"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"unsafe"

	"gorm.io/gorm"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/service/config"
)

const waitYAML = `
app:
  baseUrl: http://localhost:3000
  port: 3000
license:
  edition: agplv3
smtp:
  enabled: false
  host: mail
  password: ` + waitPassword + `
  from:
  relay:
    host: a
    token:
regions:
  list: []
`

const waitPassword = "hunter2-of-this-test"

// server is a process on db that has started, with its answers on p.
func server(t *testing.T, db *gorm.DB, p Params) Controller {
	t.Helper()
	p.DB, p.Base, p.Key = dbConn{db}, testBase(t, waitYAML), testKey
	p.Check = func(config.Service) error { return nil }
	c, err := New(p)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Load(context.Background()); err != nil {
		t.Fatal(err)
	}
	return c
}

// waits is what c says waits for its restart, by block, where anything does.
func waits(t *testing.T, c Controller) map[string][]string {
	t.Helper()
	list, err := c.List(context.Background())
	if err != nil || len(list) == 0 {
		t.Fatalf("List = %d blocks, %v", len(list), err)
	}
	out := map[string][]string{}
	for _, b := range list {
		if b.WaitsForRestart == nil {
			t.Fatalf("%s does not say", b.Key)
		}
		if len(b.WaitsForRestart) > 0 {
			out[b.Key] = b.WaitsForRestart
		}
	}
	return out
}

func wantWaits(t *testing.T, when string, c Controller, want map[string][]string) {
	t.Helper()
	if got := waits(t, c); !reflect.DeepEqual(got, want) {
		t.Errorf("%s: waits = %v, want %v", when, got, want)
	}
}

func TestASavedSettingWaitsForTheRestart(t *testing.T) {
	db := testDB(t)
	c := server(t, db, Params{})
	wantWaits(t, "at the start", c, map[string][]string{})

	save(t, c, "smtp", `{"enabled":true,"host":"mail2","password":"another-secret","from":"","relay":{"host":"b","token":""}}`)
	save(t, c, "regions", `{"list":[{"id":"eu","name":"Europe"}]}`)
	// from and relay.token went from null to "", which read the same.
	want := map[string][]string{"smtp": {"enabled", "host", "password", "relay.host"}, "regions": {"list"}}
	wantWaits(t, "after two saves", c, want)
	if all := fmt.Sprint(waits(t, c)); strings.Contains(all, waitPassword) || strings.Contains(all, "another-secret") || strings.Contains(all, SecretMask) {
		t.Errorf("a value is among the names: %s", all)
	}

	// The save's own answer says it too, and a setting put back waits no more.
	got, err := c.Update(context.Background(), entity.UpdateAppConfigurationRequest{Key: "smtp", Reason: "why",
		Value: []byte(`{"enabled":false,"host":"mail","password":"` + waitPassword + `","from":null,"relay":{"host":"b","token":null}}`)})
	if err != nil || !reflect.DeepEqual(got.WaitsForRestart, []string{"relay.host"}) {
		t.Fatalf("Update = %+v, %v", got, err)
	}

	if _, err := c.Rollback(context.Background(), entity.RollbackAppConfigurationRequest{Version: 1, Reason: "back"}); err != nil {
		t.Fatal(err)
	}
	wantWaits(t, "rolled back to what it started with", c, map[string][]string{})
}

// Each server on one database answers for itself.
func TestEachServerSaysWhatItWaitsFor(t *testing.T) {
	db := testDB(t)
	one, two := server(t, db, Params{}), server(t, db, Params{})
	save(t, one, "smtp", `{"enabled":false,"host":"mail2","password":"`+SecretMask+`","relay":{"host":"a"}}`)
	want := map[string][]string{"smtp": {"host"}}
	wantWaits(t, "the one that saved", one, want)
	wantWaits(t, "the other", two, want)

	one = server(t, db, Params{})
	wantWaits(t, "the one restarted", one, map[string][]string{})
	wantWaits(t, "the other, still running", two, want)
}

func TestABlockPutInUseAtOnceDoesNotWait(t *testing.T) {
	db := testDB(t)
	at := func(key string, _ config.Service) bool { return key == "license" }
	one, two := server(t, db, Params{Saved: at}), server(t, db, Params{Saved: at})
	save(t, one, "license", `{"edition":"commercial"}`)
	save(t, one, "smtp", `{"enabled":false,"host":"mail2","password":"`+SecretMask+`","relay":{"host":"a"}}`)
	wantWaits(t, "the server that took it", one, map[string][]string{"smtp": {"host"}})
	wantWaits(t, "another, which was not told", two, map[string][]string{"license": {"edition"}, "smtp": {"host"}})

	if _, err := one.Rollback(context.Background(), entity.RollbackAppConfigurationRequest{Version: 1, Reason: "back"}); err != nil {
		t.Fatal(err)
	}
	wantWaits(t, "rolled back at once too", one, map[string][]string{})
}

// A block's name comes in the memory of its request, which the next one gets.
func TestABlockInUseIsKnownPastItsRequest(t *testing.T) {
	c := server(t, testDB(t), Params{Saved: func(string, config.Service) bool { return true }})
	name := []byte("license")
	if _, err := c.Update(context.Background(), entity.UpdateAppConfigurationRequest{Key: unsafe.String(&name[0], len(name)), Value: []byte(`{"edition":"commercial"}`)}); err != nil {
		t.Fatal(err)
	}
	copy(name, "another")
	wantWaits(t, "after another request", c, map[string][]string{})
}

// An add-on its env var holds on is on whatever another server stores.
func TestASwitchAnEnvVarHoldsOnDoesNotWait(t *testing.T) {
	db := testDB(t)
	held := server(t, db, Params{AddOns: map[string]entity.AppConfigurationAddOn{"smtp": {Name: "mail", EnabledEnv: "AGENTRQ_MAIL_ENABLED"}}})
	other := server(t, db, Params{})
	save(t, other, "smtp", `{"enabled":true,"host":"mail2","password":"`+SecretMask+`","relay":{"host":"a"}}`)
	wantWaits(t, "the one held on", held, map[string][]string{"smtp": {"host"}})
	wantWaits(t, "the other", other, map[string][]string{"smtp": {"enabled", "host"}})
}

// In a region the page is sent a base URL left at its default as "", and sends
// it back so: the same address, spelled in another way.
func TestADefaultBaseURLDoesNotWait(t *testing.T) {
	regional := func(cfg config.Service) (string, bool) {
		var app struct {
			BaseURL string `yaml:"baseUrl"`
		}
		_ = cfg.Populate("app", &app)
		return "https://west.app.example", app.BaseURL == "" || app.BaseURL == "http://localhost:3000"
	}
	c := server(t, testDB(t), Params{DefaultBaseURL: regional})
	save(t, c, "app", `{"baseUrl":"","port":3001}`)
	wantWaits(t, "left at the default", c, map[string][]string{"app": {"port"}})
	save(t, c, "app", `{"baseUrl":"https://my.example","port":3000}`)
	wantWaits(t, "set", c, map[string][]string{"app": {"baseUrl"}})
	// Without regions "" is the server's own port, which the default may not be.
	noRegions := func(cfg config.Service) (string, bool) { _, inUse := regional(cfg); return "", inUse }
	for name, p := range map[string]Params{"no regions": {DefaultBaseURL: noRegions}, "no function": {}} {
		c = server(t, testDB(t), p)
		save(t, c, "app", `{"baseUrl":"","port":3000}`)
		wantWaits(t, "emptied, "+name, c, map[string][]string{"app": {"baseUrl"}})
	}
}

// A setting a save leaves out is yaml's, so it is compared as that.
func TestASettingLeftOutIsYamls(t *testing.T) {
	c := server(t, testDB(t), Params{})
	save(t, c, "smtp", `{"host":"mail2"}`)
	wantWaits(t, "the rest left out", c, map[string][]string{"smtp": {"host"}})

	db := testDB(t)
	save(t, server(t, db, Params{}), "smtp", `{"host":"mine"}`)
	c = server(t, db, Params{})
	save(t, c, "smtp", `{}`)
	wantWaits(t, "back to yaml's", c, map[string][]string{"smtp": {"host"}})
}

// A command that only reads the config runs with none of it.
func TestNothingIsSaidOfAConfigNotLoaded(t *testing.T) {
	db := testDB(t)
	server(t, db, Params{})
	c, err := New(Params{DB: dbConn{db}, Base: testBase(t, waitYAML), Key: testKey, Check: func(config.Service) error { return nil }, Saved: func(string, config.Service) bool { return true }})
	if err != nil {
		t.Fatal(err)
	}
	got, err := c.Update(context.Background(), entity.UpdateAppConfigurationRequest{Key: "license", Reason: "why", Value: []byte(`{"edition":"commercial"}`)})
	if err != nil || got.WaitsForRestart != nil {
		t.Fatalf("Update = %+v, %v", got, err)
	}
}
