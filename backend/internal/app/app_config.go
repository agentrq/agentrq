// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"context"
	"fmt"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/internal/controller/agentlaunch"
	"github.com/agentrq/agentrq/backend/internal/controller/appconfig"
	"github.com/agentrq/agentrq/backend/internal/controller/maintenance"
	regionctrl "github.com/agentrq/agentrq/backend/internal/controller/region"
	"github.com/agentrq/agentrq/backend/internal/controller/rekey"
	"github.com/agentrq/agentrq/backend/internal/data/writepass"
	handlerapi "github.com/agentrq/agentrq/backend/internal/handler/api"
	"github.com/agentrq/agentrq/backend/internal/handler/api/middleware/clientip"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/agentrq/agentrq/backend/internal/repository/dbconn"
	maintenancerepo "github.com/agentrq/agentrq/backend/internal/repository/maintenance"
	regionrepo "github.com/agentrq/agentrq/backend/internal/repository/region"
	"github.com/agentrq/agentrq/backend/internal/repository/sealed"
	"github.com/agentrq/agentrq/backend/internal/service/cleanup"
	"github.com/agentrq/agentrq/backend/internal/service/config"
	"github.com/agentrq/agentrq/backend/internal/service/githubapp"
	"github.com/agentrq/agentrq/backend/internal/service/gitlabapp"
	"github.com/agentrq/agentrq/backend/internal/service/hosts"
	"github.com/agentrq/agentrq/backend/internal/service/license"
	"github.com/agentrq/agentrq/backend/internal/service/region"
	"github.com/agentrq/agentrq/backend/internal/service/s3"
	"github.com/agentrq/agentrq/backend/internal/service/security"
	"github.com/agentrq/agentrq/backend/internal/service/storage"
)

const (
	errNoDatabase  err = "neither postgres nor sqlite must be enabled in config"
	errNoAPISecret err = "auth: API JWT secret must be configured"
	errNoMCPSecret err = "auth: MCP JWT secret must be configured"
	errNoSSLDomain err = "ssl.enabled: app.domain is not set"
)

// coreBlocks are the blocks the server reads itself, each with where in cfg
// it goes.
func coreBlocks(cfg *Config) map[string]any {
	return map[string]any{
		"app": &cfg.App, "auth": &cfg.Auth, "smtp": &cfg.SMTP, "ssl": &cfg.SSL, "slack": &cfg.Slack, "githubApp": &cfg.GitHubApp, "gitlabApp": &cfg.GitLabApp,
		"license": &cfg.License, "webPush": &cfg.WebPush, "network": &cfg.Network, "storage": &cfg.Storage, "memory": &cfg.Memory,
		"skills": &cfg.Skills, "pano": &cfg.Pano, "hooks": &cfg.Hooks, "machines": &cfg.Machines, "account": &cfg.Account, "regions": &cfg.Regions, "mcp": &cfg.MCP,
		"idgen": &cfg.Idgen, "ddos": &cfg.Ddos, "ratelimit": &cfg.Ratelimit, "sentry": &cfg.Sentry,
		"sentryFrontend": &cfg.SentryFrontend,
		"prometheus":     &cfg.Prometheus, "telemetry": &cfg.Telemetry, "cluster": &cfg.Cluster,
	}
}

// LoadConfig reads every block of the server's config. A block left out of
// coreBlocks is silently its zero value: its settings do nothing.
func LoadConfig(cfgSvc config.Service) (Config, error) {
	var cfg Config
	for key, dst := range coreBlocks(&cfg) {
		if err := cfgSvc.Populate(key, dst); err != nil {
			return Config{}, fmt.Errorf("%s: %w", key, err)
		}
	}
	orBuiltInKey(&cfg)
	cfg.Auth.SecretsEncryptionOtherKey = config.SecretsOtherKey()
	cfg.ConfigSvc = cfgSvc
	return cfg, nil
}

