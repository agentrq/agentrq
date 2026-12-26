// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package appconfig

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/service/config"
)

const providersYAML = `
auth:
  google:
    clientSecret: ${T_GOOGLE_SECRET}
  github:
    clientSecret: ${T_GITHUB_SECRET}
  oauth2Providers:
    - id: gitlab
      clientSecret: ${T_GITLAB_SECRET}
`

const maskedProviders = `{"github":{"clientSecret":"••••••••"},"google":{"clientSecret":"••••••••"},"oauth2Providers":[{"clientSecret":"••••••••","id":"gitlab"}]}`

// clientSecrets are the secrets a server started with cfg signs people in
// with: Google's, GitHub's and the listed provider's.
func clientSecrets(t *testing.T, cfg config.Service) [3]string {
	t.Helper()
	type client struct {
		ClientSecret string `yaml:"clientSecret"`
	}
	var auth struct {
		Google          client   `yaml:"google"`
		GitHub          client   `yaml:"github"`
		OAuth2Providers []client `yaml:"oauth2Providers"`
	}
	if err := cfg.Populate("auth", &auth); err != nil {
		t.Fatal(err)
	}
	return [3]string{auth.Google.ClientSecret, auth.GitHub.ClientSecret, auth.OAuth2Providers[0].ClientSecret}
}

func shownBlock(t *testing.T, c Controller, key string) string {
	t.Helper()
	list, err := c.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, b := range list {
		if b.Key == key {
			return string(b.Value)
		}
	}
	t.Fatalf("no block %s", key)
	return ""
}

// A client secret from an env var is masked whatever yaml reads it as, and
// the server uses it as it was written, before and after the page saves it
// unchanged.
func TestASecretFromEnvIsMaskedAndExactWhateverItReadsAs(t *testing.T) {
	ctx := context.Background()
	for _, secret := range []string{"123456", "0012345", "0089", "123456789012345678901234567890", "18446744073709551615",
		"100000000000000000000", "true", "1.5", "1.50", "1234567.5", "0.00001", "1e5", "1e-7", "1e+06", "1e+21", "0x1f", "1_000", ".inf", "2024-01-01", "abc"} {
		t.Run(secret, func(t *testing.T) {
			for _, name := range []string{"T_GOOGLE_SECRET", "T_GITHUB_SECRET", "T_GITLAB_SECRET"} {
				t.Setenv(name, secret)
			}
			db := testDB(t)
			c := newTestController(t, db, testBase(t, providersYAML), nil)
			want := [3]string{secret, secret, secret}
			cfg, err := c.Load(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if got := clientSecrets(t, cfg); got != want {
				t.Fatalf("the server uses %q, want %q", got, want)
			}
			if got := shownBlock(t, c, "auth"); got != maskedProviders {
				t.Fatalf("shown = %s", got)
			}

			row := plainRows(t, db)["auth"]
			got, err := c.Update(ctx, entity.UpdateAppConfigurationRequest{Reason: "why", Key: "auth", Value: json.RawMessage(maskedProviders)})
			if err != nil {
				t.Fatal(err)
			}
			if string(got.Value) != maskedProviders || string(got.Changes) != "[]" {
				t.Fatalf("saved unchanged: %s, changes %s", got.Value, got.Changes)
			}
			if after := plainRows(t, db)["auth"]; after != row {
				t.Fatalf("saved unchanged, stored %s, was %s", after, row)
			}
			if cfg, err = c.Load(ctx); err != nil || clientSecrets(t, cfg) != want {
				t.Fatalf("after the save the server uses %q (%v)", clientSecrets(t, cfg), err)
			}
		})
	}
}

// One saved on the page is masked too, sent as text or as a number, and so
// is each version a rollback puts back.
func TestASecretSavedAsDigitsIsNeverShown(t *testing.T) {
	ctx := context.Background()
	db := testDB(t)
	c := newTestController(t, db, testBase(t, providersYAML), nil)
	if _, err := c.Load(ctx); err != nil {
		t.Fatal(err)
	}
	for _, sent := range []string{`"0012345"`, `123450099`} {
		value := strings.ReplaceAll(maskedProviders, `"••••••••"`, sent)
		got, err := c.Update(ctx, entity.UpdateAppConfigurationRequest{Reason: "why", Key: "auth", Value: json.RawMessage(value)})
		if err != nil {
			t.Fatal(err)
		}
		if string(got.Value) != maskedProviders || strings.Contains(string(got.Changes), "12345") || !strings.Contains(string(got.Changes), "google.clientSecret") {
			t.Fatalf("saved %s: shown %s, changes %s", sent, got.Value, got.Changes)
		}
		if shown := shownBlock(t, c, "auth"); shown != maskedProviders {
			t.Fatalf("saved %s, shown %s", sent, shown)
		}
		if row := plainRows(t, db)["auth"]; row != value {
			t.Fatalf("stored %s, want %s", row, value)
		}
	}
	versions := histories(t, c).Histories
	back, err := c.Rollback(ctx, entity.RollbackAppConfigurationRequest{Reason: "why", Version: versions[0].Version})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(back.Changes), "12345") {
		t.Fatalf("the rollback shows a secret: %s", back.Changes)
	}
	cfg, err := c.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got := clientSecrets(t, cfg); got != [3]string{"0012345", "0012345", "0012345"} {
		t.Fatalf("rolled back to %q", got)
	}
}

