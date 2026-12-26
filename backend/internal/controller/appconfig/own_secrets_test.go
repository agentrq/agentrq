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
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/rs/zerolog"
	zlog "github.com/rs/zerolog/log"
	"gorm.io/gorm"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/service/security"
)

const example = "CHANGE-ME-TO-A-LONG-RANDOM-SECRET-32-CHARS-MIN"

func secretsYAML(api, mcp string) string {
	return fmt.Sprintf("auth:\n  apiJwtSecret: %q\n  mcpJwtSecret: %q\n  allowedRedirectDomains: \"\"\n", api, mcp)
}

func authBlock(t *testing.T, c Controller) entity.AppConfiguration {
	t.Helper()
	blocks, err := c.List(context.Background())
	if err != nil || len(blocks) != 1 {
		t.Fatalf("List = %+v, %v", blocks, err)
	}
	return blocks[0]
}

// Refused again at the next try: a refused start stores nothing that would
// make the server look like one that has run.
func TestANewServerDoesNotStartOnAnExampleSecret(t *testing.T) {
	for name, yaml := range map[string]string{
		"an example for both": secretsYAML(example, example), "for people's alone": secretsYAML(example, "own-2"), "for agents' alone": secretsYAML("own-1", " agentrq-secret-change-me "),
		"empty": secretsYAML("", ""), "spaces": secretsYAML("  ", "  "), "unset": "auth:\n  apiJwtSecret:\n  mcpJwtSecret:\n",
	} {
		t.Run(name, func(t *testing.T) {
			db := testDB(t)
			for range 2 {
				_, err := newTestController(t, db, testBase(t, yaml), nil).Load(context.Background())
				if !errors.Is(err, errNewServerSecret) || strings.Contains(err.Error(), example) {
					t.Fatalf("Load = %v", err)
				}
				if rows := plainRows(t, db); len(rows) != 0 {
					t.Fatalf("stored %v", rows)
				}
			}
			if _, err := newTestController(t, db, testBase(t, secretsYAML("own-1", "own-2")), nil).Load(context.Background()); err != nil {
				t.Fatalf("with secrets of its own: %v", err)
			}
		})
	}
}

func TestANewServersConfigThatCannotBeReadStopsIt(t *testing.T) {
	db := testDB(t)
	if _, err := newTestController(t, db, testBase(t, "auth: text\n"), nil).Load(context.Background()); err == nil || !strings.HasPrefix(err.Error(), "auth: ") {
		t.Errorf("Load = %v", err)
	}
	if sqlDB, _ := db.DB(); sqlDB.Close() != nil {
		t.Fatal("close")
	}
	if _, err := newTestController(t, db, testBase(t, secretsYAML("a", "b")), nil).Load(context.Background()); err == nil || !strings.HasPrefix(err.Error(), "read config: ") {
		t.Errorf("Load on a closed database = %v", err)
	}
}

// A server that has run gets new secrets where it had an example, one from
// before the config was stored too, and the page is told which.
func TestAServerThatHasRunGetsSecretsOfItsOwn(t *testing.T) {
	for name, before := range map[string]any{"its config is stored": nil, "it has an earlier release's account": &model.User{ID: 5, Email: "a@example.com"}, "it has a workspace": &model.Workspace{ID: 6, Name: "w"}} {
		t.Run(name, func(t *testing.T) {
			db := testDB(t)
			if before == nil {
				before = authRow(t, db, example, example)
			}
			if _, ok := before.(*model.User); ok {
				if err := db.AutoMigrate(&model.User{}); err != nil {
					t.Fatal(err)
				}
			}
			if err := db.Create(before).Error; err != nil {
				t.Fatal(err)
			}
			c := loaded(t, db, secretsYAML(example, example), nil)
			for _, secret := range storedSecrets(t, c.(*controller)) {
				if !security.UsableJWTSecret(secret) {
					t.Error("it still runs on an example")
				}
			}
			if b := authBlock(t, c); !reflect.DeepEqual(b.SecretsRenewed, []string{"apiJwtSecret", "mcpJwtSecret"}) || strings.Contains(string(b.Value), example) {
				t.Errorf("the admin page is sent %+v, %s", b.SecretsRenewed, b.Value)
			}
			if b := authBlock(t, loaded(t, db, secretsYAML(example, example), nil)); b.SecretsRenewed != nil {
				t.Errorf("after the next start it is still sent %v", b.SecretsRenewed)
			}
		})
	}
}

