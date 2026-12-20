// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package teams

import (
	"errors"
	"os"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/agentrq/agentrq/backend/addons/teams/teamskill"
)

// yamlConfig is a config whose blocks are yaml, or a failure.
type yamlConfig struct {
	yaml string
	err  error
}

func (c yamlConfig) Populate(block string, v any) error {
	if c.err != nil {
		return c.err
	}
	var all map[string]yaml.Node
	if err := yaml.Unmarshal([]byte(c.yaml), &all); err != nil {
		return err
	}
	n, ok := all[block]
	if !ok {
		return nil
	}
	return n.Decode(v)
}

// expanded is Defaults with each ${VAR:default} filled in from the env, as
// the server fills in an add-on's defaults: an unquoted value is typed by
// what it expands to.
func expanded(t *testing.T) string {
	t.Helper()
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte(Defaults), &doc); err != nil {
		t.Fatal(err)
	}
	var expand func(n *yaml.Node)
	expand = func(n *yaml.Node) {
		for _, c := range n.Content {
			expand(c)
		}
		if n.Kind == yaml.ScalarNode && strings.Contains(n.Value, "$") {
			n.Value = os.Expand(n.Value, func(p string) string {
				name, def, _ := strings.Cut(p, ":")
				if v, ok := os.LookupEnv(name); ok {
					return v
				}
				return def
			})
			if n.Style == 0 {
				n.Tag = ""
			}
		}
	}
	expand(&doc)
	out, err := yaml.Marshal(map[string]*yaml.Node{Block: doc.Content[0]})
	if err != nil {
		t.Fatal(err)
	}
	return string(out)
}

// The env var of each setting, by its key.
var teamsEnv = map[string]string{
	"enabled":                 "AGENTRQ_TEAMS_ENABLED",
	"maxInvitesPerDay":        "AGENTRQ_TEAMS_MAX_INVITES_PER_DAY",
	"maxInvitesPerUserPerDay": "AGENTRQ_TEAMS_MAX_INVITES_PER_USER_PER_DAY",
	"maxTeamsPerUser":         "AGENTRQ_TEAMS_MAX_TEAMS_PER_USER",
	"emailInvites":            "AGENTRQ_TEAMS_EMAIL_INVITES",
	"maxSkillsPerWorkspace":   "AGENTRQ_TEAMS_MAX_SKILLS_PER_WORKSPACE",
}

// unsetEnv unsets every setting's env var for the test.
func unsetEnv(t *testing.T) {
	for _, name := range teamsEnv {
		t.Setenv(name, "")
		os.Unsetenv(name) // t.Setenv restores it
	}
}

// enabled is the block's enabled, which the server reads, not the add-on.
func enabled(t *testing.T, y string) any {
	t.Helper()
	var b map[string]map[string]any
	if err := yaml.Unmarshal([]byte(y), &b); err != nil {
		t.Fatal(err)
	}
	return b[Block]["enabled"]
}

// With no env, Teams is off, invitations are emailed, a team may send ten a
// day and an account twenty, an account may be in any number of teams, and
// a team workspace holds a hundred skills.
func TestDefaultsWithNoEnv(t *testing.T) {
	unsetEnv(t)
	y := expanded(t)
	got, err := load(yamlConfig{yaml: y})
	if err != nil {
		t.Fatal(err)
	}
	want := Config{MaxInvitesPerDay: 10, MaxInvitesPerUserPerDay: 20, MaxTeamsPerUser: 0, MaxSkillsPerWorkspace: 100, EmailInvites: true}
	if got != want {
		t.Errorf("teams = %+v with no env, want %+v", got, want)
	}
	if on := enabled(t, y); on != false {
		t.Errorf("enabled = %v with no env, want false", on)
	}
	// Every setting has its env var, and nothing else is set.
	var b map[string]map[string]any
	if err := yaml.Unmarshal([]byte(y), &b); err != nil {
		t.Fatal(err)
	}
	for key := range b[Block] {
		if teamsEnv[key] == "" {
			t.Errorf("%s has no env var", key)
		}
	}
	if len(b[Block]) != len(teamsEnv) {
		t.Errorf("the defaults set %d keys, want %d", len(b[Block]), len(teamsEnv))
	}
}

// Each setting comes from its env var.
func TestDefaultsComeFromTheEnv(t *testing.T) {
	for _, tc := range []struct {
		key, env string
		read     func(Config) any
		want     any
	}{
		{"maxInvitesPerDay", "25", func(c Config) any { return c.MaxInvitesPerDay }, 25},
		{"maxInvitesPerDay", "0", func(c Config) any { return c.MaxInvitesPerDay }, 0},
		{"maxInvitesPerUserPerDay", "50", func(c Config) any { return c.MaxInvitesPerUserPerDay }, 50},
		{"maxInvitesPerUserPerDay", "0", func(c Config) any { return c.MaxInvitesPerUserPerDay }, 0},
		{"maxTeamsPerUser", "3", func(c Config) any { return c.MaxTeamsPerUser }, 3},
		{"emailInvites", "false", func(c Config) any { return c.EmailInvites }, false},
		{"emailInvites", "true", func(c Config) any { return c.EmailInvites }, true},
		{"maxSkillsPerWorkspace", "7", func(c Config) any { return c.maxSkills() }, 7},
		// 0 is the default cap.
		{"maxSkillsPerWorkspace", "0", func(c Config) any { return c.maxSkills() }, teamskill.DefaultSkillsPerWorkspace},
	} {
		t.Run(tc.key+"="+tc.env, func(t *testing.T) {
			unsetEnv(t)
			t.Setenv(teamsEnv[tc.key], tc.env)
			got, err := load(yamlConfig{yaml: expanded(t)})
			if err != nil {
				t.Fatal(err)
			}
			if v := tc.read(got); v != tc.want {
				t.Errorf("%s = %v with %q, want %v", tc.key, v, tc.env, tc.want)
			}
		})
	}
	unsetEnv(t)
	t.Setenv("AGENTRQ_TEAMS_ENABLED", "true")
	if on := enabled(t, expanded(t)); on != true {
		t.Errorf("enabled = %v with true, want true", on)
	}
}

// A negative limit is refused, naming its key, on a save and at a start
// alike; a config that cannot be read is refused too.
func TestCheckRefusesANegativeLimit(t *testing.T) {
	for _, key := range []string{"maxInvitesPerDay", "maxInvitesPerUserPerDay", "maxTeamsPerUser", "maxSkillsPerWorkspace"} {
		y := "teams:\n  " + key + ": -1\n"
		if err := check(yamlConfig{yaml: y}); err == nil || !strings.Contains(err.Error(), "teams."+key+": -1 is negative") {
			t.Errorf("%s: -1 = %v", key, err)
		}
		if _, err := build(testHostOf(yamlConfig{yaml: y})); err == nil || !strings.Contains(err.Error(), "teams."+key+":") {
			t.Errorf("building with %s: -1 = %v", key, err)
		}
	}
	unreadable := errors.New("unreadable")
	if err := check(yamlConfig{err: unreadable}); !errors.Is(err, unreadable) {
		t.Errorf("an unreadable config: %v", err)
	}
	if err := check(yamlConfig{yaml: "teams:\n  enabled: true\n"}); err != nil {
		t.Errorf("a block with no limit: %v", err)
	}
}
