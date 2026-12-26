// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package appconfig

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/rs/zerolog"
	zlog "github.com/rs/zerolog/log"
	"gorm.io/gorm"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/service/config"
)

const (
	withGoogle = `
auth:
  secretsEncryptionKey: key
  google:
    clientId: yaml
    clientSecret: null
`
	withoutGoogle = `
auth:
  secretsEncryptionKey: key
`
	authnBlock = `
authn:
  enabled: false
  google:
    clientId: env
    clientSecret: null
`
)

var adoptGoogle = Adoption{FromBlock: "auth", From: []string{"google"}, Block: "authn", To: []string{"google"}}

func adopting(t *testing.T, db *gorm.DB, yaml string, adopts ...Adoption) Controller {
	t.Helper()
	c, err := New(Params{DB: dbConn{db}, Base: testBase(t, yaml), Key: testKey, Check: func(config.Service) error { return nil }, Adopts: adopts})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func mustLoad(t *testing.T, c Controller) {
	t.Helper()
	if _, err := c.Load(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func mustSave(t *testing.T, c Controller, key, value string) {
	t.Helper()
	if _, err := c.Update(context.Background(), entity.UpdateAppConfigurationRequest{Reason: "why", Key: key, Value: json.RawMessage(value)}); err != nil {
		t.Fatal(err)
	}
}

// A setting an admin changed in the add-on's block is kept, before the
// add-on was ever on; one only saved again, "" where null was, still follows.
func TestAnEditedSettingStopsFollowing(t *testing.T) {
	for name, tc := range map[string]struct{ authn, want string }{
		"saved as it was": {`{"enabled":true,"google":{"clientId":"yaml","clientSecret":""}}`, `"clientId":"next"`},
		"edited":          {`{"enabled":true,"google":{"clientId":"mine","clientSecret":""}}`, `"clientId":"mine"`},
		"its secret":      {`{"enabled":true,"google":{"clientId":"yaml","clientSecret":"s"}}`, `"clientId":"yaml","clientSecret":"s"`},
	} {
		t.Run(name, func(t *testing.T) {
			db := testDB(t)
			c := adopting(t, db, withGoogle+authnBlock, adoptGoogle)
			mustLoad(t, c)
			mustSave(t, c, "authn", tc.authn)
			mustSave(t, c, "auth", `{"google":{"clientId":"next","clientSecret":"n"}}`)
			mustLoad(t, c)
			if got := plainRows(t, db)["authn"]; !strings.Contains(got, tc.want) || !strings.Contains(got, `"enabled":true`) {
				t.Errorf("authn = %s, want %s", got, tc.want)
			}
		})
	}
}

// An add-on that had the setting before it adopted one keeps what an admin
// saved there, and takes over what is still yaml's.
func TestAnAdoptionAddedToABlockAlreadyStored(t *testing.T) {
	for saved, want := range map[string]string{
		`{"enabled":true,"google":{"clientId":"env","clientSecret":null}}`:  `"clientId":"yaml"`,
		`{"enabled":true,"google":{"clientId":"mine","clientSecret":null}}`: `"clientId":"mine"`,
	} {
		db := testDB(t)
		before := adopting(t, db, withGoogle+authnBlock)
		mustLoad(t, before)
		mustSave(t, before, "authn", saved)
		mustLoad(t, adopting(t, db, withGoogle+authnBlock, adoptGoogle))
		if got := plainRows(t, db)["authn"]; !strings.Contains(got, want) {
			t.Errorf("authn = %s, want %s", got, want)
		}
	}
}

// Once the add-on has been on, only a setting it adopts since then is taken
// over; and recording that again writes nothing.
func TestAnAdoptionIsOwnedSettingBySetting(t *testing.T) {
	ctx := context.Background()
	db := testDB(t)
	c := adopting(t, db, withGoogle+authnBlock, adoptGoogle)
	mustLoad(t, c)
	for range 2 {
		if err := c.AddOnsOn(ctx, []string{"other", "authn"}); err != nil {
			t.Fatal(err)
		}
		// The copy, a secret among it, is gone once it tells nothing.
		if got := plainRows(t, db)[adoptedKey]; got != `{"authn":{"":{"own":true},"google":{"own":true}},"other":{"":{"own":true}}}` {
			t.Fatalf("adopted = %s", got)
		}
	}
	mustSave(t, c, "auth", `{"google":{"clientId":"next"}}`)
	more := Adoption{FromBlock: "auth", From: []string{"google", "clientId"}, Block: "authn", To: []string{"more", "id"}}
	mustLoad(t, adopting(t, db, withGoogle+authnBlock+"  more:\n    id: null\n    other: 1\n", adoptGoogle, more))
	if got := plainRows(t, db)["authn"]; got != `{"enabled":false,"google":{"clientId":"yaml","clientSecret":null},"more":{"id":"next","other":1}}` {
		t.Errorf("authn = %s", got)
	}

	// None is on, nor was: nothing is written.
	fresh := testDB(t)
	if err := adopting(t, fresh, withGoogle+authnBlock, adoptGoogle).AddOnsOn(ctx, nil); err != nil || len(plainRows(t, fresh)) != 0 {
		t.Error(plainRows(t, fresh), err)
	}
	if err := adopting(t, fresh, withGoogle+authnBlock, adoptGoogle).AddOnsOn(ctx, []string{"authn"}); err != nil || plainRows(t, fresh)[adoptedKey] == "" {
		t.Errorf("before any adoption: %v", err)
	}
}

// A setting the server has again counts before an older one set aside, which
// only fills in what it lacks.
func TestTheSettingInUseCountsBeforeTheOneSetAside(t *testing.T) {
	db := testDB(t)
	mustLoad(t, adopting(t, db, withGoogle+"    hostedDomain: example.com\n"))
	mustLoad(t, adopting(t, db, withoutGoogle))
	again := adopting(t, db, withGoogle)
	mustLoad(t, again)
	mustSave(t, again, "auth", `{"google":{"clientId":"newer","clientSecret":null}}`)
	mustLoad(t, adopting(t, db, withGoogle+authnBlock+"    hostedDomain: null\n", adoptGoogle))
	if got := plainRows(t, db)["authn"]; got != `{"enabled":false,"google":{"clientId":"newer","clientSecret":null,"hostedDomain":"example.com"}}` {
		t.Errorf("authn = %s", got)
	}
}

// A setting goes into a group the stored block has no more.
func TestAdoptingIntoAGroupThatIsNotStored(t *testing.T) {
	db := testDB(t)
	c := adopting(t, db, withGoogle+authnBlock)
	mustLoad(t, c)
	mustSave(t, c, "authn", `{"google":""}`)
	id := Adoption{FromBlock: "auth", From: []string{"google", "clientId"}, Block: "authn", To: []string{"google", "clientId"}}
	mustLoad(t, adopting(t, db, withGoogle+authnBlock, id))
	if got := plainRows(t, db)["authn"]; got != `{"enabled":false,"google":{"clientId":"yaml"}}` {
		t.Errorf("authn = %s", got)
	}
}

// Settings go over from a block the server no longer has at all, and none
// from one it never had.
func TestAdoptingFromAWholeBlockThatIsGone(t *testing.T) {
	db := testDB(t)
	mustLoad(t, adopting(t, db, withGoogle+"old:\n  id: kept\n"))
	gone := Adoption{FromBlock: "old", From: []string{"id"}, Block: "authn", To: []string{"google", "clientId"}}
	never := Adoption{FromBlock: "never", From: []string{"id"}, Block: "authn", To: []string{"google", "clientSecret"}}
	mustLoad(t, adopting(t, db, withoutGoogle+authnBlock, gone, never))
	if got := plainRows(t, db)["authn"]; got != `{"enabled":false,"google":{"clientId":"kept","clientSecret":null}}` {
		t.Errorf("authn = %s", got)
	}
}

// A setting yaml no longer has stays in its row, for an older release run
// again, and is neither listed nor in the config; an admin's save and rollback
// leave it there.
func TestADroppedSettingStaysInItsRowUnread(t *testing.T) {
	ctx := context.Background()
	db := testDB(t)
	dropped := "\nauth:\n  secretsEncryptionKey: key\n  login:\n    root: %s\n%s"
	old := adopting(t, db, fmt.Sprintf(dropped, "false", "    code: yaml\n  google:\n    clientId: yaml\n"))
	mustLoad(t, old)
	mustSave(t, old, "auth", `{"login":{"root":false,"code":"mine"},"google":{"clientId":"mine"}}`)

	c := adopting(t, db, fmt.Sprintf(dropped, "false", ""))
	unread := func(when, root string) {
		t.Helper()
		if got, want := plainRows(t, db)["auth"], `{"google":{"clientId":"mine"},"login":{"code":"mine","root":`+root+`}}`; got != want {
			t.Errorf("%s: the row is %s, want %s", when, got, want)
		}
		svc, err := c.Load(ctx)
		if err != nil {
			t.Fatal(err)
		}
		var auth map[string]any
		if err := svc.Populate("auth", &auth); err != nil || auth["google"] != nil || strings.Contains(fmt.Sprint(auth), "mine") {
			t.Errorf("%s: the config has %v, %v", when, auth, err)
		}
		list, err := c.List(ctx)
		if err != nil || string(list[0].Value) != `{"login":{"root":`+root+`}}` {
			t.Errorf("%s: List = %+v, %v", when, list, err)
		}
	}
	mustLoad(t, c)
	unread("after the start", "false")
	mustSave(t, c, "auth", `{"login":{"root":true}}`)
	unread("after a save", "true")
	if _, err := c.Rollback(ctx, entity.RollbackAppConfigurationRequest{Version: 2, Reason: "why"}); err != nil {
		t.Fatal(err)
	}
	unread("after a rollback", "false")
}

// A setting that followed its source in a version goes on following it once
// that version is put back; one an admin had edited by then is an edit again,
// and one the add-on has made its own since stays its own.
func TestARollbackPutsBackWhatFollowed(t *testing.T) {
	ctx := context.Background()
	rollback := func(t *testing.T, c Controller, version int64) {
		t.Helper()
		if _, err := c.Rollback(ctx, entity.RollbackAppConfigurationRequest{Version: version, Reason: "why"}); err != nil {
			t.Fatal(err)
		}
	}
	const google = `{"google":{"clientId":"%s","clientSecret":null}}`
	for name, tc := range map[string]struct {
		do   func(t *testing.T, c Controller)
		want string
	}{
		"it follows again": {func(t *testing.T, c Controller) {
			mustSave(t, c, "auth", fmt.Sprintf(google, "b"))
			mustSave(t, c, "auth", fmt.Sprintf(google, "c")) // version 2 has b, and authn yaml's
			mustLoad(t, c)
			rollback(t, c, 2)
		}, `"clientId":"b"`},
		"an edit is one again": {func(t *testing.T, c Controller) {
			mustSave(t, c, "authn", fmt.Sprintf(google, "mine"))
			mustSave(t, c, "authn", fmt.Sprintf(google, "yaml")) // version 2 has mine
			mustSave(t, c, "auth", fmt.Sprintf(google, "b"))
			mustLoad(t, c)
			rollback(t, c, 2)
		}, `"clientId":"mine"`},
		"its own stays so": {func(t *testing.T, c Controller) {
			mustSave(t, c, "authn", `{"enabled":true,"google":{"clientId":"yaml","clientSecret":null}}`)
			if err := c.AddOnsOn(ctx, []string{"authn"}); err != nil {
				t.Fatal(err)
			}
			rollback(t, c, 1)
			mustSave(t, c, "auth", fmt.Sprintf(google, "b"))
		}, `"clientId":"yaml"`},
	} {
		t.Run(name, func(t *testing.T) {
			db := testDB(t)
			c := adopting(t, db, withGoogle+authnBlock, adoptGoogle)
			mustLoad(t, c)
			tc.do(t, c)
			mustLoad(t, c)
			if got := plainRows(t, db)["authn"]; !strings.Contains(got, tc.want) {
				t.Errorf("authn = %s, want %s", got, tc.want)
			}
		})
	}

	// A version from before the add-on adopted anything holds yaml's value,
	// or an edit; and one from before the block had the setting changes none.
	for name, tc := range map[string]struct{ block, saved, want string }{
		"yaml's then":      {authnBlock, `{"enabled":true,"google":{"clientId":"env","clientSecret":null}}`, `"clientId":"next"`},
		"edited then":      {authnBlock, `{"enabled":true,"google":{"clientId":"mine","clientSecret":null}}`, `"clientId":"mine"`},
		"not there at all": {"\nauthn:\n  enabled: false\n", `{"enabled":true}`, `"clientId":"next"`},
	} {
		t.Run(name, func(t *testing.T) {
			db := testDB(t)
			before := adopting(t, db, withGoogle+tc.block)
			mustLoad(t, before)
			mustSave(t, before, "authn", tc.saved)
			mustSave(t, before, "authn", `{"enabled":false}`) // version 2 has saved
			c := adopting(t, db, withGoogle+authnBlock, adoptGoogle)
			mustLoad(t, c)
			rollback(t, c, 2)
			mustSave(t, c, "auth", fmt.Sprintf(google, "next"))
			mustLoad(t, c)
			if got := plainRows(t, db)["authn"]; !strings.Contains(got, tc.want) || !strings.Contains(got, `"enabled":true`) {
				t.Errorf("authn = %s, want %s", got, tc.want)
			}
		})
	}
}

// Settings the add-on accepts only together go over together, and one it
// refuses on its own leaves no trace of an adoption.
func TestAnAddOnsCheckSeesTheAdoptedSettings(t *testing.T) {
	db := testDB(t)
	c := adopting(t, db, withGoogle+authnBlock,
		Adoption{FromBlock: "auth", From: []string{"google", "clientId"}, Block: "authn", To: []string{"google", "clientId"}},
		Adoption{FromBlock: "auth", From: []string{"google", "clientSecret"}, Block: "authn", To: []string{"google", "clientSecret"}}).(*controller)
	c.checkAddOn = func(block string, next config.Service) error {
		var b struct {
			Google struct {
				ID     string `yaml:"clientId"`
				Secret string `yaml:"clientSecret"`
			}
		}
		if err := next.Populate(block, &b); err != nil || (b.Google.ID == "env") != (b.Google.Secret == "") {
			return fmt.Errorf("both or neither, %v", err)
		}
		return nil
	}
	mustLoad(t, c)
	rows := plainRows(t, db)
	if !strings.Contains(rows["authn"], `"clientId":"env"`) || strings.Contains(rows[adoptedKey], `"yaml"`) {
		t.Errorf("authn = %s, adopted = %s", rows["authn"], rows[adoptedKey])
	}
	mustSave(t, c, "auth", `{"google":{"clientId":"next","clientSecret":"s"}}`)
	mustLoad(t, c)
	if got := plainRows(t, db)["authn"]; !strings.Contains(got, `"clientId":"next","clientSecret":"s"`) {
		t.Errorf("authn = %s", got)
	}
}

// The rows beside the blocks are no blocks: not listed, not in the config,
// and an admin's save and rollback leave them as they are.
func TestTheSetAsideRowIsNoBlock(t *testing.T) {
	ctx := context.Background()
	db := testDB(t)
	mustLoad(t, adopting(t, db, withGoogle+authnBlock))
	c := adopting(t, db, withoutGoogle+authnBlock, adoptGoogle)
	svc, err := c.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(svc.Keys(), " "); got != "auth authn" {
		t.Errorf("the config has the blocks %s", got)
	}
	before := plainRows(t, db)
	if before[setAsideKey] != `{"auth":{"google":{"clientId":"yaml","clientSecret":null}}}` {
		t.Fatalf("set aside = %s", before[setAsideKey])
	}
	list, err := c.List(ctx)
	if err != nil || len(list) != 2 {
		t.Errorf("List = %+v, %v", list, err)
	}
	mustSave(t, c, "authn", `{"enabled":true,"google":{"clientId":"mine"}}`)
	if _, err := c.Rollback(ctx, entity.RollbackAppConfigurationRequest{Version: 1, Reason: "why"}); err != nil {
		t.Fatal(err)
	}
	after := plainRows(t, db)
	for _, key := range []string{setAsideKey, adoptedKey} {
		if after[key] != before[key] {
			t.Errorf("%s = %s, was %s", key, after[key], before[key])
		}
	}
	if _, err := c.Update(ctx, entity.UpdateAppConfigurationRequest{Reason: "why", Key: setAsideKey, Value: json.RawMessage(`{}`)}); err == nil {
		t.Error("an admin's save reached the settings set aside")
	}
}

func TestAnAdoptedRowThatCannotBeRead(t *testing.T) {
	ctx := context.Background()
	db := testDB(t)
	c := adopting(t, db, withGoogle+authnBlock, adoptGoogle).(*controller)
	row := c.row(adoptedKey, map[string]any{"authn": "text"})
	db.Create(&row)
	if _, err := c.Load(ctx); err == nil || !strings.HasPrefix(err.Error(), "config _adopted: ") {
		t.Errorf("Load: %v", err)
	}
	if err := c.AddOnsOn(ctx, []string{"authn"}); err == nil || !strings.HasPrefix(err.Error(), "config _adopted: ") {
		t.Errorf("AddOnsOn: %v", err)
	}
	db.Model(&row).Update("nonce", "00")
	if _, err := c.List(ctx); err == nil || !strings.Contains(err.Error(), "cannot decrypt it") {
		t.Errorf("List: %v", err)
	}
	if err := c.AddOnsOn(ctx, []string{"authn"}); err == nil || !strings.Contains(err.Error(), "cannot decrypt it") {
		t.Errorf("AddOnsOn: %v", err)
	}
}

// A setting the add-on refused is not its own once it has been on: mended,
// it is taken over; and a group is refused without the next one.
func TestARefusedSettingIsTakenOverOnceMended(t *testing.T) {
	ctx := context.Background()
	const yaml = "\nauth:\n  secretsEncryptionKey: key\n  google: {id: null, secret: null}\n  github: {id: null, secret: null}\n" +
		"authn:\n  enabled: false\n  google: {id: null, secret: null}\n  github: {id: null, secret: null}\n"
	var adopts []Adoption
	for _, path := range [][]string{{"google", "id"}, {"github", "id"}, {"google", "secret"}, {"github", "secret"}} {
		adopts = append(adopts, Adoption{FromBlock: "auth", From: path, Block: "authn", To: path})
	}
	db := testDB(t)
	c := adopting(t, db, yaml, adopts...).(*controller)
	c.checkAddOn = func(block string, next config.Service) error {
		var b struct{ Google, Github struct{ ID, Secret string } }
		if err := next.Populate(block, &b); err != nil || (b.Google.ID == "") != (b.Google.Secret == "") || (b.Github.ID == "") != (b.Github.Secret == "") {
			return fmt.Errorf("both or neither, %v", err)
		}
		return nil
	}
	want := func(when, want string) {
		t.Helper()
		mustLoad(t, c)
		if got := plainRows(t, db)["authn"]; got != want {
			t.Errorf("%s: authn = %s, want %s", when, got, want)
		}
	}
	// The page is told of a provider taken over, never of a refused one.
	taken := func(want string) {
		t.Helper()
		if got := strings.Join(c.takenOver("auth"), " "); got != want {
			t.Errorf("taken over: %q, want %q", got, want)
		}
	}
	mustLoad(t, c)
	mustSave(t, c, "auth", `{"google":{"id":"g","secret":"gs"},"github":{"id":"gh","secret":""}}`)
	const googleOnly = `{"enabled":false,"github":{"id":null,"secret":null},"google":{"id":"g","secret":"gs"}}`
	want("GitHub half set", googleOnly)
	if err := c.AddOnsOn(ctx, []string{"authn"}); err != nil {
		t.Fatal(err)
	}
	want("once on", googleOnly)
	taken("google.id google.secret")
	mustSave(t, c, "auth", `{"google":{"id":"stale","secret":"stale"},"github":{"id":"gh","secret":"ghs"}}`)
	want("mended", `{"enabled":false,"github":{"id":"gh","secret":"ghs"},"google":{"id":"g","secret":"gs"}}`)
	mustSave(t, c, "auth", `{"google":{"id":"stale","secret":"stale"},"github":{"id":"x","secret":"y"}}`)
	if err := c.AddOnsOn(ctx, []string{"authn"}); err != nil {
		t.Fatal(err)
	}
	want("its own from then on", `{"enabled":false,"github":{"id":"gh","secret":"ghs"},"google":{"id":"g","secret":"gs"}}`)
	taken("google.id google.secret github.id github.secret")
}

// A refusal says nothing of the settings beside the refused one: an admin's
// edit there stays one, and so does what the add-on made its own, neither
// ever beside another client's secret. One an
// admin sets after the refusal is the add-on's own once it has been on.
func TestARefusalLeavesTheAdminsSettingsAlone(t *testing.T) {
	ctx := context.Background()
	const yaml = "\nauth:\n  secretsEncryptionKey: key\n  google: {id: null, secret: null}\n" +
		"authn:\n  enabled: false\n  google: {id: null, secret: null}\n"
	adoption := func(name string) Adoption {
		path := []string{"google", name}
		return Adoption{FromBlock: "auth", From: path, Block: "authn", To: path}
	}
	on := func(t *testing.T, c Controller) {
		t.Helper()
		if err := c.AddOnsOn(ctx, []string{"authn"}); err != nil {
			t.Fatal(err)
		}
	}
	const (
		refused = `{"google":{"id":"src","secret":"bad"}}`
		mended  = `{"google":{"id":"src","secret":"good"}}`
	)
	for name, tc := range map[string]struct {
		do   func(t *testing.T, one, both Controller)
		want string
	}{
		"edited beside it": {func(t *testing.T, _, c Controller) {
			mustSave(t, c, "authn", `{"enabled":false,"google":{"id":"mine","secret":null}}`)
			mustSave(t, c, "auth", refused)
			mustLoad(t, c)
		}, `"google":{"id":"mine","secret":null}`},
		"its own beside it": {func(t *testing.T, one, c Controller) {
			mustSave(t, one, "auth", `{"google":{"id":"first","secret":null}}`)
			mustLoad(t, one)
			on(t, one)
			mustSave(t, c, "auth", refused)
			mustLoad(t, c)
		}, `"google":{"id":"first","secret":null}`},
		"set after it, then cleared": {func(t *testing.T, _, c Controller) {
			mustSave(t, c, "auth", refused)
			mustLoad(t, c)
			mustSave(t, c, "authn", `{"enabled":true,"google":{"id":"mine","secret":"mine"}}`)
			mustLoad(t, c)
			on(t, c)
			mustSave(t, c, "authn", `{"enabled":true,"google":{"id":"","secret":""}}`)
		}, `"google":{"id":"","secret":""}`},
		"ran with the one it kept": {func(t *testing.T, _, c Controller) {
			mustSave(t, c, "auth", `{"google":{"id":"first","secret":"first"}}`)
			mustLoad(t, c)
			mustSave(t, c, "auth", refused)
			mustLoad(t, c)
			on(t, c)
		}, `"google":{"id":"first","secret":"first"}`},
		"ran without the one it kept, set again": {func(t *testing.T, _, c Controller) {
			const first = `{"enabled":true,"google":{"id":"first","secret":"first"}}`
			mustSave(t, c, "auth", `{"google":{"id":"first","secret":"first"}}`)
			mustLoad(t, c)
			mustSave(t, c, "auth", refused)
			mustLoad(t, c)
			mustSave(t, c, "authn", `{"enabled":true,"google":{"id":"","secret":""}}`)
			on(t, c)
			mustSave(t, c, "authn", first)
		}, `"google":{"id":"first","secret":"first"}`},
		"ran with a part of it": {func(t *testing.T, _, c Controller) {
			mustSave(t, c, "auth", `{"google":{"id":"first","secret":""}}`)
			mustLoad(t, c)
			mustSave(t, c, "auth", refused)
			mustLoad(t, c)
			on(t, c)
		}, `"google":{"id":"first","secret":""}`},
		"only saved again": {func(t *testing.T, _, c Controller) {
			mustSave(t, c, "auth", refused)
			mustLoad(t, c)
			mustSave(t, c, "authn", `{"enabled":true,"google":{"id":"","secret":""}}`)
			on(t, c)
		}, `"google":{"id":"src","secret":"good"}`},
	} {
		t.Run(name, func(t *testing.T) {
			db := testDB(t)
			one := adopting(t, db, yaml, adoption("id"))
			both := adopting(t, db, yaml, adoption("id"), adoption("secret"))
			both.(*controller).checkAddOn = func(block string, next config.Service) error {
				var b struct{ Google struct{ Secret string } }
				if err := next.Populate(block, &b); err != nil || b.Google.Secret == "bad" {
					return fmt.Errorf("a bad secret, %v", err)
				}
				return nil
			}
			mustLoad(t, one)
			tc.do(t, one, both)
			mustSave(t, both, "auth", mended)
			mustLoad(t, both)
			if got := plainRows(t, db)["authn"]; !strings.Contains(got, tc.want) {
				t.Errorf("authn = %s, want %s", got, tc.want)
			}
		})
	}
}

// A config page opened before an upgrade still sends what the upgrade
// dropped, its secrets masked: the row keeps the secrets themselves.
func TestASaveFromAPageOpenSinceBeforeTheUpgradeKeepsTheSecrets(t *testing.T) {
	const providers = "  oauth2Providers: []\n"
	db := testDB(t)
	old := adopting(t, db, withGoogle+"  other: a\n"+providers)
	mustLoad(t, old)
	mustSave(t, old, "auth", `{"google":{"clientId":"mine","clientSecret":"s1"},"other":"a","oauth2Providers":[{"id":"okta","clientSecret":"s2"}]}`)

	c := adopting(t, db, withoutGoogle+"  other: a\n"+authnBlock, adoptGoogle)
	mustLoad(t, c)
	page := `{"google":{"clientId":"mine","clientSecret":"` + SecretMask + `"},"other":"%s","oauth2Providers":[{"id":"okta","clientSecret":"` + SecretMask + `"}]}`
	mustSave(t, c, "auth", fmt.Sprintf(page, "b"))
	const want = `{"google":{"clientId":"mine","clientSecret":"s1"},"oauth2Providers":[{"clientSecret":"s2","id":"okta"}],"other":"b"}`
	if got := plainRows(t, db)["auth"]; got != want {
		t.Errorf("auth = %s, want %s", got, want)
	}
	mustLoad(t, c)
	if got := plainRows(t, db)["authn"]; !strings.Contains(got, `"clientSecret":"s1"`) {
		t.Errorf("authn = %s", got)
	}
}

// Once yaml has dropped the source, or a part of it, a rollback can't put it
// back: the value rolled back to stays, rather than the source's again.
func TestARollbackIsNotUndoneByASourceDroppedSince(t *testing.T) {
	const google = `{"google":{"clientId":"%s","clientSecret":null}}`
	for name, yaml := range map[string]string{
		"all of it": withoutGoogle,
		"a part":    withoutGoogle + "  google:\n    clientSecret: null\n",
	} {
		t.Run(name, func(t *testing.T) {
			db := testDB(t)
			before := adopting(t, db, withGoogle+authnBlock, adoptGoogle)
			mustLoad(t, before)
			mustSave(t, before, "auth", fmt.Sprintf(google, "a"))
			mustLoad(t, before)
			mustSave(t, before, "auth", fmt.Sprintf(google, "b")) // version 2 has a in both
			c := adopting(t, db, yaml+authnBlock, adoptGoogle)
			mustLoad(t, c)
			if got := plainRows(t, db)["authn"]; !strings.Contains(got, `"clientId":"b"`) {
				t.Fatalf("after the upgrade: authn = %s", got)
			}
			if _, err := c.Rollback(context.Background(), entity.RollbackAppConfigurationRequest{Version: 2, Reason: "why"}); err != nil {
				t.Fatal(err)
			}
			mustLoad(t, c)
			if got := plainRows(t, db)["authn"]; !strings.Contains(got, `"clientId":"a"`) {
				t.Errorf("authn = %s, want a", got)
			}
		})
	}
}

// A rollback stays where nothing was recorded of the setting too, an admin
// having edited it before the add-on took any over.
func TestARollbackToYAMLsValueIsNotUndone(t *testing.T) {
	const saved = `{"enabled":false,"google":{"clientId":"%s","clientSecret":null}}`
	db := testDB(t)
	before := adopting(t, db, withGoogle+authnBlock)
	mustLoad(t, before)
	mustSave(t, before, "auth", `{"google":{"clientId":"admin","clientSecret":null}}`)
	mustSave(t, before, "authn", fmt.Sprintf(saved, "mine")) // version 2 has env
	c := adopting(t, db, withoutGoogle+authnBlock, adoptGoogle)
	mustLoad(t, c)
	if got := plainRows(t, db)[adoptedKey]; got != "" {
		t.Fatalf("adopted = %s", got)
	}
	if _, err := c.Rollback(context.Background(), entity.RollbackAppConfigurationRequest{Version: 2, Reason: "why"}); err != nil {
		t.Fatal(err)
	}
	mustLoad(t, c)
	if got, want := plainRows(t, db)["authn"], fmt.Sprintf(saved, "env"); got != want {
		t.Errorf("authn = %s, want %s", got, want)
	}
}

// Between two edits, with nothing recorded of either, there is none to put back.
func TestARollbackBetweenEditsRecordsNoAdoption(t *testing.T) {
	db := testDB(t)
	before := adopting(t, db, withGoogle+authnBlock)
	mustLoad(t, before)
	mustSave(t, before, "authn", `{"google":{"clientId":"one"}}`)
	mustSave(t, before, "authn", `{"google":{"clientId":"two"}}`) // version 2 has one
	c := adopting(t, db, withGoogle+authnBlock, adoptGoogle)
	mustLoad(t, c)
	if _, err := c.Rollback(context.Background(), entity.RollbackAppConfigurationRequest{Version: 2, Reason: "why"}); err != nil {
		t.Fatal(err)
	}
	mustLoad(t, c)
	if rows := plainRows(t, db); rows[adoptedKey] != "" || !strings.Contains(rows["authn"], `"clientId":"one"`) {
		t.Errorf("authn = %s, adopted = %s", rows["authn"], rows[adoptedKey])
	}
}

// A block that has its source's value already, though yaml has another by
// now, follows the source.
func TestASettingThatEqualsItsSourceFollowsIt(t *testing.T) {
	db := testDB(t)
	seeded := strings.Replace(withGoogle, "clientId: yaml", "clientId: env", 1)
	mustLoad(t, adopting(t, db, seeded+authnBlock))
	c := adopting(t, db, seeded+strings.Replace(authnBlock, "clientId: env", "clientId: null", 1), adoptGoogle)
	mustLoad(t, c)
	mustSave(t, c, "auth", `{"google":{"clientId":"next","clientSecret":null}}`)
	mustLoad(t, c)
	if got := plainRows(t, db)["authn"]; !strings.Contains(got, `"clientId":"next"`) {
		t.Errorf("authn = %s", got)
	}
}

// A refused setting keeps no other from being taken over, whatever the order
// they are listed in, and whichever of them need each other.
func TestARefusedSettingKeepsNoOtherBack(t *testing.T) {
	type values struct{ A, B, C, D string }
	for name, tc := range map[string]struct {
		check func(v values) bool
		want  string
	}{
		"one needs a later one, two are bad": {
			func(v values) bool { return (v.A == "" || v.B != "") && v.C == "" && v.D == "" }, `{"a":"1","b":"1","c":null,"d":null}`,
		},
		"two need each other": {
			func(v values) bool { return (v.A == "") == (v.B == "") && v.C == "" }, `{"a":"1","b":"1","c":null,"d":"1"}`,
		},
	} {
		t.Run(name, func(t *testing.T) {
			db := testDB(t)
			var adopts []Adoption
			for _, k := range []string{"a", "b", "c", "d"} {
				adopts = append(adopts, Adoption{FromBlock: "auth", From: []string{k}, Block: "authn", To: []string{k}})
			}
			c := adopting(t, db, "\nauth: {secretsEncryptionKey: key, a: 1, b: 1, c: 1, d: 1}\nauthn: {a: null, b: null, c: null, d: null}\n", adopts...).(*controller)
			c.checkAddOn = func(block string, next config.Service) error {
				var v values
				if err := next.Populate(block, &v); err != nil || !tc.check(v) {
					return fmt.Errorf("refused, %v", err)
				}
				return nil
			}
			mustLoad(t, c)
			rows := plainRows(t, db)
			if got := strings.ReplaceAll(rows["authn"], ":1", `:"1"`); got != tc.want {
				t.Errorf("authn = %s, want %s", got, tc.want)
			}
			if got := rows[adoptedKey]; strings.Contains(got, `"a":{"copied":null,"refused"`) || !strings.Contains(got, `"c":{"refused":true}`) || strings.Count(got, "refused") != strings.Count(tc.want, "null") {
				t.Errorf("adopted = %s", got)
			}
		})
	}
}

// A page open since before a start took a setting over can't save its masked
// secret beside a client id it never belonged to.
func TestASaveOfABlockChangedSinceIsRefused(t *testing.T) {
	ctx := context.Background()
	db := testDB(t)
	c := adopting(t, db, withGoogle+authnBlock, adoptGoogle)
	mustLoad(t, c)
	mustSave(t, c, "auth", `{"google":{"clientId":"a","clientSecret":"sa"}}`)
	mustLoad(t, c)
	revisions := func() map[string]string {
		t.Helper()
		blocks, err := c.List(ctx)
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]string{}
		for _, b := range blocks {
			out[b.Key] = b.Revision
		}
		return out
	}
	page := revisions()
	save := func(key, value, revision string) (*entity.AppConfiguration, error) {
		return c.Update(ctx, entity.UpdateAppConfigurationRequest{Reason: "why", Key: key, Value: json.RawMessage(value), Revision: revision})
	}
	saved, err := save("auth", `{"google":{"clientId":"b","clientSecret":"sb"}}`, page["auth"])
	if err != nil || saved.Revision == page["auth"] || saved.Revision != revisions()["auth"] {
		t.Fatalf("saved %+v, %v", saved, err)
	}
	mustLoad(t, c)
	stale := `{"enabled":true,"google":{"clientId":"a","clientSecret":"` + SecretMask + `"}}`
	if _, err := save("authn", stale, page["authn"]); !isRefused(err, errChangedSince.Error()) {
		t.Errorf("a stale save: %v", err)
	}
	if got := plainRows(t, db)["authn"]; !strings.Contains(got, `"clientId":"b","clientSecret":"sb"`) {
		t.Errorf("authn = %s", got)
	}
	// A save that changes nothing leaves the page's revision good.
	now := revisions()["authn"]
	same := `{"enabled":false,"google":{"clientId":"b","clientSecret":"` + SecretMask + `"}}`
	if again, err := save("authn", same, now); err != nil || again.Revision != now {
		t.Errorf("saved again: %+v, %v", again, err)
	}
}

// A part of the source dropped before both versions changes nothing: the
// setting follows its source again, as it did.
func TestARollbackFollowsASourceWithAPartDroppedLongAgo(t *testing.T) {
	const google = `{"google":{"clientId":"%s","clientSecret":null}}`
	db := testDB(t)
	mustLoad(t, adopting(t, db, withGoogle+"    hostedDomain: example.com\n"+authnBlock))
	c := adopting(t, db, withGoogle+authnBlock, adoptGoogle)
	mustLoad(t, c)
	mustSave(t, c, "auth", fmt.Sprintf(google, "a"))
	mustLoad(t, c)
	mustSave(t, c, "auth", fmt.Sprintf(google, "b")) // version 2 has a in both
	mustLoad(t, c)
	if _, err := c.Rollback(context.Background(), entity.RollbackAppConfigurationRequest{Version: 2, Reason: "why"}); err != nil {
		t.Fatal(err)
	}
	mustSave(t, c, "auth", fmt.Sprintf(google, "next"))
	mustLoad(t, c)
	if got := plainRows(t, db)["authn"]; !strings.Contains(got, `"clientId":"next"`) {
		t.Errorf("authn = %s", got)
	}
}

// Defaults that are no client, a switch, a number or scopes, do not make a
// refused setting the add-on's own once it has run; a client id does.
func TestAMendedSettingIsTakenOverBesideDefaults(t *testing.T) {
	for def, want := range map[string]string{
		`{id: null, secret: null, on: false, max: 0, scopes: [openid]}`: `"id":"src"`,
		`{id: env, secret: null, on: false, max: 0, scopes: [openid]}`:  `"id":"env"`,
	} {
		db := testDB(t)
		c := adopting(t, db, "\nauth:\n  secretsEncryptionKey: key\n  google: {id: null, secret: null}\nauthn:\n  google: "+def+"\n", adoptGoogle).(*controller)
		c.checkAddOn = func(block string, next config.Service) error {
			var b struct{ Google struct{ ID, Secret string } }
			if err := next.Populate(block, &b); err != nil || b.Google.ID == "src" && b.Google.Secret == "" {
				return fmt.Errorf("no secret, %v", err)
			}
			return nil
		}
		mustLoad(t, c)
		mustSave(t, c, "auth", `{"google":{"id":"src","secret":""}}`)
		mustLoad(t, c)
		if err := c.AddOnsOn(context.Background(), []string{"authn"}); err != nil {
			t.Fatal(err)
		}
		mustSave(t, c, "auth", `{"google":{"id":"src","secret":"s"}}`)
		mustLoad(t, c)
		if got := plainRows(t, db)["authn"]; !strings.Contains(got, want) {
			t.Errorf("%s: authn = %s, want %s", def, got, want)
		}
	}
}

// A source nobody filled in leaves the add-on what its own env vars give it,
// until somebody does; one an admin cleared is cleared there too.
func TestAnEmptySourceLeavesTheAddOnsOwnDefaults(t *testing.T) {
	empty := strings.Replace(withGoogle, "clientId: yaml", "clientId: null", 1)
	db := testDB(t)
	c := adopting(t, db, empty+authnBlock, adoptGoogle)
	want := func(when, want string) {
		t.Helper()
		mustLoad(t, c)
		if got := plainRows(t, db)["authn"]; !strings.Contains(got, `"clientId":`+want) {
			t.Errorf("%s: authn = %s, want %s", when, got, want)
		}
	}
	want("nobody filled it in", `"env"`)
	mustSave(t, c, "auth", `{"google":{"clientId":"admin","clientSecret":null}}`)
	want("an admin did", `"admin"`)
	mustSave(t, c, "auth", `{"google":{"clientId":"","clientSecret":null}}`)
	want("and cleared it", `""`)

	db = testDB(t)
	before := adopting(t, db, withGoogle)
	mustLoad(t, before)
	mustSave(t, before, "auth", `{"google":{"clientId":"","clientSecret":null}}`)
	c = adopting(t, db, withGoogle+authnBlock, adoptGoogle)
	want("cleared before the add-on was there", `""`)
}

// An edit to a setting an upgrade dropped, on a page open since before it, is
// refused rather than lost; sent as it was, it is no part of the answer.
func TestAnEditToADroppedSettingIsRefused(t *testing.T) {
	ctx := context.Background()
	const page = `{"login":{"root":%s,"code":"%s"},"google":{"clientId":"%s","clientSecret":"%s"}}`
	yaml := "\nauth:\n  secretsEncryptionKey: key\n  login:\n    root: false\n"
	db := testDB(t)
	old := adopting(t, db, yaml+"    code: x\n  google: {clientId: null, clientSecret: null}\n")
	mustLoad(t, old)
	mustSave(t, old, "auth", fmt.Sprintf(page, "false", "x", "mine", "s"))
	c := adopting(t, db, yaml)
	mustLoad(t, c)
	before := plainRows(t, db)["auth"]
	save := func(value string) (*entity.AppConfiguration, error) {
		return c.Update(ctx, entity.UpdateAppConfigurationRequest{Reason: "why", Key: "auth", Value: json.RawMessage(value)})
	}
	for _, edit := range []string{
		fmt.Sprintf(page, "false", "x", "typed", SecretMask),
		fmt.Sprintf(page, "false", "x", "mine", "typed"),
		fmt.Sprintf(page, "false", "typed", "mine", SecretMask),
	} {
		if _, err := save(edit); !isRefused(err, errDropped.Error()) {
			t.Errorf("%s: %v", edit, err)
		}
	}
	if got := plainRows(t, db)["auth"]; got != before {
		t.Errorf("auth = %s, want %s", got, before)
	}
	// As it was, or left out by a page opened since.
	for value, root := range map[string]string{fmt.Sprintf(page, "true", "x", "mine", SecretMask): "true", `{"login":{"root":false}}`: "false"} {
		got, err := save(value)
		if err != nil || string(got.Value) != `{"login":{"root":`+root+`}}` || strings.Contains(string(got.Changes), "google") {
			t.Errorf("%s: the answer is %+v, %v", value, got, err)
		}
		if got, want := plainRows(t, db)["auth"], strings.Replace(before, `"root":false`, `"root":`+root, 1); got != want {
			t.Errorf("auth = %s, want %s", got, want)
		}
	}
}

// Dropped or not, a source nobody ever set leaves the add-on its defaults; one
// an admin cleared or set is taken over.
func TestADroppedEmptySourceLeavesTheAddOnsOwnDefaults(t *testing.T) {
	for source, want := range map[string]string{
		`{"clientId":null,"clientSecret":null,"on":false}`:  `"env"`,
		`{"clientId":"","clientSecret":null,"on":false}`:    `""`,
		`{"clientId":null,"clientSecret":null,"scopes":[]}`: `"env"`,
		`{"clientId":null,"clientSecret":null,"on":true}`:   `null`,
	} {
		db := testDB(t)
		before := adopting(t, db, "\nauth:\n  secretsEncryptionKey: key\n  google: {clientId: null, clientSecret: null, on: false, scopes: []}\n")
		mustLoad(t, before)
		mustSave(t, before, "auth", `{"google":`+source+`}`)
		c := adopting(t, db, withoutGoogle+authnBlock, adoptGoogle)
		mustLoad(t, c)
		mustLoad(t, c)
		if got := plainRows(t, db)["authn"]; !strings.Contains(got, `"clientId":`+want) {
			t.Errorf("%s: authn = %s, want %s", source, got, want)
		}
	}
}

// A setting the server never had, a typo in a script, is not stored, so the
// next save of it is no edit to a dropped one.
func TestASettingTheServerNeverHadIsNotStored(t *testing.T) {
	db := testDB(t)
	c := adopting(t, db, withGoogle)
	mustLoad(t, c)
	for _, typo := range []string{"1", "2"} {
		got, err := c.Update(context.Background(), entity.UpdateAppConfigurationRequest{Reason: "why", Key: "auth", Value: json.RawMessage(`{"google":{"clientId":"` + typo + `","typo":` + typo + `},"typo":` + typo + `}`)})
		if err != nil || strings.Contains(string(got.Value)+string(got.Changes), "typo") {
			t.Errorf("saved %+v, %v", got, err)
		}
		mustLoad(t, c)
	}
	for key, row := range plainRows(t, db) {
		if strings.Contains(row, "typo") {
			t.Errorf("%s = %s", key, row)
		}
	}
}

// A page that sends no revision is refused a masked secret beside a changed
// client in what an add-on takes over; a new secret, or one beside the client
// it is of, is saved, and so is any other setting.
func TestAPageWithoutARevisionPairsNoClientWithAnothersSecret(t *testing.T) {
	const yaml = "\nauth:\n  secretsEncryptionKey: key\n  smtp: {host: null, password: null}\n  google: {id: null, secret: null}\n  list: []\n" +
		"authn:\n  on: false\n  smtp: {host: null, password: null}\n  google: {id: null, secret: null}\n  list: []\n"
	db := testDB(t)
	var adopts []Adoption
	for _, path := range [][]string{{"google", "id"}, {"google", "secret"}, {"list"}} {
		adopts = append(adopts, Adoption{FromBlock: "auth", From: path, Block: "authn", To: path})
	}
	c := adopting(t, db, yaml, adopts...)
	mustLoad(t, c)
	const block = `{"on":%s,"smtp":{"host":"%s","password":"%s"},"google":{"id":"%s","secret":"%s"},"list":[{"id":"okta","name":"%s","clientSecret":"%s"}]}`
	mustSave(t, c, "authn", fmt.Sprintf(block, "false", "h", "p", "b", "sb", "Okta", "so"))
	for _, tc := range []struct {
		value, revision string
		refused         bool
	}{
		{fmt.Sprintf(block, "true", "h", SecretMask, "a", SecretMask, "Okta", SecretMask), "", true},
		{fmt.Sprintf(block, "true", "h", SecretMask, "b", SecretMask, "Other", SecretMask), "", true},
		{`{"google":{"id":"a"}}`, "", true},
		{`{"list":[{"id":"okta","name":"Other"}]}`, "", true},
		{fmt.Sprintf(block, "true", "h2", SecretMask, "b", SecretMask, "Okta", SecretMask), "", false},
		{fmt.Sprintf(block, "true", "h2", SecretMask, "a", "sa", "Other", "s2"), "", false},
	} {
		_, err := c.Update(context.Background(), entity.UpdateAppConfigurationRequest{Reason: "why", Key: "authn", Value: json.RawMessage(tc.value)})
		if refused := isRefused(err, errChangedSince.Error()); refused != tc.refused || !refused && err != nil {
			t.Errorf("%s: %v", tc.value, err)
		}
	}
	// Seen as it is now, a change of the client alone is the admin's to make.
	blocks, err := c.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Update(context.Background(), entity.UpdateAppConfigurationRequest{
		Reason: "why", Key: "authn", Value: json.RawMessage(fmt.Sprintf(block, "true", "h2", SecretMask, "c", SecretMask, "Other", SecretMask)), Revision: blocks[1].Revision,
	}); err != nil {
		t.Error(err)
	}
}

func TestMispairedInAGroupOfClients(t *testing.T) {
	client := func(id any) map[string]any {
		return map[string]any{"google": map[string]any{"id": id, "secret": SecretMask}, "on": true}
	}
	if !mispaired(client(json.Number("111")), client(json.Number("222"))) || mispaired(client("222"), client(json.Number("222"))) {
		t.Error("an id of digits is not told from another")
	}
	if !mispaired(client("a"), client("b")) || mispaired(client("a"), client("a")) {
		t.Error("a client in a group is not told from another")
	}
}

// A rollback to the very value last copied stays too, once an admin's edit was
// in between and yaml has dropped the source.
func TestARollbackToTheLastCopyIsNotUndone(t *testing.T) {
	const google = `{"google":{"clientId":"%s","clientSecret":null}}`
	db := testDB(t)
	before := adopting(t, db, withGoogle+authnBlock, adoptGoogle)
	mustLoad(t, before)
	mustSave(t, before, "auth", fmt.Sprintf(google, "a"))
	mustLoad(t, before)
	mustSave(t, before, "authn", fmt.Sprintf(google, "mine")) // version 2 has a in both
	mustSave(t, before, "auth", fmt.Sprintf(google, "b"))
	c := adopting(t, db, withoutGoogle+authnBlock, adoptGoogle)
	mustLoad(t, c)
	if got := plainRows(t, db)["authn"]; !strings.Contains(got, `"clientId":"mine"`) {
		t.Fatalf("after the upgrade: authn = %s", got)
	}
	if _, err := c.Rollback(context.Background(), entity.RollbackAppConfigurationRequest{Version: 2, Reason: "why"}); err != nil {
		t.Fatal(err)
	}
	mustLoad(t, c)
	if got := plainRows(t, db)["authn"]; !strings.Contains(got, `"clientId":"a"`) {
		t.Errorf("authn = %s, want a", got)
	}
}

// A setting of the source the add-on's defaults do not name is left behind,
// and the log says which; one nobody set needs no word.
func TestAnAdoptionLogsWhatTheDefaultsDoNotName(t *testing.T) {
	var log bytes.Buffer
	old := zlog.Logger
	zlog.Logger = zerolog.New(&log)
	t.Cleanup(func() { zlog.Logger = old })
	source := "\nauth:\n  secretsEncryptionKey: key\n  google: {clientId: a, clientSecret: hidden, unset: null, sub: {x: 1}}\n"
	mustLoad(t, adopting(t, testDB(t), source+"authn:\n  google: {clientId: null, sub: {y: null}}\n", adoptGoogle))
	got := log.String()
	for _, k := range []string{"clientSecret", "sub"} {
		if !strings.Contains(got, `"error":"`+errNotInDefaults.Error()+`","setting":"authn.google.`+k+`"`) {
			t.Errorf("%s is not in the log %s", k, got)
		}
	}
	if strings.Contains(got, "google.unset") || strings.Contains(got, "google.clientId") || strings.Contains(got, "hidden") {
		t.Errorf("the log is %s", got)
	}
}

func TestBlank(t *testing.T) {
	for _, tc := range []struct {
		v, def any
		blank  bool
	}{
		{nil, "x", true}, {"", "x", true}, {"x", "x", false}, {"0", "0", false},
		{json.Number("0"), 0, true}, {json.Number("222"), 222, false}, {222, 222, false},
		{false, false, true}, {true, false, false}, {[]any{"openid"}, []any{"openid"}, true}, {[]any{"mine"}, []any{"openid"}, false},
		{map[string]any{"id": json.Number("222")}, map[string]any{"id": 222}, false},
	} {
		if got := blank(tc.v, tc.def); got != tc.blank {
			t.Errorf("blank(%v, %v) = %t", tc.v, tc.def, got)
		}
	}
}

// Whether anybody ever set the source is told alike while yaml has it and once
// it is dropped: a null or yaml's own "" is nobody's, whatever env var was set
// since, and a "" where yaml has null is an admin's clearing.
func TestASourceNobodySetIsToldFromOneCleared(t *testing.T) {
	source := func(id string) string {
		return "\nauth:\n  secretsEncryptionKey: key\n  google: {clientId: " + id + ", clientSecret: " + id + "}\n"
	}
	for name, tc := range map[string]struct{ seeded, now, saved, want string }{
		"an env var set later":   {"null", "late", "", `"env"`},
		"a default of nothing":   {`""`, `""`, "", `"env"`},
		"cleared where null was": {"null", "null", `{"google":{"clientId":"","clientSecret":""}}`, `""`},
		"cleared where text was": {"yaml", "yaml", `{"google":{"clientId":"","clientSecret":""}}`, `""`},
		"set where nothing was":  {`""`, `""`, `{"google":{"clientId":"a","clientSecret":"b"}}`, `"a"`},
	} {
		t.Run(name, func(t *testing.T) {
			db := testDB(t)
			before := adopting(t, db, source(tc.seeded))
			mustLoad(t, before)
			if tc.saved != "" {
				mustSave(t, before, "auth", tc.saved)
			}
			for _, yaml := range []string{source(tc.now), withoutGoogle, withoutGoogle} {
				mustLoad(t, adopting(t, db, yaml+authnBlock, adoptGoogle))
				if got := plainRows(t, db)["authn"]; !strings.Contains(got, `"clientId":`+tc.want) {
					t.Errorf("with %s: authn = %s, want %s", yaml, got, tc.want)
				}
			}
		})
	}
}

// What nobody had set at the last start that had it may be set after, by an
// older release: then it is taken over.
func TestASourceSetSinceIsTakenOver(t *testing.T) {
	const yaml = "\nauth:\n  secretsEncryptionKey: key\n  google: {clientId: \"\", clientSecret: \"\"}\n"
	db := testDB(t)
	live := adopting(t, db, yaml+authnBlock, adoptGoogle)
	mustLoad(t, live)
	mustSave(t, live, "auth", `{"google":{"clientId":"set","clientSecret":"s"}}`)
	mustLoad(t, adopting(t, db, withoutGoogle+authnBlock, adoptGoogle))
	if got := plainRows(t, db)["authn"]; !strings.Contains(got, `"clientId":"set","clientSecret":"s"`) {
		t.Errorf("authn = %s", got)
	}
}

// A client taken over setting by setting is one client: a null secret goes
// over with its id. Two clients beside each other are two.
func TestAClientIsTakenOverWhole(t *testing.T) {
	pair := func(name string) (out []Adoption) {
		for _, k := range []string{"id", "secret"} {
			path := []string{name, k}
			out = append(out, Adoption{FromBlock: "auth", From: path, Block: "authn", To: path})
		}
		return out
	}
	const target = "authn:\n  google: {id: env, secret: envsecret}\n  login:\n    github: {id: null}\n    gitlab: {id: null}\n"
	db := testDB(t)
	c := adopting(t, db, "\nauth:\n  secretsEncryptionKey: key\n  google: {id: yaml, secret: null}\n  github: {id: gh}\n  gitlab: {id: gl}\n"+target,
		append(pair("google"),
			Adoption{FromBlock: "auth", From: []string{"github"}, Block: "authn", To: []string{"login", "github"}},
			Adoption{FromBlock: "auth", From: []string{"gitlab"}, Block: "authn", To: []string{"login", "gitlab"}})...)
	mustLoad(t, c)
	// Half a client nobody set takes no whole one from the add-on.
	if got, want := plainRows(t, db)["authn"], `{"google":{"id":"env","secret":"envsecret"},"login":{"github":{"id":"gh"},"gitlab":{"id":"gl"}}}`; got != want {
		t.Errorf("authn = %s, want %s", got, want)
	}
	mustSave(t, c, "authn", `{"google":{"id":"env","secret":"envsecret"},"login":{"github":{"id":"mine"},"gitlab":{"id":"gl"}}}`)
	mustSave(t, c, "auth", `{"google":{"id":"set","secret":null},"github":{"id":"next"},"gitlab":{"id":"next"}}`)
	mustLoad(t, c)
	if got, want := plainRows(t, db)["authn"], `{"google":{"id":"set","secret":null},"login":{"github":{"id":"mine"},"gitlab":{"id":"next"}}`; !strings.Contains(got, want) {
		t.Errorf("authn = %s, want %s", got, want)
	}
}

// A source at yaml's defaults, a host and no client, leaves the add-on the
// client it has, listed as a group or one by one, and once dropped too; set
// by an admin, it is taken over. A client the add-on lacks is taken over.
func TestDefaultsBesideNoClientTakeNothing(t *testing.T) {
	const target = "authn:\n  app: {host: gitlab.com, port: 587, id: env, secret: envs}\n"
	source := func(id string) string {
		return "\nauth:\n  secretsEncryptionKey: key\n  app: {host: gitlab.com, port: 587, id: " + id + ", secret: " + id + "}\n"
	}
	one := []Adoption{{FromBlock: "auth", From: []string{"app"}, Block: "authn", To: []string{"app"}}}
	var four []Adoption
	for _, k := range []string{"host", "port", "id", "secret"} {
		four = append(four, Adoption{FromBlock: "auth", From: []string{"app", k}, Block: "authn", To: []string{"app", k}})
	}
	for name, adopts := range map[string][]Adoption{"a group": one, "one by one": four} {
		for _, id := range []string{`""`, "null"} {
			t.Run(name+" of "+id, func(t *testing.T) {
				want := func(db *gorm.DB, when, want string) {
					t.Helper()
					if got := plainRows(t, db)["authn"]; got != `{"app":{"host":"gitlab.com",`+want+`}}` {
						t.Errorf("%s: authn = %s, want %s", when, got, want)
					}
				}
				const env = `"id":"env","port":587,"secret":"envs"`
				db := testDB(t)
				c := adopting(t, db, source(id)+target, adopts...)
				mustLoad(t, c)
				mustLoad(t, c)
				want(db, "at the defaults", env)
				mustLoad(t, adopting(t, db, withoutGoogle+target, adopts...))
				want(db, "dropped", env)

				db = testDB(t)
				c = adopting(t, db, source(id)+target, adopts...)
				mustLoad(t, c)
				mustSave(t, c, "auth", `{"app":{"host":"gitlab.com","port":587,"id":"admin","secret":"admins"}}`)
				mustLoad(t, c)
				want(db, "set", `"id":"admin","port":587,"secret":"admins"`)

				db = testDB(t)
				mustLoad(t, adopting(t, db, source("src")+strings.NewReplacer("envs", "null", "env", "null").Replace(target), adopts...))
				want(db, "a client the add-on lacks", `"id":"src","port":587,"secret":"src"`)
			})
		}
	}
}

// A setting only the add-on has, its scopes, is no client the source lacks.
func TestASettingOnlyTheAddOnHasHidesNoClient(t *testing.T) {
	db := testDB(t)
	c := adopting(t, db, withGoogle+strings.Replace(authnBlock, "    clientSecret: null\n", "    clientSecret: null\n    scopes: openid email\n", 1), adoptGoogle)
	mustLoad(t, c)
	if got, want := plainRows(t, db)["authn"], `"google":{"clientId":"yaml","clientSecret":null,"scopes":"openid email"}`; !strings.Contains(got, want) {
		t.Errorf("authn = %s, want %s", got, want)
	}
}

// Recorded once, the add-ons being on is only read at the next starts, with
// no lock that another writer may hold.
func TestAddOnsOnTwiceTakesNoLock(t *testing.T) {
	ctx := context.Background()
	db := testDB(t)
	c := adopting(t, db, withGoogle+authnBlock, adoptGoogle)
	mustLoad(t, c)
	held := errors.New("database is locked")
	refuse := false
	if err := db.Callback().Raw().Before("gorm:raw").Register("refuse", func(tx *gorm.DB) {
		if refuse {
			tx.AddError(held)
		}
	}); err != nil {
		t.Fatal(err)
	}
	refuse = true
	if err := c.AddOnsOn(ctx, []string{"authn"}); !errors.Is(err, held) {
		t.Errorf("the first: %v", err)
	}
	refuse = false
	if err := c.AddOnsOn(ctx, []string{"authn"}); err != nil {
		t.Fatal(err)
	}
	refuse = true
	if err := c.AddOnsOn(ctx, []string{"authn"}); err != nil {
		t.Errorf("the second: %v", err)
	}
	refuse = false
	if err := db.Migrator().DropTable(&model.AppConfiguration{}); err != nil {
		t.Fatal(err)
	}
	if err := c.AddOnsOn(ctx, []string{"authn"}); err == nil || !strings.HasPrefix(err.Error(), "read config: ") {
		t.Errorf("with no table: %v", err)
	}
}

// The page is told what an add-on the server runs with has taken over, and a
// start says so in the audit trail, with no value; a source that does not
// exist is not reported as left.
func TestWhatIsTakenOverIsShownAndAudited(t *testing.T) {
	ctx := context.Background()
	var log bytes.Buffer
	old := zlog.Logger
	zlog.Logger = zerolog.New(&log)
	t.Cleanup(func() { zlog.Logger = old })
	db := testDB(t)
	c := adopting(t, db, withGoogle+authnBlock, adoptGoogle)
	mustLoad(t, c)
	for _, want := range []string{`"audit":1`, `"action":"admin.config.adopt"`, `"actor":"system"`, `"block":"authn"`, `"setting":"google"`, `"from":"auth.google"`} {
		if !strings.Contains(log.String(), want) {
			t.Errorf("the log lacks %s: %s", want, &log)
		}
	}
	for _, line := range strings.Split(log.String(), "\n") {
		if strings.Contains(line, `"audit":1`) && strings.Contains(line, "yaml") {
			t.Errorf("the line has a value: %s", line)
		}
	}
	taken := func() string {
		t.Helper()
		blocks, err := c.List(ctx)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, b := range blocks {
			for _, p := range b.TakenOver {
				out = append(out, b.Key+"."+p)
			}
		}
		return strings.Join(out, " ")
	}
	for _, tc := range []struct {
		on   []string
		want string
	}{{nil, ""}, {[]string{"other"}, ""}, {[]string{"authn"}, "auth.google"}} {
		if tc.on != nil {
			if err := c.AddOnsOn(ctx, tc.on); err != nil {
				t.Fatal(err)
			}
		}
		if got := taken(); got != tc.want {
			t.Errorf("with %v on: %q, want %q", tc.on, got, tc.want)
		}
	}

	log.Reset()
	gone := adopting(t, testDB(t), withoutGoogle+authnBlock, adoptGoogle)
	mustLoad(t, gone)
	mustSave(t, gone, "authn", `{"google":{"clientId":"mine"}}`)
	mustLoad(t, gone)
	if strings.Contains(log.String(), errOwnValue.Error()) {
		t.Errorf("no source, yet the log has %s", &log)
	}
}

func TestWithDropped(t *testing.T) {
	const old, yaml = `{"g":{"a":1,"gone":2},"h":{"a":1},"gone":3}`, `{"g":{"a":0},"h":{"a":0}}`
	for sent, want := range map[string]string{
		`{"g":{"a":5,"gone":"mask"},"gone":"mask"}`: `{"g":{"a":5,"gone":2},"gone":3}`,
		`{}`:                 `{"g":{"gone":2},"gone":3}`,
		`{"g":null,"new":1}`: `{"g":null,"gone":3,"new":1}`,
	} {
		var blocks [3]map[string]any
		for i, text := range []string{sent, old, yaml} {
			if err := json.Unmarshal([]byte(text), &blocks[i]); err != nil {
				t.Fatal(err)
			}
		}
		if got, _ := json.Marshal(withDropped(blocks[0], blocks[1], blocks[2])); string(got) != want {
			t.Errorf("%s: %s, want %s", sent, got, want)
		}
	}
}

// A value the block has from an older env var reads as an admin's edit: it is
// kept, and the log says which setting was not taken over.
func TestAnAdoptionThatFindsAnotherValueIsLogged(t *testing.T) {
	var log bytes.Buffer
	old := zlog.Logger
	zlog.Logger = zerolog.New(&log)
	t.Cleanup(func() { zlog.Logger = old })
	db := testDB(t)
	mustLoad(t, adopting(t, db, withGoogle+authnBlock))
	c := adopting(t, db, withGoogle+strings.Replace(authnBlock, "clientId: env", "clientId: null", 1), adoptGoogle)
	mustLoad(t, c)
	if got := plainRows(t, db)["authn"]; !strings.Contains(got, `"clientId":"env"`) {
		t.Errorf("authn = %s", got)
	}
	if got := log.String(); !strings.Contains(got, `"setting":"authn.google"`) || !strings.Contains(got, errOwnValue.Error()) {
		t.Errorf("the log is %s", got)
	}
	// The same value needs no word.
	log.Reset()
	mustSave(t, c, "auth", `{"google":{"clientId":"env","clientSecret":null}}`)
	mustLoad(t, c)
	if log.Len() > 0 {
		t.Errorf("the log is %s", &log)
	}
}

func TestARollbackNeedsTheAdoptionsItCanRead(t *testing.T) {
	db := testDB(t)
	c := adopting(t, db, withGoogle+authnBlock, adoptGoogle).(*controller)
	mustLoad(t, c)
	mustSave(t, c, "auth", `{"google":{"clientId":"b"}}`)
	row := c.row(adoptedKey, map[string]any{"authn": "text"})
	db.Save(&row)
	mustSave(t, c, "auth", `{"google":{"clientId":"c"}}`)
	for version, want := range map[int64]string{1: "config _adopted: ", 2: "config version 2 cannot be read: config _adopted: "} {
		if _, err := c.Rollback(context.Background(), entity.RollbackAppConfigurationRequest{Version: version, Reason: "why"}); err == nil || !strings.HasPrefix(err.Error(), want) {
			t.Errorf("Rollback to %d: %v", version, err)
		}
	}
}

// A start with another encryption key, on the release that drops settings,
// stops and writes nothing: with the key back, nothing is lost.
func TestAnotherEncryptionKeyLosesNothing(t *testing.T) {
	db := testDB(t)
	mustLoad(t, adopting(t, db, withGoogle))
	before := plainRows(t, db)
	c := adopting(t, db, withoutGoogle+authnBlock, adoptGoogle)
	c.(*controller).key = strings.Repeat("x", 32)
	if _, err := c.Load(context.Background()); err == nil || !strings.Contains(err.Error(), "cannot decrypt it with auth.secretsEncryptionKey") {
		t.Fatalf("Load: %v", err)
	}
	if after := plainRows(t, db); !maps.Equal(after, before) {
		t.Errorf("the config is %v, was %v", after, before)
	}
	mustLoad(t, adopting(t, db, withoutGoogle+authnBlock, adoptGoogle))
	if got := plainRows(t, db)["authn"]; !strings.Contains(got, `"clientId":"yaml"`) {
		t.Errorf("authn = %s", got)
	}
}

func object(t *testing.T, raw string) map[string]any {
	t.Helper()
	out, err := decodeObject([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestSetAside(t *testing.T) {
	for name, tc := range map[string]struct{ kept, stored, yaml, want string }{
		"nothing dropped":           {`{}`, `{"a":1,"g":{"x":1}}`, `{"a":2,"g":{"x":2}}`, `{}`},
		"a setting":                 {`{}`, `{"a":1,"b":2}`, `{"a":1}`, `{"b":2}`},
		"in a group":                {`{"g":{"z":3}}`, `{"g":{"x":1,"y":2}}`, `{"g":{"x":1}}`, `{"g":{"y":2,"z":3}}`},
		"the rest of its group":     {`{"g":{"y":2}}`, `{"g":{"x":1}}`, `{}`, `{"g":{"x":1,"y":2}}`},
		"a newer value":             {`{"b":1}`, `{"b":2}`, `{}`, `{"b":2}`},
		"an empty one":              {`{}`, `{"g":{"x":"","l":[]}}`, `{}`, `{"g":{"l":[],"x":""}}`},
		"an empty one over a value": {`{"g":{"x":"a"},"l":[1]}`, `{"g":{"x":""},"l":[]}`, `{}`, `{"g":{"x":""},"l":[]}`},
		"false over a value":        {`{"b":true}`, `{"b":false}`, `{}`, `{"b":false}`},
	} {
		got, _ := json.Marshal(setAside(object(t, tc.kept), object(t, tc.stored), object(t, tc.yaml)))
		if string(got) != tc.want {
			t.Errorf("%s: %s, want %s", name, got, tc.want)
		}
	}
}

func TestSame(t *testing.T) {
	for _, tc := range []struct {
		a, b string
		want bool
	}{
		{`{"v":null}`, `{"v":""}`, true},
		{`{"v":[]}`, `{}`, true},
		{`{"v":{"x":""}}`, `{"v":null}`, true},
		{`{"v":{"x":1}}`, `{"v":{"x":1,"y":""}}`, true},
		{`{"v":{"x":1}}`, `{"v":{"x":1,"y":2}}`, false},
		{`{"v":{"x":1,"y":2}}`, `{"v":{"x":1}}`, false},
		{`{"v":[{"id":"a"}]}`, `{"v":[{"id":"b"}]}`, false},
		{`{"v":false}`, `{"v":null}`, false},
		{`{"v":{"x":1}}`, `{"v":"x"}`, false},
	} {
		if got := same(object(t, tc.a)["v"], object(t, tc.b)["v"]); got != tc.want {
			t.Errorf("same(%s, %s) = %v", tc.a, tc.b, got)
		}
	}
}

// Add-ons an env var turns on are held back only while what they refuse is so:
// one that refused another held back itself is on, and none is let on that
// keeps another off.
func TestHoldingBackSeveral(t *testing.T) {
	const yaml = "\nauth:\n  secretsEncryptionKey: key\n  google: x\n" +
		"ran:\n  enabled: true\none:\n  enabled: false\n  google: null\ntwo:\n  enabled: false\n  google: null\nthree:\n  enabled: false\n  google: null\n"
	names := []string{"one", "two", "three"}
	for name, tc := range map[string]struct {
		// refuses says whether the add-on refuses to run beside those on.
		refuses func(block string, on map[string]bool) bool
		on      string
	}{
		"none refuses": {func(string, map[string]bool) bool { return false }, "one two three"},
		"all refuse":   {func(string, map[string]bool) bool { return true }, ""},
		"the first refuses one that is refused": {func(b string, on map[string]bool) bool {
			return b == "one" && on["two"] || b == "two"
		}, "one three"},
		"let on, one is needed by another": {func(b string, on map[string]bool) bool {
			return b == "one" && !on["two"] || b == "two" && on["three"] || b == "three"
		}, "one two"},
		"two that refuse each other": {func(b string, on map[string]bool) bool {
			return b == "one" && on["two"] || b == "two" && on["one"]
		}, "one three"},
		"one makes another that is on refuse": {func(b string, on map[string]bool) bool {
			return b == "one" && on["two"] || b == "two" || b == "ran" && on["one"]
		}, "three"},
		"one that has been on refuses whatever is off": {func(b string, on map[string]bool) bool { return b == "ran" }, "one two three"},
	} {
		t.Run(name, func(t *testing.T) {
			addOns, adopts := map[string]entity.AppConfigurationAddOn{"ran": {Name: "ran"}}, []Adoption{}
			for _, b := range names {
				addOns[b] = entity.AppConfigurationAddOn{Name: b, EnabledEnv: "AGENTRQ_" + strings.ToUpper(b)}
				adopts = append(adopts, Adoption{FromBlock: "auth", From: []string{"google"}, Block: b, To: []string{"google"}})
			}
			running := func(cfg config.Service) map[string]bool {
				on := map[string]bool{"ran": true}
				for _, b := range names {
					var block struct{ Enabled bool }
					if err := cfg.Populate(b, &block); err != nil {
						t.Fatal(err)
					}
					on[b] = block.Enabled
				}
				return on
			}
			c, err := New(Params{DB: dbConn{testDB(t)}, Base: testBase(t, yaml), Key: testKey, Check: func(config.Service) error { return nil }, Adopts: adopts, AddOns: addOns,
				CheckAddOn: func(b string, cfg config.Service) error {
					if on := running(cfg); on[b] && tc.refuses(b, on) {
						return fmt.Errorf("%s refuses", b)
					}
					return nil
				}})
			if err != nil {
				t.Fatal(err)
			}
			cfg, err := c.Load(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			var on []string
			for _, b := range names {
				if running(cfg)[b] {
					on = append(on, b)
				}
			}
			if got := strings.Join(on, " "); got != tc.on {
				t.Errorf("on: %q, want %q", got, tc.on)
			}
			c.AddOnsBuilt(nil)
			for _, b := range names {
				if reason := c.(*controller).addOn(b).OffReason; (reason == "") != slices.Contains(on, b) {
					t.Errorf("%s is off for %q", b, reason)
				}
			}
			if name == "one makes another that is on refuse" {
				if got := c.(*controller).addOn("one").OffReason; got != "with it on, ran refuses its settings: ran refuses" {
					t.Errorf("one is off for %q", got)
				}
			}
		})
	}
}

// A server that runs without an add-on it ran with before records that it is
// off again, whether or not it was built with it.
func TestAnAddOnOffAgainIsRecorded(t *testing.T) {
	ctx := context.Background()
	db := testDB(t)
	start := func(on ...string) {
		t.Helper()
		c := adopting(t, db, withGoogle+authnBlock)
		mustLoad(t, c)
		if err := c.AddOnsOn(ctx, on); err != nil {
			t.Fatal(err)
		}
	}
	for _, step := range []struct {
		on   []string
		want string
	}{
		{[]string{"authn"}, `{"authn":{"":{"own":true}}}`},
		{nil, `{"authn":{"":{"off":true,"own":true}}}`},
		{[]string{"authn"}, `{"authn":{"":{"own":true}}}`},
	} {
		start(step.on...)
		if got := plainRows(t, db)[adoptedKey]; got != step.want {
			t.Fatalf("with %v on, adopted = %s, want %s", step.on, got, step.want)
		}
		// Recorded, it is written no more: a new nonce fails a save in flight.
		var before, after model.AppConfiguration
		db.First(&before, "config_key = ?", adoptedKey)
		start(step.on...)
		db.First(&after, "config_key = ?", adoptedKey)
		if before.Nonce == "" || before.Nonce != after.Nonce {
			t.Fatalf("with %v on again, the record was written again", step.on)
		}
	}
}

// One not running that is still turned on, by what is stored or by its env var,
// keeps its record: only turning it off marks it off again.
func TestAnAddOnOnButNotRunningStaysRecordedAsOn(t *testing.T) {
	ctx := context.Background()
	for name, tc := range map[string]struct{ yaml, env string }{
		"by what is stored": {strings.Replace(authnBlock, "enabled: false", "enabled: true", 1), ""},
		"by its env var":    {authnBlock, "AGENTRQ_AUTHN_ENABLED"},
	} {
		t.Run(name, func(t *testing.T) {
			if tc.env != "" {
				t.Setenv(tc.env, "true")
			}
			db := testDB(t)
			for _, on := range [][]string{{"authn"}, nil} {
				c, err := New(Params{DB: dbConn{db}, Base: testBase(t, withGoogle+tc.yaml), Key: testKey, Check: func(config.Service) error { return nil },
					AddOns: map[string]entity.AppConfigurationAddOn{"authn": {Name: "authn", EnabledEnv: tc.env}}})
				if err != nil {
					t.Fatal(err)
				}
				mustLoad(t, c)
				if err := c.AddOnsOn(ctx, on); err != nil {
					t.Fatal(err)
				}
				if got, want := plainRows(t, db)[adoptedKey], `{"authn":{"":{"own":true}}}`; got != want {
					t.Fatalf("with %v running, adopted = %s, want %s", on, got, want)
				}
			}
		})
	}
}

// One that refuses the config now stored is not recorded as on, and the log
// says so.
func TestAnAddOnThatRefusesWhatIsStoredIsNotRecorded(t *testing.T) {
	ctx := context.Background()
	db := testDB(t)
	refuses := false
	c, err := New(Params{DB: dbConn{db}, Base: testBase(t, withGoogle+authnBlock), Key: testKey, Check: func(config.Service) error { return nil },
		CheckAddOn: func(string, config.Service) error {
			if refuses {
				return errors.New("half a client")
			}
			return nil
		}})
	if err != nil {
		t.Fatal(err)
	}
	mustLoad(t, c)
	var log bytes.Buffer
	before := zlog.Logger
	zlog.Logger = zerolog.New(&log)
	defer func() { zlog.Logger = before }()
	refuses = true
	if err := c.AddOnsOn(ctx, []string{"authn"}); err != nil {
		t.Fatal(err)
	}
	if got, ok := plainRows(t, db)[adoptedKey]; ok {
		t.Errorf("recorded: %s", got)
	}
	for _, want := range []string{`"block":"authn"`, "half a client", "not recorded"} {
		if !strings.Contains(log.String(), want) {
			t.Errorf("the log lacks %s: %s", want, log.String())
		}
	}
}

// A group kept for a value at a setting with no old one says so, where another
// of its settings had one that was not taken over.
func TestAGroupKeptForASettingWithNoSourceIsWarnedOf(t *testing.T) {
	var log bytes.Buffer
	old := zlog.Logger
	zlog.Logger = zerolog.New(&log)
	t.Cleanup(func() { zlog.Logger = old })
	const yaml = "\nauth:\n  secretsEncryptionKey: key\n  google: {id: src}\nauthn:\n  enabled: false\n  google: {id: null, tenant: null}\n"
	db := testDB(t)
	before := adopting(t, db, yaml)
	mustLoad(t, before)
	mustSave(t, before, "authn", `{"enabled":false,"google":{"id":null,"tenant":"mine"}}`)
	var adopts []Adoption
	for _, path := range [][]string{{"google", "id"}, {"google", "tenant"}} {
		adopts = append(adopts, Adoption{FromBlock: "auth", From: path, Block: "authn", To: path})
	}
	mustLoad(t, adopting(t, db, yaml, adopts...))
	for _, want := range []string{`"setting":"authn.google.tenant"`, errOwnValue.Error()} {
		if !strings.Contains(log.String(), want) {
			t.Errorf("the log lacks %s: %s", want, &log)
		}
	}
}
