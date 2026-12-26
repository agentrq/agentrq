// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/agentrq/agentrq/backend/addon"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/service/auth"
	"github.com/agentrq/agentrq/backend/internal/service/config"
)

const (
	googleIDEnv     = "AGENTRQ_ACCOUNTS_OAUTH2_CLI_GOOGLE_CLIENT_ID"
	googleSecretEnv = "AGENTRQ_ACCOUNTS_OAUTH2_CLI_GOOGLE_CLIENT_SECRET"
	githubIDEnv     = "AGENTRQ_ACCOUNTS_OAUTH2_CLI_GITHUB_CLIENT_ID"
	githubSecretEnv = "AGENTRQ_ACCOUNTS_OAUTH2_CLI_GITHUB_CLIENT_SECRET"
)

// A sign-in provider as an admin saves it, with an id and a secret of its own.
const (
	savedProviders = `"oauth2Providers":[{"id":"okta","name":"Okta","clientId":"okta-cid","clientSecret":"okta-sec",` +
		`"authUrl":"https://okta.example/a","tokenUrl":"https://okta.example/t","userInfoUrl":"https://okta.example/u","scopes":["openid"],"iconUrl":""}]`
	savedGoogle = `"google":{"clientId":"google-cid","clientSecret":"google-sec"}`
	savedGitHub = `"github":{"clientId":"github-cid","clientSecret":"github-sec"}`
)

// A start warns once, naming the providers people sign in with and never an
// id or a secret, whether env vars set them or only an admin did.
func TestWarnSignInMoves(t *testing.T) {
	for _, tc := range []struct {
		name  string
		env   map[string]string
		saved string // the auth settings an admin saves before the start
		want  []string
	}{
		{name: "no provider"},
		{name: "Google, from env", env: map[string]string{googleIDEnv: "google-cid", googleSecretEnv: "google-sec"}, want: []string{"Google"}},
		{name: "GitHub, from env", env: map[string]string{githubIDEnv: "github-cid", githubSecretEnv: "github-sec"}, want: []string{"GitHub"}},
		{name: "Google, saved by an admin only", saved: savedGoogle, want: []string{"Google"}},
		{name: "GitHub, saved by an admin only", saved: savedGitHub, want: []string{"GitHub"}},
		{name: "another, saved by an admin only", saved: savedProviders, want: []string{"Okta"}},
		{
			name:  "all together",
			env:   map[string]string{googleIDEnv: "google-cid", googleSecretEnv: "google-sec", githubIDEnv: "github-cid", githubSecretEnv: "github-sec"},
			saved: savedProviders, want: []string{"Google", "GitHub", "Okta"},
		},
		{
			name:  "set in env, then removed by an admin",
			env:   map[string]string{googleIDEnv: "google-cid", googleSecretEnv: "google-sec"},
			saved: `"google":{"clientId":"","clientSecret":""}`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setConfigEnv(t)
			t.Setenv("AGENTRQ_SQLITE_DSN", t.TempDir()+"/agentrq.db")
			for _, k := range []string{googleIDEnv, googleSecretEnv, githubIDEnv, githubSecretEnv} {
				t.Setenv(k, tc.env[k])
			}
			cfg, err := Load(bundledConfig(t))
			if err != nil {
				t.Fatal(err)
			}
			if tc.saved != "" {
				saveAuth(t, cfg, tc.saved)
				cfg.DB.Close(context.Background())
				if cfg, err = Load(bundledConfig(t)); err != nil {
					t.Fatal(err)
				}
			}
			defer cfg.DB.Close(context.Background())

			log := captureLog(t)
			warnSignInMoves(cfg, nil)

			got := log.String()
			if len(tc.want) == 0 {
				if got != "" {
					t.Fatalf("a server with no provider logged %q", got)
				}
				return
			}
			var line struct {
				Level     string
				Message   string
				Providers []string
			}
			if err := json.Unmarshal([]byte(got), &line); err != nil {
				t.Fatalf("not one line: %v: %q", err, got)
			}
			if line.Level != "warn" || line.Message != auth.SignInMovesNotice || !slices.Equal(line.Providers, tc.want) {
				t.Errorf("logged %+v, want a warning naming %q", line, tc.want)
			}
			for _, secret := range []string{"-cid", "-sec", "jwt-from-env", "root-1", "okta.example"} {
				if strings.Contains(got, secret) {
					t.Errorf("the line holds %q: %s", secret, got)
				}
			}
		})
	}
}

