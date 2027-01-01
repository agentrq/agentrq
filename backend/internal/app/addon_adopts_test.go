// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/rs/zerolog"
	zlog "github.com/rs/zerolog/log"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/internal/controller/appconfig"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/service/config"
)

// signInAddOn is an add-on that takes over the sign-in providers.
func signInAddOn() addon.AddOn {
	return addon.AddOn{
		Name: "authn", Block: "authn",
		Defaults: []byte(`enabled: false
google:
  clientId: ${AGENTRQ_ACCOUNTS_OAUTH2_CLI_GOOGLE_CLIENT_ID}
  clientSecret: ${AGENTRQ_ACCOUNTS_OAUTH2_CLI_GOOGLE_CLIENT_SECRET}
github:
  clientId: ${AGENTRQ_ACCOUNTS_OAUTH2_CLI_GITHUB_CLIENT_ID}
  clientSecret: ${AGENTRQ_ACCOUNTS_OAUTH2_CLI_GITHUB_CLIENT_SECRET}
oauth2Providers: []
`),
		Adopts: []addon.Adoption{
			{Block: "auth", Path: "google", To: "google"},
			{Block: "auth", Path: "github", To: "github"},
			{Block: "auth", Path: "oauth2Providers", To: "oauth2Providers"},
		},
		Build: func(addon.Host) (addon.Parts, error) { return addon.Parts{}, nil },
	}
}

// withProviders is the server's own config as a release that signed people in
// with providers itself had it.
func withProviders(t *testing.T) config.Service {
	t.Helper()
	const at = "  allowedRedirectDomains: ${AGENTRQ_AUTH_ALLOWED_REDIRECT_DOMAINS:}\n"
	const providers = `  google:
    clientId: ${AGENTRQ_ACCOUNTS_OAUTH2_CLI_GOOGLE_CLIENT_ID}
    clientSecret: ${AGENTRQ_ACCOUNTS_OAUTH2_CLI_GOOGLE_CLIENT_SECRET}
  github:
    clientId: ${AGENTRQ_ACCOUNTS_OAUTH2_CLI_GITHUB_CLIENT_ID}
    clientSecret: ${AGENTRQ_ACCOUNTS_OAUTH2_CLI_GITHUB_CLIENT_SECRET}
  oauth2Providers: []
`
	dir := filepath.Join("..", "..", "cmd", "server", "_config")
	files := fstest.MapFS{}
	for _, name := range []string{"base.yaml", "development.yaml"} {
		raw, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		if name == "base.yaml" {
			before, after, ok := strings.Cut(string(raw), at)
			if !ok {
				t.Fatal("base.yaml no longer has auth.allowedRedirectDomains")
			}
			raw = []byte(before + at + providers + after)
		}
		files["_config/"+name] = &fstest.MapFile{Data: raw}
	}
	svc, err := config.NewFS(files)
	if err != nil {
		t.Fatal(err)
	}
	return svc
}

// providers are a block's sign-in providers.
type providers struct {
	Google          client   `yaml:"google"`
	GitHub          client   `yaml:"github"`
	OAuth2Providers []client `yaml:"oauth2Providers"`
}

type client struct {
	ID           string `yaml:"id"`
	ClientID     string `yaml:"clientId"`
	ClientSecret string `yaml:"clientSecret"`
}

func (p providers) String() string {
	out := fmt.Sprintf("google %s/%s github %s/%s", p.Google.ClientID, p.Google.ClientSecret, p.GitHub.ClientID, p.GitHub.ClientSecret)
	for _, o := range p.OAuth2Providers {
		out += " " + o.ID + "/" + o.ClientSecret
	}
	return out
}

// upgrade is a server restarted on one database, release after release.
type upgrade struct {
	t   *testing.T
	log *bytes.Buffer
}