// Load opens and migrates the database the yaml config names, then reads the
// config from it: the blocks stored there win over yaml and env vars, and any
// block not stored yet is stored from them first.
func Load(cfgSvc config.Service) (Config, error) {
	cfgSvc, err := withAddOnDefaults(cfgSvc)
	if err != nil {
		return Config{}, err
	}
	yamlCfg, err := LoadConfig(cfgSvc)
	if err != nil {
		return Config{}, err
	}
	db, err := openMigratedDatabase(cfgSvc)
	if err != nil {
		return Config{}, err
	}
	// Settings an admin gives a start are theirs to write, in maintenance too.
	starting := writepass.WithAdmin(context.Background())
	// The license takes an admin's save at once: the setup step comes
	// before anything else, and must not wait for a restart.
	var lic license.Service
	regions := regionctrl.New(regionrepo.New(db))
	check := func(next config.Service) error { return checkStoredConfig(next, regions) }
	stored, err := appconfig.New(appconfig.Params{
		DB: db, Base: cfgSvc, Key: yamlCfg.Auth.SecretsEncryptionKey, OtherKey: yamlCfg.Auth.SecretsEncryptionOtherKey, Check: check, Starts: checkStart, AddOns: addOnBlocks(), Adopts: addOnAdoptions(), CheckAddOn: checkAddOnBlock, AppURL: appURL, SignInURLs: signInURLs, DefaultBaseURL: regionBaseURL,
		ServerLicensed: func(block string) bool { return serverLicensed(lic, block) },
		Saved: func(key string, next config.Service) bool {
			return licenseSaved(lic, key, next, len(addon.Registered()) > 0)
		},
	})
	if err == nil && !ownKeySet(yamlCfg) {
		err = rekey.CheckKeyLost(context.Background(), sealed.New(db))
	}
	if err == nil {
		err = agentlaunch.KeepTokenKeys(starting, stored, security.Keys{Current: yamlCfg.Auth.SecretsEncryptionKey, Other: yamlCfg.Auth.SecretsEncryptionOtherKey}, base.New(db))
	}
	if err == nil {
		cfgSvc, err = stored.Load(starting)
	}
	var cfg Config
	if err == nil {
		cfg, err = LoadConfig(cfgSvc)
	}
	if err == nil {
		err = regions.Start(context.Background(), cfg.Regions)
	}
	if err != nil {
		db.Close(context.Background())
		return Config{}, fmt.Errorf("config: %w", err)
	}
	cfg.DB = db
	cfg.AppConfig = stored
	cfg.RegionCtrl = regions
	lic = newLicense(cfg, newDeployment(cfg))
	cfg.LicenseSvc = lic
	return cfg, nil
}

// licenseSaved gives lic the license block an admin saved, and is whether all
// of the server uses it now: an add-on keeps the one it was built with until
// the next start. The block passed checkConfig, so it reads.
func licenseSaved(lic license.Service, key string, next config.Service, addOns bool) bool {
	if key != "license" || lic == nil {
		return false
	}
	var c license.Config
	_ = next.Populate("license", &c)
	lic.Set(context.Background(), c)
	return !addOns
}

// onListening runs each step there is, in order, once the server listens,
// until one fails.
func onListening(steps ...func() error) func() error {
	return func() error {
		for _, step := range steps {
			if step == nil {
				continue
			}
			if err := step(); err != nil {
				return err
			}
		}
		return nil
	}
}

// openMigratedDatabase opens the database and brings its schema up to date.
func openMigratedDatabase(c config.Service) (dbconn.DBConn, error) {
	db, err := openDatabase(c)
	if err != nil {
		return nil, err
	}
	if db == nil {
		return nil, errNoDatabase
	}
	// The migration runs the add-ons' AccountIDReset hooks.
	base.SetHooks(migrationHooks(addon.Registered()))
	// In maintenance the database may be being copied, so nothing migrates it.
	closed, err := maintenance.MayStart(context.Background(), maintenancerepo.New(db), schemaRelease(c.Version()))
	if err == nil && !closed {
		err = migrateDatabase(db.Conn(context.Background()))
	}
	if err != nil {
		db.Close(context.Background())
		return nil, fmt.Errorf("migrate db: %w", err)
	}
	return db, nil
}

// checkStoredConfig is checkConfig, and then refuses regions the database's
// accounts rule out.
func checkStoredConfig(c config.Service, regions regionctrl.Controller) error {
	if err := checkConfig(c); err != nil {
		return err
	}
	var cfg region.Config
	_ = c.Populate("regions", &cfg) // checkConfig has read it
	return regions.Check(context.Background(), cfg)
}