// The mask goes by the setting's own name: a switch, a list and a list of
// blocks are secret, a group's settings go by theirs, and what is unset stays
// as it is.
func TestASecretOfAnyTypeIsMaskedAndKept(t *testing.T) {
	ctx := context.Background()
	db := testDB(t)
	yaml := `
addon:
  tokens: [7001, 7002]
  passwords: [{id: a, value: 7003, token: 7005}, {id: a, value: 7006}]
  secret: {password: 7004, enabled: true}
  apiKey: false
  privateKey: 0
  noToken: null
  noTokens: []
  limit: 7
`
	const shown = `{"apiKey":"••••••••","limit":7,"noToken":null,"noTokens":[],"passwords":"••••••••","privateKey":"••••••••","secret":{"enabled":true,"password":"••••••••"},"tokens":"••••••••"}`
	c := newTestController(t, db, testBase(t, yaml), nil)
	if _, err := c.Load(ctx); err != nil {
		t.Fatal(err)
	}
	if got := shownBlock(t, c, "addon"); got != shown {
		t.Fatalf("shown = %s", got)
	}
	row := plainRows(t, db)["addon"]
	update := func(value string) *entity.AppConfiguration {
		t.Helper()
		got, err := c.Update(ctx, entity.UpdateAppConfigurationRequest{Reason: "why", Key: "addon", Value: json.RawMessage(value)})
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(got.Value)+string(got.Changes), "700") {
			t.Fatalf("a secret sent back: %s, changes %s", got.Value, got.Changes)
		}
		return got
	}
	// Saved as shown, or left out: every one is kept as it was.
	update(shown)
	if got := plainRows(t, db)["addon"]; got != row {
		t.Fatalf("saved unchanged: %s, was %s", got, row)
	}
	update(`{"limit":7,"noToken":null,"noTokens":[],"secret":{"enabled":true}}`)
	if got := plainRows(t, db)["addon"]; got != row {
		t.Fatalf("left out: %s, was %s", got, row)
	}
	// A list typed over is a list again, as the page edits any other one.
	for typed, want := range map[string]string{`"c, d,"`: `["c","d"]`, `""`: `[]`, `["e"]`: `["e"]`, `5`: `5`,
		`["••••••••","t2"]`: `[7001,7002,"t2"]`, `"t0, ••••••••"`: `["t0",7001,7002]`} {
		update(strings.Replace(shown, `"tokens":"••••••••"`, `"tokens":`+typed, 1))
		if want := strings.Replace(row, `[7001,7002]`, want, 1); plainRows(t, db)["addon"] != want {
			t.Fatalf("typed %s: stored %s, want %s", typed, plainRows(t, db)["addon"], want)
		}
		if _, err := c.Rollback(ctx, entity.RollbackAppConfigurationRequest{Reason: "why", Version: histories(t, c).Histories[0].Version}); err != nil {
			t.Fatal(err)
		}
	}
}

// A number or a switch typed over on the page, which sends a text, is one
// again, while a text that is no exact number stays as it was typed.
func TestASecretTypedOverKeepsItsType(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct{ was, typed, want string }{
		{"5", "10", "10"}, {"5", "0012345", `"0012345"`}, {"5", "99999999999999999999", `"99999999999999999999"`}, {"5", "abc", `"abc"`},
		{"true", "false", "false"}, {"false", "true", "true"}, {"true", "1", `"1"`}, {"text", "10", `"10"`},
	} {
		db := testDB(t)
		c := newTestController(t, db, testBase(t, "addon:\n  token: "+tc.was+"\n"), nil)
		if _, err := c.Load(ctx); err != nil {
			t.Fatal(err)
		}
		if _, err := c.Update(ctx, entity.UpdateAppConfigurationRequest{Reason: "why", Key: "addon", Value: json.RawMessage(`{"token":"` + tc.typed + `"}`)}); err != nil {
			t.Fatal(err)
		}
		if got := plainRows(t, db)["addon"]; got != `{"token":`+tc.want+`}` {
			t.Errorf("%s typed over %s: stored %s", tc.typed, tc.was, got)
		}
	}
}