// onEachDatabase runs test on a new SQLite database, and on Postgres when
// there is one, with Google and GitHub set up in env vars.
func onEachDatabase(t *testing.T, test func(u *upgrade)) {
	for name, useDB := range configDatabases(t) {
		t.Run(name, func(t *testing.T) {
			setConfigEnv(t)
			useDB(t)
			for k, v := range map[string]string{"GOOGLE_CLIENT_ID": "env-id", "GOOGLE_CLIENT_SECRET": "env-secret", "GITHUB_CLIENT_ID": "", "GITHUB_CLIENT_SECRET": ""} {
				t.Setenv("AGENTRQ_ACCOUNTS_OAUTH2_CLI_"+k, v)
			}
			u := &upgrade{t: t, log: &bytes.Buffer{}}
			old := zlog.Logger
			zlog.Logger = zerolog.New(zerolog.SyncWriter(u.log))
			t.Cleanup(func() { zlog.Logger = old })
			test(u)
			// Whatever a start does with a secret, its log never holds one. A
			// slow machine logs the making of a table, with its columns' names.
			for line := range strings.Lines(u.log.String()) {
				if strings.Contains(line, "secret") && !strings.Contains(line, `"sql":"CREATE TABLE `) {
					t.Errorf("a secret in the log: %s", line)
				}
			}
		})
	}
}

// start runs do on the server started with c and the add-ons linked.
func (u *upgrade) start(c func(*testing.T) config.Service, linked []addon.AddOn, do func(cfg Config)) {
	u.t.Helper()
	withAddOns(u.t, linked...)
	cfg, err := Load(c(u.t))
	if err != nil {
		u.t.Fatal(err)
	}
	defer cfg.DB.Close(context.Background())
	if do != nil {
		do(cfg)
	}
}

// refused is a start the config stops, before anything is stored.
func (u *upgrade) refused(c func(*testing.T) config.Service, linked []addon.AddOn, want string) {
	u.t.Helper()
	withAddOns(u.t, linked...)
	cfg, err := Load(c(u.t))
	if err == nil {
		cfg.DB.Close(context.Background())
	}
	if err == nil || !strings.Contains(err.Error(), want) {
		u.t.Errorf("the start: %v, want %q", err, want)
	}
}

func (u *upgrade) save(cfg Config, key, value string) {
	u.t.Helper()
	if _, err := cfg.AppConfig.Update(context.Background(), entity.UpdateAppConfigurationRequest{Reason: "why", Key: key, Value: json.RawMessage(value)}); err != nil {
		u.t.Fatal(err)
	}
}

// turn saves the add-on's block as the admin page does, whole and with its
// secrets masked, with enabled changed.
func (u *upgrade) turn(cfg Config, on bool) {
	u.t.Helper()
	for _, b := range mustList(u.t, cfg.AppConfig) {
		if b.Key != "authn" {
			continue
		}
		var block map[string]any
		if err := json.Unmarshal(b.Value, &block); err != nil {
			u.t.Fatal(err)
		}
		block["enabled"] = on
		value, _ := json.Marshal(block)
		u.save(cfg, "authn", string(value))
	}
}

// served records what a server that listens with the add-on on does.
func (u *upgrade) served(cfg Config) {
	u.t.Helper()
	if err := recordAddOnsOn(context.Background(), cfg.AppConfig, []builtAddOn{{name: "authn"}})(); err != nil {
		u.t.Fatal(err)
	}
}

// want compares a block's providers in the config the server runs with.
func (u *upgrade) want(cfg Config, block, want string) {
	u.t.Helper()
	var got providers
	if err := cfg.ConfigSvc.Populate(block, &got); err != nil {
		u.t.Fatal(err)
	}
	if got.String() != want {
		u.t.Errorf("%s has %s, want %s", block, got, want)
	}
}

// rows is the stored config as it is in the database, encrypted.
func (u *upgrade) rows(cfg Config) []model.AppConfiguration {
	u.t.Helper()
	var rows []model.AppConfiguration
	if err := cfg.DB.Conn(context.Background()).Order("config_key").Find(&rows).Error; err != nil {
		u.t.Fatal(err)
	}
	return rows
}

const (
	savedAuth = `{"apiJwtSecret":"••••••••","mcpJwtSecret":"••••••••","rootLoginEnabled":false,"allowedRedirectDomains":"",
		"google":{"clientId":"admin-id","clientSecret":"admin-secret"},"github":{"clientId":"gh-id","clientSecret":"gh-secret"},
		"oauth2Providers":[{"id":"okta","name":"Okta","clientId":"okta-id","clientSecret":"okta-secret","authUrl":"https://okta.example/a","tokenUrl":"https://okta.example/t","userInfoUrl":"https://okta.example/u","scopes":["openid","email"]}]}`
	fromEnv    = "google env-id/env-secret github /"
	fromAdmin  = "google admin-id/admin-secret github gh-id/gh-secret okta/okta-secret"
	noProvider = "google / github /"
)