// recordRegion is what remembers the server's region once it listens; nil with
// no controller.
func recordRegion(ctx context.Context, regions regionctrl.Controller) func() error {
	if regions == nil {
		return nil
	}
	return func() error { return regions.Record(ctx) }
}

// checkConfig refuses a config the server could not start with, or whose
// settings could not work, short of connecting to anything, so a block the
// operator saves cannot keep the server from starting again.
func checkConfig(c config.Service) error {
	if err := checkStart(c); err != nil {
		return err
	}
	cfg, err := LoadConfig(c)
	if err != nil {
		return err
	}
	// The server starts with these refused: it locks, or leaves the thing off.
	if err := license.Check(cfg.License); err != nil {
		return err
	}
	if err := githubapp.Check(cfg.GitHubApp); err != nil {
		return err
	}
	if err := gitlabapp.Check(cfg.GitLabApp); err != nil {
		return err
	}
	if err := checkSentry("sentryFrontend", cfg.SentryFrontend); err != nil {
		return err
	}
	return checkPrometheus(cfg.Prometheus)
}

// checkStart refuses what New would refuse to start with. Load asks it before
// it stores a value from an env var, which would then win over the mended one:
// so it reads no database, and refuses nothing the server would run with.
func checkStart(c config.Service) error {
	cfg, err := LoadConfig(c)
	if err != nil {
		return err
	}
	if err := checkJWTSecrets(cfg); err != nil {
		return err
	}
	if err := checkLimits(cfg); err != nil {
		return err
	}
	if err := checkCluster(cfg, c); err != nil {
		return err
	}
	if err := checkAddOns(c); err != nil {
		return err
	}
	if err := region.Check(cfg.Regions); err != nil {
		return err
	}
	if _, err := cfg.Hooks.Settings(); err != nil {
		return err
	}
	deployment := newDeployment(cfg)
	if _, err := hosts.New(hostsConfig(cfg, deployment)); err != nil {
		return err
	}
	if err := handlerapi.CheckRedirectDomains(cfg.Auth.AllowedRedirectDomains, deployment); err != nil {
		return err
	}
	if err := checkListener(cfg, deployment); err != nil {
		return err
	}
	if cfg.App.DrainDelay < 0 {
		return fmt.Errorf("app.drainDelay: %s is negative", cfg.App.DrainDelay)
	}
	if err := checkLegalLinks(cfg); err != nil {
		return err
	}
	if err := checkSentry("sentry", cfg.Sentry); err != nil {
		return err
	}
	if _, err := clientip.New(cfg.Network.TrustedProxies, cfg.Network.ClientIPHeader); err != nil {
		return fmt.Errorf("network.trustedProxies: %w", err)
	}
	if _, err := newCertStore(cfg.SSL.S3); err != nil {
		return err
	}
	for _, section := range []string{"artifacts", "skills", "pano", "hooks"} {
		if _, err := newBlobStorage(c, section, noStorage, func(s3.Service) storage.Service { return nil }); err != nil {
			return fmt.Errorf("%s storage: %w", section, err)
		}
	}
	if _, err := newAvatarStorage(c, ""); err != nil {
		return fmt.Errorf("avatars: %w", err)
	}
	if _, err := cleanup.New(cfg.Storage); err != nil {
		return err
	}
	return nil
}

// checkListener refuses what the listener would, which is after New.
func checkListener(cfg Config, d hosts.Deployment) error {
	if p := cfg.App.Port; p < 0 || p > maxPort {
		return fmt.Errorf("app.port: %d is not a port", p)
	}
	if !cfg.SSL.Enabled {
		return nil
	}
	if p := cfg.App.SSLPort; p < 0 || p > maxPort {
		return fmt.Errorf("app.sslPort: %d is not a port", p)
	}
	if d.Domain == "" {
		return errNoSSLDomain
	}
	return nil
}

const maxPort = 65535

// noStorage stands in for a local store, which checkConfig must not create.
func noStorage() (storage.Service, error) { return nil, nil }

// checkJWTSecrets refuses a config missing either signing key.
func checkJWTSecrets(cfg Config) error {
	if cfg.Auth.APIJWTSecret == "" {
		return errNoAPISecret
	}
	if cfg.Auth.MCPJWTSecret == "" {
		return errNoMCPSecret
	}
	return nil
}