// saveAuth saves settings over the stored auth block, as the admin page does.
func saveAuth(t *testing.T, cfg Config, settings string) {
	t.Helper()
	blocks, err := cfg.AppConfig.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(blocks, func(b entity.AppConfiguration) bool { return b.Key == "auth" })
	value := map[string]any{}
	for _, part := range []string{string(blocks[i].Value), "{" + settings + "}"} {
		if err := json.Unmarshal([]byte(part), &value); err != nil {
			t.Fatal(err)
		}
	}
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cfg.AppConfig.Update(context.Background(), entity.UpdateAppConfigurationRequest{Reason: "why", Key: "auth", Value: raw}); err != nil {
		t.Fatal(err)
	}
}

// Only the providers no add-on that is on has taken over are named.
func TestTheWarningLeavesOutProvidersTakenOver(t *testing.T) {
	var all Config
	all.Auth.Google.ClientID, all.Auth.GitHub.ClientID, all.Auth.OAuth2Providers = "g", "gh", []auth.OAuth2Provider{{Name: "Okta"}}
	from := func(block string, paths ...string) (out []addon.Adoption) {
		for _, p := range paths {
			out = append(out, addon.Adoption{Block: block, Path: p, To: strings.Split(p, ".")[0]})
		}
		return out
	}
	on := []builtAddOn{{name: "authn"}}
	for name, tc := range map[string]struct {
		adopts []addon.Adoption
		on     []builtAddOn
		want   string
	}{
		"all":                {from("auth", "google", "github", "oauth2Providers"), on, ""},
		"linked, not on":     {from("auth", "google", "github", "oauth2Providers"), []builtAddOn{{name: "other"}}, `["Google","GitHub","Okta"]`},
		"only Google":        {from("auth", "google"), on, `["GitHub","Okta"]`},
		"only GitHub":        {from("auth", "github"), on, `["Google","Okta"]`},
		"only the others":    {from("auth", "oauth2Providers"), on, `["Google","GitHub"]`},
		"another block's":    {from("admin", "google", "github"), on, `["Google","GitHub","Okta"]`},
		"another setting":    {from("auth", "google.clientSecret"), on, `["Google","GitHub","Okta"]`},
		"none, an add-on on": {nil, on, `["Google","GitHub","Okta"]`},
	} {
		t.Run(name, func(t *testing.T) {
			a := signInAddOn()
			a.Defaults = []byte("enabled: false\ngoogle: {clientId: null}\ngithub: {clientId: null}\noauth2Providers: []\n")
			a.Adopts = tc.adopts
			withAddOns(t, a)
			log := captureLog(t)
			warnSignInMoves(all, tc.on)
			if tc.want == "" && log.Len() > 0 || !strings.Contains(log.String(), tc.want) {
				t.Errorf("logged %q, want it to name %s", log, tc.want)
			}
		})
	}
}

// The server itself logs it as it starts, once, and only with a provider set
// that no add-on it runs with has taken over: one that is off, or that its
// license does not cover, signs nobody in. The start stops right after, at a
// folder it cannot make, so nothing it runs in the background still logs when
// the test puts the logger back.
func TestTheAppWarnsThatSignInMoves(t *testing.T) {
	for name, tc := range map[string]struct {
		id          string
		on, licence bool
		want        int
	}{
		"no provider":             {"", false, true, 0},
		"the add-on off":          {"google-cid", false, true, 1},
		"the add-on on":           {"google-cid", true, true, 0},
		"the add-on not licensed": {"google-cid", true, false, 1},
	} {
		t.Run(name, func(t *testing.T) {
			a := signInAddOn()
			if !tc.licence {
				a.Build = func(addon.Host) (addon.Parts, error) { return addon.Parts{}, addon.ErrNotLicensed }
			}
			withAddOns(t, a)
			cfg := testConfig(t, func(cfg *Config) {
				cfg.InTest = true // keeps the logger the test set
				cfg.Auth.Google.ClientID, cfg.Auth.GitHub.ClientID, cfg.Auth.OAuth2Providers = tc.id, "", nil
				svc, err := config.Overlay(cfg.ConfigSvc, map[string][]byte{"authn": fmt.Appendf(nil, "enabled: %t", tc.on)})
				if err != nil {
					t.Fatal(err)
				}
				cfg.ConfigSvc = svc
			})
			if err := os.WriteFile(filepath.Join(cfg.Storage.StorageDir, addOnFilesDir), nil, 0o600); err != nil {
				t.Fatal(err)
			}
			log := captureLog(t)
			if _, err := New(cfg); err == nil || !strings.Contains(err.Error(), "add-on teams files") {
				t.Fatalf("New = %v, want it stopped at the add-on files", err)
			}
			if got := strings.Count(log.String(), auth.SignInMovesNotice); got != tc.want {
				t.Errorf("logged %d times, want %d: %s", got, tc.want, log)
			}
		})
	}
}