func onlySignIn() []addon.AddOn { return []addon.AddOn{signInAddOn()} }

// What an add-on that adopts nothing leaves of the providers an admin saved,
// once the release that drops them starts: nothing the server reads. This is
// the loss Adopts prevents.
func TestDroppedProvidersAreLostToAnAddOnThatAdoptsNone(t *testing.T) {
	onEachDatabase(t, func(u *upgrade) {
		u.start(withProviders, nil, func(cfg Config) { u.save(cfg, "auth", savedAuth) })
		a := signInAddOn()
		a.Adopts = nil
		u.start(bundledConfig, []addon.AddOn{a}, func(cfg Config) {
			u.want(cfg, "auth", noProvider)
			u.want(cfg, "authn", fromEnv)
		})
	})
}

// The providers reach the add-on's block, on or off, over the release that
// drops them, whether they came from env vars or an admin saved them; its
// page masks them, the rows hold them encrypted, and the next start changes
// nothing.
func TestAnAddOnAdoptsTheProvidersOnUpgrade(t *testing.T) {
	for name, tc := range map[string]struct{ saved, want string }{
		"from env vars": {"", fromEnv},
		"saved":         {savedAuth, fromAdmin},
		"cleared": {`{"apiJwtSecret":"••••••••","mcpJwtSecret":"••••••••","google":{"clientId":"","clientSecret":""},"github":{"clientId":"","clientSecret":""},"oauth2Providers":[]}`,
			noProvider},
	} {
		t.Run(name, func(t *testing.T) {
			onEachDatabase(t, func(u *upgrade) {
				u.start(withProviders, nil, func(cfg Config) {
					if tc.saved != "" {
						u.save(cfg, "auth", tc.saved)
					}
				})
				var first []model.AppConfiguration
				u.start(bundledConfig, onlySignIn(), func(cfg Config) {
					u.want(cfg, "authn", tc.want)
					u.want(cfg, "auth", noProvider)
					for _, b := range mustList(u.t, cfg.AppConfig) {
						if strings.HasPrefix(b.Key, "_") || strings.Contains(string(b.Value), "-secret") {
							u.t.Errorf("the admin page is sent %s: %s", b.Key, b.Value)
						}
					}
					first = u.rows(cfg)
					for _, r := range first {
						if strings.Contains(r.Val, "secret") {
							u.t.Errorf("%s is stored in clear", r.ConfigKey)
						}
					}
				})
				u.start(bundledConfig, onlySignIn(), func(cfg Config) {
					if !slices.Equal(u.rows(cfg), first) {
						u.t.Error("the second start wrote to the config")
					}
					u.want(cfg, "authn", tc.want)
				})
			})
		})
	}
}

// A server that ran a release with neither the providers nor the add-on
// kept them aside, through restarts, for one that adopts them later.
func TestAnAddOnAdoptsProvidersSetAsideEarlier(t *testing.T) {
	onEachDatabase(t, func(u *upgrade) {
		u.start(withProviders, nil, func(cfg Config) { u.save(cfg, "auth", savedAuth) })
		for range 2 {
			u.start(bundledConfig, nil, func(cfg Config) { u.want(cfg, "auth", noProvider) })
		}
		u.start(bundledConfig, onlySignIn(), func(cfg Config) { u.want(cfg, "authn", fromAdmin) })
	})
}