// authRow is the auth block as an earlier release stored it.
func authRow(t *testing.T, db *gorm.DB, api, mcp any) *model.AppConfiguration {
	t.Helper()
	row := newTestController(t, db, testBase(t, secretsYAML("x", "y")), nil).(*controller).row("auth", map[string]any{"apiJwtSecret": api, "mcpJwtSecret": mcp, "allowedRedirectDomains": ""})
	return &row
}

// stillOnExamples is a server on the example for both secrets, as before
// v0.29.0: not loaded, as that replaces them.
func stillOnExamples(t *testing.T) Controller {
	t.Helper()
	db := testDB(t)
	if err := db.Create(authRow(t, db, example, example)).Error; err != nil {
		t.Fatal(err)
	}
	return newTestController(t, db, testBase(t, secretsYAML(example, example)), nil)
}

func TestAnExampleSecretCannotBeSaved(t *testing.T) {
	for name, c := range map[string]Controller{"on a server that has one": stillOnExamples(t), "on one with its own": loaded(t, testDB(t), secretsYAML("own-1", "own-2"), nil)} {
		for _, value := range []string{example, " " + strings.ToLower(example), "", " "} {
			for _, field := range []string{"apiJwtSecret", "mcpJwtSecret"} {
				sent, _ := json.Marshal(map[string]any{field: value})
				_, err := c.Update(context.Background(), entity.UpdateAppConfigurationRequest{Key: "auth", Reason: "why", Value: sent})
				var refused *entity.AppConfigurationError
				if !errors.As(err, &refused) || refused.Message != "auth."+field+": "+errSavedSecret.Error() {
					t.Errorf("%s, %s %q: %v", name, field, value, err)
				}
			}
		}
	}
}

// A secret sent back masked, or left out, does not stop the save of the
// block's other settings.
func TestASaveThatKeepsTheSecretsIsTaken(t *testing.T) {
	c := loaded(t, testDB(t), secretsYAML("own-1", "own-2"), nil)
	save(t, c, "auth", `{"apiJwtSecret":"`+SecretMask+`","mcpJwtSecret":"`+SecretMask+`","allowedRedirectDomains":"example.com"}`)
	save(t, c, "auth", `{"allowedRedirectDomains":"example.org"}`)
	if got := storedSecrets(t, c.(*controller)); got != [2]string{"own-1", "own-2"} {
		t.Error("a save that kept the secrets changed them")
	}
}

// A rollback puts every other setting back, and leaves a secret of the
// operator's own where the version had an example.
func TestARollbackKeepsASecretOfTheOperatorsOwn(t *testing.T) {
	c := stillOnExamples(t)
	secrets := func() [2]string { return storedSecrets(t, c.(*controller)) }
	back := func(version int64) error {
		_, err := c.Rollback(context.Background(), entity.RollbackAppConfigurationRequest{Version: version, Reason: "back"})
		return err
	}
	save(t, c, "auth", `{"allowedRedirectDomains":"example.com"}`) // 2
	if err := back(1); err != nil || secrets() != [2]string{example, example} {
		t.Fatalf("a rollback on the examples: %v, %v", err, secrets())
	} // 3
	save(t, c, "auth", `{"apiJwtSecret":"own-1","allowedRedirectDomains":"example.org"}`) // 4
	save(t, c, "auth", `{"apiJwtSecret":"own-3"}`)                                        // 5
	if err := back(2); err != nil || secrets() != [2]string{"own-3", example} {
		t.Errorf("to a version with the examples: %v, %v", err, secrets())
	}
	if !strings.Contains(string(authBlock(t, c).Value), `"allowedRedirectDomains":"example.com"`) {
		t.Errorf("the other settings are not back: %s", authBlock(t, c).Value)
	}
	if err := back(4); err != nil || secrets() != [2]string{"own-1", example} {
		t.Errorf("to a version with a secret of its own: %v, %v", err, secrets())
	}
	if err := back(4); err == nil || err.Error() != errSameAsCurrent.Error() {
		t.Errorf("to the same again: %v", err)
	}
}

func TestOnlyTheSecretsThatHaveToBeTheOperatorsOwnAreChecked(t *testing.T) {
	c := loaded(t, testDB(t), "auth:\n  apiJwtSecret: own\n  note: change-me\nsmtp:\n  password: change-me\n", nil)
	blocks, err := c.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, b := range blocks {
		if b.SecretsRenewed != nil {
			t.Errorf("%s: %v", b.Key, b.SecretsRenewed)
		}
	}
	if !security.UsableJWTSecret(SecretMask) {
		t.Error("a mask counts as an example, so a save that keeps a secret would be refused")
	}
}

