// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package appconfig

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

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

// A server that has run starts on what it has, one from before the config was
// stored too.
func TestAServerThatHasRunStartsOnAnExampleSecret(t *testing.T) {
	for name, before := range map[string]any{"its config is stored": nil, "it has an account": &model.User{ID: 5, Email: "a@example.com"}, "it has a workspace": &model.Workspace{ID: 6, Name: "w"}} {
		t.Run(name, func(t *testing.T) {
			db := testDB(t)
			if before != nil {
				if err := db.Create(before).Error; err != nil {
					t.Fatal(err)
				}
			} else {
				row := newTestController(t, db, testBase(t, secretsYAML("x", "y")), nil).(*controller).row("auth", map[string]any{"apiJwtSecret": example, "mcpJwtSecret": example, "allowedRedirectDomains": ""})
				if err := db.Create(&row).Error; err != nil {
					t.Fatal(err)
				}
			}
			c := newTestController(t, db, testBase(t, secretsYAML(example, example)), nil)
			svc, err := c.Load(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			var auth struct {
				API string `yaml:"apiJwtSecret"`
				MCP string `yaml:"mcpJwtSecret"`
			}
			if err := svc.Populate("auth", &auth); err != nil || auth.API != example || auth.MCP != example {
				t.Fatalf("it runs with %+v, %v: want what it has", auth, err)
			}
			b := authBlock(t, c)
			if !reflect.DeepEqual(b.SecretsToReplace, []string{"apiJwtSecret", "mcpJwtSecret"}) || strings.Contains(string(b.Value), example) {
				t.Errorf("the admin page is sent %+v, %s", b.SecretsToReplace, b.Value)
			}
		})
	}
}

// stillOnExamples is a server that has run on the example for both secrets.
func stillOnExamples(t *testing.T) Controller {
	t.Helper()
	db := testDB(t)
	if err := db.Create(&model.User{ID: 5, Email: "a@example.com"}).Error; err != nil {
		t.Fatal(err)
	}
	return loaded(t, db, secretsYAML(example, example), nil)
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

// Each secret is replaced by itself, and until then every other setting of
// the block is saved as before. The page is told which wait for a restart.
func TestSecretsAreReplacedOneByOne(t *testing.T) {
	c := stillOnExamples(t)
	for _, step := range []struct {
		value          string
		left, replaced []string
	}{
		{`{"apiJwtSecret":"` + SecretMask + `","mcpJwtSecret":"` + SecretMask + `","allowedRedirectDomains":"example.com"}`, []string{"apiJwtSecret", "mcpJwtSecret"}, nil},
		{`{"allowedRedirectDomains":"example.org"}`, []string{"apiJwtSecret", "mcpJwtSecret"}, nil},
		{`{"apiJwtSecret":"own-1","mcpJwtSecret":"` + SecretMask + `"}`, []string{"mcpJwtSecret"}, []string{"apiJwtSecret"}},
		{`{"mcpJwtSecret":"own-2"}`, nil, []string{"apiJwtSecret", "mcpJwtSecret"}},
	} {
		saved, err := c.Update(context.Background(), entity.UpdateAppConfigurationRequest{Key: "auth", Reason: "why", Value: json.RawMessage(step.value)})
		if err != nil {
			t.Fatalf("%s: %v", step.value, err)
		}
		if !reflect.DeepEqual(saved.SecretsToReplace, step.left) || !reflect.DeepEqual(authBlock(t, c).SecretsToReplace, step.left) {
			t.Errorf("%s: left to replace %v, want %v", step.value, saved.SecretsToReplace, step.left)
		}
		if !reflect.DeepEqual(saved.SecretsReplaced, step.replaced) || !reflect.DeepEqual(authBlock(t, c).SecretsReplaced, step.replaced) {
			t.Errorf("%s: waiting for the restart %v, want %v", step.value, saved.SecretsReplaced, step.replaced)
		}
	}
	if _, err := c.Load(context.Background()); err != nil || authBlock(t, c).SecretsReplaced != nil {
		t.Errorf("after the restart: %v, %v", err, authBlock(t, c).SecretsReplaced)
	}
}

// A rollback puts every other setting back, and leaves a secret of the
// operator's own where the version had an example.
func TestARollbackKeepsASecretOfTheOperatorsOwn(t *testing.T) {
	c := stillOnExamples(t)
	secrets := func() [2]string {
		_, stored, err := c.(*controller).stored(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		block, _ := decodeObject(stored["auth"])
		return [2]string{fmt.Sprint(block["apiJwtSecret"]), fmt.Sprint(block["mcpJwtSecret"])}
	}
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
		if b.SecretsToReplace != nil {
			t.Errorf("%s: %v", b.Key, b.SecretsToReplace)
		}
	}
	if !security.UsableJWTSecret(SecretMask) {
		t.Error("a mask counts as an example, so a save that keeps a secret would be refused")
	}
}

// An earlier release stored a blank secret and refused to start. Once the
// operator sets one, the server starts; a secret that is stored stays.
func TestASecretThatWasNeverSetIsTakenFromTheEnv(t *testing.T) {
	for name, tc := range map[string]struct {
		stored [2]any
		yaml   string
		want   [2]string
	}{
		"both blank":              {[2]any{"", ""}, secretsYAML("own-1", "own-2"), [2]string{"own-1", "own-2"}},
		"both null":               {[2]any{nil, nil}, secretsYAML("own-1", "own-2"), [2]string{"own-1", "own-2"}},
		"one blank":               {[2]any{"stored", ""}, secretsYAML("own-1", "own-2"), [2]string{"stored", "own-2"}},
		"an example stays":        {[2]any{example, example}, secretsYAML("own-1", "own-2"), [2]string{example, example}},
		"spaces, which it ran on": {[2]any{" ", " "}, secretsYAML("own-1", "own-2"), [2]string{" ", " "}},
		"never an example's":      {[2]any{"", ""}, secretsYAML(example, example), [2]string{"", ""}},
		"nor nothing":             {[2]any{"", ""}, "auth:\n  apiJwtSecret:\n  mcpJwtSecret:\n  allowedRedirectDomains: \"\"\n", [2]string{"", ""}},
	} {
		t.Run(name, func(t *testing.T) {
			db := testDB(t)
			c := newTestController(t, db, testBase(t, tc.yaml), nil).(*controller)
			row := c.row("auth", map[string]any{"apiJwtSecret": tc.stored[0], "mcpJwtSecret": tc.stored[1], "allowedRedirectDomains": ""})
			if err := db.Create(&row).Error; err != nil {
				t.Fatal(err)
			}
			if _, err := c.Load(context.Background()); err != nil {
				t.Fatal(err)
			}
			_, stored, err := c.stored(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			block, _ := decodeObject(stored["auth"])
			if got := [2]string{fmt.Sprint(block["apiJwtSecret"]), fmt.Sprint(block["mcpJwtSecret"])}; got != tc.want {
				t.Errorf("stored %q, want %q", got, tc.want)
			}
		})
	}
}