// An older release run in between signs in with the providers an admin saved,
// not with those in env vars, and what an admin changes or clears there is
// what the add-on takes over next; one that already followed them too.
func TestAnOlderReleaseInBetweenKeepsTheAdminsProviders(t *testing.T) {
	const cleared = `{"apiJwtSecret":"••••••••","mcpJwtSecret":"••••••••","google":{"clientId":"late-id","clientSecret":"late-secret"},"github":{"clientId":"","clientSecret":""},"oauth2Providers":[]}`
	for name, linked := range map[string][]addon.AddOn{"without the add-on": nil, "with it": onlySignIn()} {
		for change, tc := range map[string]struct{ saved, want string }{
			"unchanged": {"", fromAdmin},
			"changed":   {cleared, "google late-id/late-secret github /"},
		} {
			t.Run(name+", "+change, func(t *testing.T) {
				onEachDatabase(t, func(u *upgrade) {
					u.start(withProviders, nil, func(cfg Config) { u.save(cfg, "auth", savedAuth) })
					// An admin's save on the newer release leaves them too.
					u.start(bundledConfig, linked, func(cfg Config) {
						u.save(cfg, "auth", `{"apiJwtSecret":"••••••••","mcpJwtSecret":"••••••••","rootLoginEnabled":true}`)
					})
					u.start(withProviders, nil, func(cfg Config) {
						u.want(cfg, "auth", fromAdmin)
						if tc.saved != "" {
							u.save(cfg, "auth", tc.saved)
						}
					})
					u.start(bundledConfig, onlySignIn(), func(cfg Config) { u.want(cfg, "authn", tc.want) })
				})
			})
		}
	}
}

// Until the add-on has been on, its block follows the providers sign-in
// uses; from then on its block is its own, off again or not.
func TestAnAddOnFollowsTheProvidersUntilItHasBeenOn(t *testing.T) {
	onEachDatabase(t, func(u *upgrade) {
		u.start(withProviders, onlySignIn(), func(cfg Config) {
			u.want(cfg, "authn", fromEnv)
			u.save(cfg, "auth", savedAuth)
		})
		// Changed while it was off; an admin turns it on, but this start
		// ends before it serves, or its license does not cover it.
		u.start(withProviders, onlySignIn(), func(cfg Config) {
			u.want(cfg, "authn", fromAdmin)
			u.turn(cfg, true)
			u.save(cfg, "auth", strings.Replace(savedAuth, "admin-id", "last-id", 1))
		})
		const last = "google last-id/admin-secret github gh-id/gh-secret okta/okta-secret"
		u.start(withProviders, onlySignIn(), func(cfg Config) {
			u.want(cfg, "authn", last)
			u.served(cfg)
		})
		// It has been on: what the old block says no longer counts.
		u.start(withProviders, onlySignIn(), func(cfg Config) {
			u.save(cfg, "auth", strings.Replace(savedAuth, "admin-id", "stale-id", 1))
			u.turn(cfg, false)
		})
		u.start(withProviders, onlySignIn(), func(cfg Config) { u.want(cfg, "authn", last) })
		u.start(bundledConfig, onlySignIn(), func(cfg Config) { u.want(cfg, "authn", last) })
	})
}

// What the add-on refuses to start with is not taken over, since the server
// would never start again, nor its admin page with it: the add-on keeps what
// it has of that one, takes the others, and takes it too once it is mended.
func TestASettingTheAddOnRefusesNeverStopsTheServer(t *testing.T) {
	a := signInAddOn()
	a.Check = func(c addon.Config) error {
		var p providers
		if err := c.Populate("authn", &p); err != nil || (p.Google.ClientID == "") != (p.Google.ClientSecret == "") {
			return fmt.Errorf("authn.google needs both, %v", err)
		}
		return nil
	}
	linked := []addon.AddOn{a}
	onEachDatabase(t, func(u *upgrade) {
		u.start(withProviders, linked, func(cfg Config) {
			u.save(cfg, "auth", strings.Replace(savedAuth, `"admin-secret"`, `""`, 1))
		})
		const others = "google env-id/env-secret github gh-id/gh-secret okta/okta-secret"
		var first []model.AppConfiguration
		u.start(withProviders, linked, func(cfg Config) {
			if err := checkAddOns(cfg.ConfigSvc); err != nil {
				u.t.Errorf("the server would not start: %v", err)
			}
			u.want(cfg, "authn", others)
			first = u.rows(cfg)
		})
		if !strings.Contains(u.log.String(), `"setting":"authn.google"`) {
			u.t.Errorf("the log does not name it:\n%s", u.log)
		}
		u.start(withProviders, linked, func(cfg Config) {
			if !slices.Equal(u.rows(cfg), first) {
				u.t.Error("the next start wrote to the config")
			}
			u.save(cfg, "auth", savedAuth)
		})
		u.start(bundledConfig, linked, func(cfg Config) { u.want(cfg, "authn", fromAdmin) })
	})
}

