// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package appconfig

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"gorm.io/gorm"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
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
		if got := plainRows(t, db)[adoptedKey]; got != `{"authn":{"google":{"own":true}}}` {
			t.Fatalf("adopted = %s", got)
		}
	}
	mustSave(t, c, "auth", `{"google":{"clientId":"next"}}`)
	more := Adoption{FromBlock: "auth", From: []string{"google", "clientId"}, Block: "authn", To: []string{"more", "id"}}
	mustLoad(t, adopting(t, db, withGoogle+authnBlock+"  more:\n    id: null\n    other: 1\n", adoptGoogle, more))
	if got := plainRows(t, db)["authn"]; got != `{"enabled":false,"google":{"clientId":"yaml","clientSecret":null},"more":{"id":"next","other":1}}` {
		t.Errorf("authn = %s", got)
	}

	// None that adopts anything is on: nothing is even read.
	if err := (&controller{adopts: []Adoption{adoptGoogle}}).AddOnsOn(ctx, []string{"other"}); err != nil {
		t.Error(err)
	}
	fresh := testDB(t)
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
	if err := c.AddOnsOn(ctx, []string{"authn"}); err == nil || !strings.Contains(err.Error(), "cannot decrypt it") {
		t.Errorf("AddOnsOn: %v", err)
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
		"an empty one over a value": {`{"g":{"x":"a"},"l":[1]}`, `{"g":{"x":""},"l":[]}`, `{}`, `{"g":{"x":"a"},"l":[1]}`},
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