// An earlier release stored a blank secret and refused to start. Once the
// operator sets one, the server starts with it; one of its own that is stored
// stays, and anything else is made anew.
func TestASecretThatWasNeverSetIsTakenFromTheEnv(t *testing.T) {
	for name, tc := range map[string]struct {
		stored [2]any
		yaml   string
		want   [2]string
	}{
		"both blank":                {[2]any{"", ""}, secretsYAML("own-1", "own-2"), [2]string{"own-1", "own-2"}},
		"both null":                 {[2]any{nil, nil}, secretsYAML("own-1", "own-2"), [2]string{"own-1", "own-2"}},
		"one blank":                 {[2]any{"stored", ""}, secretsYAML("own-1", "own-2"), [2]string{"stored", "own-2"}},
		"an example":                {[2]any{example, example}, secretsYAML("own-1", "own-2"), [2]string{"new", "new"}},
		"spaces, which it ran on":   {[2]any{" ", " "}, secretsYAML("own-1", "own-2"), [2]string{"new", "new"}},
		"blank, and an example set": {[2]any{"", ""}, secretsYAML(example, example), [2]string{"new", "new"}},
		"blank, and none set":       {[2]any{"", ""}, "auth:\n  apiJwtSecret:\n  mcpJwtSecret:\n  allowedRedirectDomains: \"\"\n", [2]string{"new", "new"}},
	} {
		t.Run(name, func(t *testing.T) {
			db := testDB(t)
			if err := db.Create(authRow(t, db, tc.stored[0], tc.stored[1])).Error; err != nil {
				t.Fatal(err)
			}
			got := storedSecrets(t, loaded(t, db, tc.yaml, nil).(*controller))
			for i, want := range tc.want {
				if was := fmt.Sprint(tc.stored[i]); want == "new" && (got[i] == was || got[i] == example || len(got[i]) != 64) || want != "new" && got[i] != want {
					t.Errorf("secret %d is not %s", i, want)
				}
			}
		})
	}
}

// logged is a controller, not loaded yet, and what it logs.
func logged(t *testing.T, db *gorm.DB, yaml string) (*controller, *bytes.Buffer) {
	t.Helper()
	var log bytes.Buffer
	old := zlog.Logger
	zlog.Logger = zerolog.New(&log)
	t.Cleanup(func() { zlog.Logger = old })
	c := newTestController(t, db, testBase(t, yaml), nil).(*controller)
	return c, &log
}

