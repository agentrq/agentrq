// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/service/auth"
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
			warnSignInMoves(cfg)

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

// The server itself logs it as it starts, once, and only with a provider set.
// The start stops right after, at Sentry's DSN, so nothing it runs in the
// background still logs when the test puts the logger back.
func TestTheAppWarnsThatSignInMoves(t *testing.T) {
	for id, want := range map[string]int{"": 0, "google-cid": 1} {
		t.Run("client id "+id, func(t *testing.T) {
			cfg := testConfig(t, func(cfg *Config) {
				cfg.InTest = true // keeps the logger the test set
				cfg.Sentry = SentryConfig{Enabled: true, DSN: "not a dsn"}
				cfg.Auth.Google.ClientID, cfg.Auth.GitHub.ClientID, cfg.Auth.OAuth2Providers = id, "", nil
			})
			log := captureLog(t)
			if _, err := New(cfg); err == nil || !strings.Contains(err.Error(), "sentry.dsn") {
				t.Fatalf("New = %v, want it stopped at sentry.dsn", err)
			}
			if got := strings.Count(log.String(), auth.SignInMovesNotice); got != want {
				t.Errorf("logged %d times, want %d: %s", got, want, log)
			}
		})
	}
}