// Blocks of one id, or an empty one, each keep their own secret when saved as
// shown.
func TestSecretsInAListWithIDsAlikeAreKeptAsShown(t *testing.T) {
	ctx := context.Background()
	db := testDB(t)
	c := newTestController(t, db, testBase(t, `addon: {list: [{id: "", n: a, token: ta}, {id: "", n: b, token: 2}, {id: x, n: c, token: tc}, {id: x, n: d, token: 4}]}`), nil)
	if _, err := c.Load(ctx); err != nil {
		t.Fatal(err)
	}
	row := plainRows(t, db)["addon"]
	if _, err := c.Update(ctx, entity.UpdateAppConfigurationRequest{Reason: "why", Key: "addon", Value: json.RawMessage(shownBlock(t, c, "addon"))}); err != nil {
		t.Fatal(err)
	}
	if got := plainRows(t, db)["addon"]; got != row {
		t.Fatalf("saved unchanged: %s, was %s", got, row)
	}
	// One of two shown alike removed: whose secret the other has is unknown,
	// so it has none. Those that differ keep theirs, wherever they are now.
	for _, tc := range []struct{ stored, sent, want string }{
		{`[{"token":"A"},{"token":"B"}]`, `[{"token":"••••••••"}]`, `[{"token":""}]`},
		{`[{"token":"A"},{"token":"B"}]`, `[{"token":"••••••••"},{"token":"C"}]`, `[{"token":""},{"token":"C"}]`},
		{`[{"id":"x","token":"A"},{"id":"x","token":"B"}]`, `[{"id":"x","token":"••••••••"},{"id":"x","token":"C"}]`, `[{"id":"x","token":""},{"id":"x","token":"C"}]`},
		{`[{"token":"A"},{"token":"B"},{"token":"D"}]`, `[{"token":"C"},{"token":"••••••••"},{"token":"••••••••"},{"token":"••••••••"}]`, `[{"token":"C"},{"token":"A"},{"token":"B"},{"token":"D"}]`},
		// One of two with the same id edited: its id does not tell either.
		{`[{"id":"x","token":"A"},{"id":"x","token":"B"}]`, `[{"id":"x","token":"••••••••"},{"id":"x","n":"new","token":"••••••••"}]`, `[{"id":"x","token":""},{"id":"x","n":"new","token":""}]`},
		// The mask is never stored, in a group either.
		{`[{"auth":{"token":"A"}},{"auth":{"token":"B"}}]`, `[{"auth":{"token":"••••••••"}}]`, `[{"auth":{"token":""}}]`},
		{`[{"n":"a"}]`, `[{"n":"a","tokens":["••••••••","t"]}]`, `[{"n":"a","tokens":["t"]}]`},
		// A list in a list.
		{`[[{"token":"A"}],[{"token":5}]]`, `[[{"token":"••••••••"}],[{"token":"••••••••"}],[{"token":"••••••••"}]]`, `[[{"token":"A"}],[{"token":5}],[{"token":""}]]`},
		{`[{"n":"a","token":"A"},{"n":"b","token":"B"}]`, `[{"n":"b","token":"••••••••"}]`, `[{"n":"b","token":"B"}]`},
	} {
		for _, list := range []string{tc.stored, tc.sent} {
			got, err := c.Update(ctx, entity.UpdateAppConfigurationRequest{Reason: "why", Key: "addon", Value: json.RawMessage(`{"list":` + list + `}`)})
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(got.Value), `"A"`) || strings.Contains(string(got.Value), "5") {
				t.Fatalf("a secret sent back: %s", got.Value)
			}
		}
		if got := plainRows(t, db)["addon"]; got != `{"list":`+tc.want+`}` {
			t.Fatalf("sent %s over %s, stored %s", tc.sent, tc.stored, got)
		}
	}
}

// A block in a list with no id keeps its secret when it is saved as shown,
// and has none to keep once it is another.
func TestASecretInAListWithoutIDsIsKeptAsShown(t *testing.T) {
	ctx := context.Background()
	db := testDB(t)
	c := newTestController(t, db, testBase(t, "addon:\n  on: false\n  accounts: [{name: a, token: 123}, {name: b, token: tb}, plain]\n"), nil)
	if _, err := c.Load(ctx); err != nil {
		t.Fatal(err)
	}
	if got := shownBlock(t, c, "addon"); got != `{"accounts":[{"name":"a","token":"••••••••"},{"name":"b","token":"••••••••"},"plain"],"on":false}` {
		t.Fatalf("shown = %s", got)
	}
	for _, tc := range []struct{ sent, want string }{
		{`{"on":true,"accounts":[{"name":"a","token":"••••••••"},{"name":"b","token":"••••••••"},"plain",{"name":"c","token":"tc"}]}`,
			`{"accounts":[{"name":"a","token":123},{"name":"b","token":"tb"},"plain",{"name":"c","token":"tc"}],"on":true}`},
		{`{"on":true,"accounts":[{"name":"b","token":"••••••••"},{"name":"b","token":"••••••••"},{"name":"d","token":"••••••••"}]}`,
			`{"accounts":[{"name":"b","token":"tb"},{"name":"b","token":"tb"},{"name":"d","token":""}],"on":true}`},
	} {
		if _, err := c.Update(ctx, entity.UpdateAppConfigurationRequest{Reason: "why", Key: "addon", Value: json.RawMessage(tc.sent)}); err != nil {
			t.Fatal(err)
		}
		if got := plainRows(t, db)["addon"]; got != tc.want {
			t.Fatalf("stored %s, want %s", got, tc.want)
		}
	}
}