// Two instances starting at once on the release that drops the providers
// both run with them, and leave the rows one start would.
func TestTwoInstancesStartingTogetherAdoptOnce(t *testing.T) {
	onEachDatabase(t, func(u *upgrade) {
		u.start(withProviders, nil, func(cfg Config) { u.save(cfg, "auth", savedAuth) })
		withAddOns(u.t, signInAddOn())
		base, err := withAddOnDefaults(bundledConfig(u.t))
		if err != nil {
			u.t.Fatal(err)
		}
		var wg sync.WaitGroup
		got := make([]config.Service, 4)
		for i := range got {
			// Each on connections of its own, as another process has.
			db, err := openDatabase(base)
			if err != nil {
				u.t.Fatal(err)
			}
			defer db.Close(context.Background())
			c, err := appconfig.New(appconfig.Params{DB: db, Base: base, Key: testTokenKey, Adopts: addOnAdoptions()})
			if err != nil {
				u.t.Fatal(err)
			}
			wg.Go(func() {
				if got[i], err = c.Load(context.Background()); err != nil {
					u.t.Errorf("start %d: %v", i, err)
				}
			})
		}
		wg.Wait()
		for _, svc := range got {
			if svc != nil {
				u.want(Config{ConfigSvc: svc}, "authn", fromAdmin)
			}
		}
		if n := strings.Count(u.log.String(), "took a setting over"); n != 3 {
			u.t.Errorf("%d settings taken over, want the 3 once", n)
		}
	})
}

// Once the server listens, and not before, the add-ons that were built are
// recorded as on.
func TestAServerThatListensMakesTheSettingsTheAddOnsOwn(t *testing.T) {
	withAddOns(t, signInAddOn())
	setConfigEnv(t)
	t.Setenv("AGENTRQ_SQLITE_DSN", filepath.Join(t.TempDir(), "agentrq.db"))
	t.Setenv("AGENTRQ_STORAGE_DIR", t.TempDir())
	ctx := context.Background()
	u := &upgrade{t: t}
	u.start(withProviders, onlySignIn(), func(cfg Config) { u.turn(cfg, true) })

	cfg, err := Load(withProviders(t))
	if err != nil {
		t.Fatal(err)
	}
	cfg.App.Port, cfg.Web = 0, fstest.MapFS{"index.html": {Data: []byte("<html></html>")}}
	a, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	before := u.rows(cfg)
	go func() { _ = a.Run() }()
	for deadline := time.Now().Add(10 * time.Second); slices.Equal(u.rows(cfg), before); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the server listens and recorded nothing")
		}
	}
	u.save(cfg, "auth", savedAuth)
	stop, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if err := a.Shutdown(stop); err != nil {
		t.Fatal(err)
	}
	u.start(withProviders, onlySignIn(), func(cfg Config) { u.want(cfg, "authn", noProvider) })
}

// lockedRecord never records the add-ons on.
type lockedRecord struct{ appconfig.Controller }

func (lockedRecord) AddOnsOn(context.Context, []string) error {
	return errors.New("database is locked")
}

// A server that listens is never stopped for a record it cannot write.
func TestAFailedRecordIsNoErrorToTheServer(t *testing.T) {
	if err := recordAddOnsOn(context.Background(), lockedRecord{}, nil)(); err != nil {
		t.Error(err)
	}
}

func TestOnListening(t *testing.T) {
	var ran []string
	step := func(name string, err error) func() error {
		return func() error { ran = append(ran, name); return err }
	}
	if err := onListening(nil, step("a", nil), step("b", nil))(); err != nil || !slices.Equal(ran, []string{"a", "b"}) {
		t.Errorf("ran %v, %v", ran, err)
	}
	ran = nil
	failed := errors.New("no database")
	if err := onListening(step("a", failed), step("b", nil))(); err != failed || !slices.Equal(ran, []string{"a"}) {
		t.Errorf("ran %v, %v", ran, err)
	}
	if recordAddOnsOn(context.Background(), nil, nil) != nil {
		t.Error("a server with no stored config records nothing")
	}
}