func storedSecrets(t *testing.T, c *controller) [2]string {
	t.Helper()
	_, stored, err := c.stored(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	block, _ := decodeObject(stored["auth"])
	return [2]string{fmt.Sprint(block["apiJwtSecret"]), fmt.Sprint(block["mcpJwtSecret"])}
}

// A server that has run gets new secrets once, each of its own, where it had
// an example; the log names them and shows none.
func TestExampleSecretsAreRenewedOnce(t *testing.T) {
	for name, tc := range map[string]struct {
		api, mcp string
		want     []string
	}{
		"both": {example, "", []string{"auth.apiJwtSecret", "auth.mcpJwtSecret"}}, "people's": {example, "own-2", []string{"auth.apiJwtSecret"}},
		"agents'": {"own-1", example, []string{"auth.mcpJwtSecret"}}, "none": {"own-1", "own-2", nil},
	} {
		t.Run(name, func(t *testing.T) {
			db := testDB(t)
			if err := errors.Join(db.AutoMigrate(&model.User{}), db.Create(&model.User{ID: 5, Email: "a@example.com"}).Error); err != nil {
				t.Fatal(err)
			}
			c, log := logged(t, db, secretsYAML(tc.api, tc.mcp))
			svc, err := c.Load(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			got := storedSecrets(t, c)
			for i, was := range []string{tc.api, tc.mcp} {
				if renewed := got[i] != was; renewed == security.UsableJWTSecret(was) || renewed && len(got[i]) != 64 {
					t.Errorf("secret %d: renewed %v", i, renewed)
				}
				if strings.Contains(log.String(), got[i]) || was != "" && strings.Contains(log.String(), was) {
					t.Errorf("the log shows a secret: %s", log)
				}
			}
			if got[0] == got[1] {
				t.Error("one secret for both")
			}
			var auth map[string]any
			if err := svc.Populate("auth", &auth); err != nil || auth["apiJwtSecret"] != got[0] || auth["mcpJwtSecret"] != got[1] {
				t.Errorf("the server runs with others than are stored: %v", err)
			}
			var line map[string]any
			lines := 0
			for l := range strings.Lines(log.String()) {
				if strings.Contains(l, `"action":"admin.config.secret.rotate"`) {
					lines++
					if err := json.Unmarshal([]byte(l), &line); err != nil {
						t.Fatal(err)
					}
				}
			}
			if lines != min(len(tc.want), 1) {
				t.Fatalf("%d lines: %s", lines, log)
			}
			if lines == 1 {
				msg := fmt.Sprint(line["message"])
				if fmt.Sprint(line["settings"]) != fmt.Sprint(tc.want) || !strings.Contains(msg, "a new "+strings.Join(tc.want, " and ")+",") || !strings.Contains(msg, "Restart every other instance") {
					t.Errorf("the line is %v", line)
				}
				for setting, after := range afterRenewal {
					if strings.Contains(msg, after) != slices.Contains(tc.want, setting) {
						t.Errorf("what to do after %s: %s", setting, msg)
					}
				}
			}

			again, log := logged(t, db, secretsYAML(tc.api, tc.mcp))
			if _, err := again.Load(context.Background()); err != nil || storedSecrets(t, again) != got || strings.Contains(log.String(), "secret.rotate") {
				t.Errorf("the next start changed them: %v, %s", err, log)
			}
		})
	}
}

// Where the new secrets can't be stored, the old ones stay, and nothing says
// otherwise; the next start renews them.
func TestARenewalThatIsNotStoredChangesNothing(t *testing.T) {
	db := testDB(t)
	if err := db.Create(authRow(t, db, example, example)).Error; err != nil {
		t.Fatal(err)
	}
	broken := true
	db.Callback().Create().After("gorm:create").Register("break", func(tx *gorm.DB) {
		if broken {
			tx.AddError(errors.New("disk full"))
		}
	})
	c, log := logged(t, db, secretsYAML(example, example))
	if _, err := c.Load(context.Background()); err == nil || strings.Contains(log.String(), "secret.rotate") {
		t.Fatalf("Load = %v, logged %s", err, log)
	}
	broken = false
	if got := storedSecrets(t, c); got != [2]string{example, example} {
		t.Fatal("a renewal that failed left something stored")
	}
	if _, err := c.Load(context.Background()); err != nil || storedSecrets(t, c)[0] == example {
		t.Errorf("the next start: %v", err)
	}
}

// A new server is refused, not given secrets: its operator has yet to choose.
func TestANewServerIsNotGivenSecrets(t *testing.T) {
	c, _ := logged(t, testDB(t), secretsYAML(example, example))
	if _, err := c.Load(context.Background()); !errors.Is(err, errNewServerSecret) {
		t.Errorf("Load = %v", err)
	}
}

// It is yaml's until one is stored, then the stored one whatever yaml says.
func TestStored(t *testing.T) {
	db := testDB(t)
	c := newTestController(t, db, testBase(t, secretsYAML("own-1", "own-2")), nil)
	read := func(want string) {
		t.Helper()
		stored, err := c.Stored(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		var auth struct {
			MCPJWTSecret string `yaml:"mcpJwtSecret"`
		}
		if err := stored.Populate("auth", &auth); err != nil || auth.MCPJWTSecret != want {
			t.Errorf("stored %q, %v; want %q", auth.MCPJWTSecret, err, want)
		}
	}
	read("own-2")
	if err := db.Create(authRow(t, db, "own-3", "own-4")).Error; err != nil {
		t.Fatal(err)
	}
	read("own-4")
	if err := db.Migrator().DropTable(&model.AppConfiguration{}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Stored(t.Context()); err == nil {
		t.Error("read without a table")
	}
}

// The auth block says how many accounts cannot sign in, as long as there are
// any.
func TestTheAuthBlockCountsTheUnusedAccounts(t *testing.T) {
	c := loaded(t, testDB(t), secretsYAML("own-1", "own-2"), nil)
	for _, n := range []int64{0, 3} {
		c.AccountsUnused(n)
		if got := authBlock(t, c).UnusedAccounts; got != n {
			t.Errorf("counts %d, want %d", got, n)
		}
	}
}
