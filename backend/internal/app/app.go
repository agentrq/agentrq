// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Package app wires all dependencies and starts the server.
package app

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/getsentry/sentry-go"
	zlog "github.com/rs/zerolog/log"

	"github.com/agentrq/agentrq/backend/internal/controller/acpv1"
	"github.com/agentrq/agentrq/backend/internal/controller/agentlaunch"
	"github.com/agentrq/agentrq/backend/internal/controller/appconfig"
	"github.com/agentrq/agentrq/backend/internal/controller/crud"
	eventctrl "github.com/agentrq/agentrq/backend/internal/controller/event"
	"github.com/agentrq/agentrq/backend/internal/controller/forkmerge"
	"github.com/agentrq/agentrq/backend/internal/controller/hook"
	"github.com/agentrq/agentrq/backend/internal/controller/loginicon"
	"github.com/agentrq/agentrq/backend/internal/controller/machine"
	"github.com/agentrq/agentrq/backend/internal/controller/mcp"
	"github.com/agentrq/agentrq/backend/internal/controller/notification"
	"github.com/agentrq/agentrq/backend/internal/controller/pub"
	pushctrl "github.com/agentrq/agentrq/backend/internal/controller/push"
	"github.com/agentrq/agentrq/backend/internal/controller/sitetools"
	slackctrl "github.com/agentrq/agentrq/backend/internal/controller/slack"
	"github.com/agentrq/agentrq/backend/internal/controller/taskagent"
	"github.com/agentrq/agentrq/backend/internal/controller/team"
	"github.com/agentrq/agentrq/backend/internal/controller/teamview"
	"github.com/agentrq/agentrq/backend/internal/controller/telemetry"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	handlerapi "github.com/agentrq/agentrq/backend/internal/handler/api"
	"github.com/agentrq/agentrq/backend/internal/handler/api/middleware/clientip"
	"github.com/agentrq/agentrq/backend/internal/handler/api/middleware/ddos"
	"github.com/agentrq/agentrq/backend/internal/handler/api/middleware/ratelimit"
	handlercoremcp "github.com/agentrq/agentrq/backend/internal/handler/coremcp"
	"github.com/agentrq/agentrq/backend/internal/handler/health"
	handlermcp "github.com/agentrq/agentrq/backend/internal/handler/mcp"
	handlerslack "github.com/agentrq/agentrq/backend/internal/handler/slack"
	mapper "github.com/agentrq/agentrq/backend/internal/mapper/api"
	modelMapper "github.com/agentrq/agentrq/backend/internal/mapper/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/agentrq/agentrq/backend/internal/repository/dbconn"
	"github.com/agentrq/agentrq/backend/internal/service/a2ui"
	"github.com/agentrq/agentrq/backend/internal/service/auth"
	"github.com/agentrq/agentrq/backend/internal/service/cleanup"
	"github.com/agentrq/agentrq/backend/internal/service/config"
	"github.com/agentrq/agentrq/backend/internal/service/eventbus"
	"github.com/agentrq/agentrq/backend/internal/service/githubapp"
	"github.com/agentrq/agentrq/backend/internal/service/gitlabapp"
	"github.com/agentrq/agentrq/backend/internal/service/gitsync"
	"github.com/agentrq/agentrq/backend/internal/service/hookrunner"
	"github.com/agentrq/agentrq/backend/internal/service/idgen"
	"github.com/agentrq/agentrq/backend/internal/service/image"
	"github.com/agentrq/agentrq/backend/internal/service/kv"
	"github.com/agentrq/agentrq/backend/internal/service/latencyaggregator"
	svclog "github.com/agentrq/agentrq/backend/internal/service/log"
	"github.com/agentrq/agentrq/backend/internal/service/memq"
	"github.com/agentrq/agentrq/backend/internal/service/pubsub"
	svclimit "github.com/agentrq/agentrq/backend/internal/service/ratelimit"
	"github.com/agentrq/agentrq/backend/internal/service/s3"
	"github.com/agentrq/agentrq/backend/internal/service/scheduler"
	"github.com/agentrq/agentrq/backend/internal/service/server"
	"github.com/agentrq/agentrq/backend/internal/service/skill"
	"github.com/agentrq/agentrq/backend/internal/service/skillimport"
	slacksvc "github.com/agentrq/agentrq/backend/internal/service/slack"
	"github.com/agentrq/agentrq/backend/internal/service/smtp"
	"github.com/agentrq/agentrq/backend/internal/service/telemetryaggregator"
	fiberzerolog "github.com/gofiber/contrib/v3/zerolog"
	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/adaptor"
	"github.com/gofiber/fiber/v3/middleware/cors"
	"github.com/gofiber/fiber/v3/middleware/static"
	"github.com/mustafaturan/fq"
	"github.com/mustafaturan/monoflake"
	"github.com/prometheus/client_golang/prometheus"
)

type (
	Config struct {
		App struct {
			Port         int    `yaml:"port"`
			SSLPort      int    `yaml:"sslPort"`
			BaseURL      string `yaml:"baseUrl"`
			Domain       string `yaml:"domain"`       // e.g. agentrq.com
			BasePath     string `yaml:"basePath"`     // e.g. /abc/def for reverse proxy
			CookieSecure string `yaml:"cookieSecure"` // "true"/"false"/"" (empty = follow SSL)
			ProxyDomain  string `yaml:"proxyDomain"`  // e.g. example.com for reverse proxy
			// Other hosts the web app is served at; *.example.com allows each subdomain.
			AllowedHosts server.AllowedHosts `yaml:"allowedHosts"`
			// How long shutdown keeps serving with readiness failed, so a
			// load balancer stops routing here before the listener closes.
			DrainDelay time.Duration `yaml:"drainDelay"`
		} `yaml:"app"`
		SSL struct {
			Enabled            bool   `yaml:"enabled"`
			CacheDir           string `yaml:"cacheDir"`
			LetsencryptEmail   string `yaml:"letsencryptEmail"`
			CloudflareAPIToken string `yaml:"cloudflareApiToken"`
			// S3 is an optional bucket certificates are shared through.
			S3 s3.Config `yaml:"s3"`
		} `yaml:"ssl"`
		Auth struct {
			Google struct {
				ClientID     string `yaml:"clientId"`
				ClientSecret string `yaml:"clientSecret"`
			} `yaml:"google"`
			GitHub struct {
				ClientID     string `yaml:"clientId"`
				ClientSecret string `yaml:"clientSecret"`
			} `yaml:"github"`
			// APIJWTSecret signs a person's session; MCPJWTSecret what agents
			// and MCP clients hold.
			APIJWTSecret      string `yaml:"apiJwtSecret"`
			MCPJWTSecret      string `yaml:"mcpJwtSecret"`
			RootAccessToken   string `yaml:"rootAccessToken"`
			RootLoginEnabled  bool   `yaml:"rootLoginEnabled"`
			WorkspaceTokenKey string `yaml:"workspaceTokenKey"`
			// Hosts besides baseUrl's a sign-in may return to via redirect_url.
			AllowedRedirectDomains handlerapi.RedirectDomains `yaml:"allowedRedirectDomains"`
			// OAuth2Providers are sign-in providers besides Google and GitHub.
			OAuth2Providers []auth.OAuth2Provider `yaml:"oauth2Providers"`
		} `yaml:"auth"`
		// Idgen's node id doubles as this process's instance id, because the
		// two need exactly the same property: monoflake ids collide unless
		// every node is distinct, so a deployment that runs more than one
		// instance has already had to make this unique. Reusing it means one
		// value to get right instead of two.
		Idgen struct {
			Node uint16 `yaml:"node"`
		} `yaml:"idgen"`

		SMTP  smtp.Config     `yaml:"smtp"`
		Slack slacksvc.Config `yaml:"slack"`
		// GitHubApp lets skills be imported from private repositories.
		GitHubApp githubapp.Config `yaml:"githubApp"`
		// GitLabApp is the GitLab skills are imported from, and the OAuth
		// application that reads its private projects.
		GitLabApp gitlabapp.Config `yaml:"gitlabApp"`
		WebPush   pushctrl.Config  `yaml:"webPush"`
		Ddos      struct {
			Enabled              bool          `yaml:"enabled"`
			MaxRequestsPerSecond int           `yaml:"maxRequestsPerSecond"`
			BlockDuration        time.Duration `yaml:"blockDuration"`
		} `yaml:"ddos"`
		Ratelimit struct {
			Enabled    bool          `yaml:"enabled"`
			MaxPerIP   int           `yaml:"maxPerIP"`
			MaxPerUser int           `yaml:"maxPerUser"`
			Window     time.Duration `yaml:"window"`
		} `yaml:"ratelimit"`
		// The proxies whose client-address header is believed, and that header.
		Network struct {
			TrustedProxies string `yaml:"trustedProxies"`
			ClientIPHeader string `yaml:"clientIpHeader"`
		} `yaml:"network"`
		Storage cleanup.Config `yaml:"storage"`
		// Zero leaves the default in place.
		Memory struct {
			MaxFileSize int `yaml:"maxFileSize"`
		} `yaml:"memory"`
		Skills struct {
			MaxFileSize int `yaml:"maxFileSize"`
			MaxFiles    int `yaml:"maxFiles"`
		} `yaml:"skills"`
		Pano struct {
			DefaultTTLDays int `yaml:"defaultTtlDays"`
			MaxTTLDays     int `yaml:"maxTtlDays"`
		} `yaml:"pano"`
		// Hooks turn requests from outside services into events.
		Hooks    hook.Config `yaml:"hooks"`
		Machines struct {
			// How many agents one account may run on one of its machines,
			// unless the machine sets its own; 0 is no cap.
			MaxSessions int `yaml:"maxSessions"`
		} `yaml:"machines"`
		Account struct {
			// How many times one account may download its data in any 24
			// hours; 0 is no cap.
			MaxExportsPerDay int `yaml:"maxExportsPerDay"`
		} `yaml:"account"`
		Teams struct {
			// How many invitations one team may create in any 24 hours; 0
			// turns invitations off.
			MaxInvitesPerDay int `yaml:"maxInvitesPerDay"`
			// How many invitations one account may create in any 24 hours,
			// across all its teams; 0 is no such cap.
			MaxInvitesPerUserPerDay int `yaml:"maxInvitesPerUserPerDay"`
			MaxSkillsPerWorkspace   int `yaml:"maxSkillsPerWorkspace"`
			// Whether invitations are emailed when SMTP is set up; off, the
			// inviter shares the link by hand.
			EmailInvites bool `yaml:"emailInvites"`
		} `yaml:"teams"`
		MCP struct {
			// OpenAI's domain verification token for a plugin submission.
			OpenAIAppsChallenge string `yaml:"openaiAppsChallenge"`
		} `yaml:"mcp"`
		// Sentry reports errors and panics, when it is enabled.
		Sentry SentryConfig `yaml:"sentry"`
		// SentryFrontend reports the web app's errors, when it is enabled.
		SentryFrontend SentryConfig `yaml:"sentryFrontend"`
		// Prometheus serves the HTTP metrics at /metrics, when it is enabled.
		Prometheus PrometheusConfig `yaml:"prometheus"`
		// Telemetry says where recorded actions go: the database, which the
		// stats pages read, and Prometheus, when it is enabled.
		Telemetry TelemetryConfig `yaml:"telemetry"`
		ConfigSvc config.Service  `yaml:"-"` // injected, not from YAML
		// DB is the database Load opened and migrated; nil, New opens it.
		DB dbconn.DBConn `yaml:"-"`
		// AppConfig is the stored config Load read, for the admin pages; nil,
		// they have no config page.
		AppConfig appconfig.Controller `yaml:"-"`
		// The built web app, served at the root; main passes the copy built
		// into the binary.
		Web fs.FS `yaml:"-"`
	}

	App struct {
		server    server.Service
		bus       *eventbus.Bus
		pubsub    pubsub.Service
		telemetry telemetry.Controller
		// taskAgents writes the agent and model names still pending on
		// shutdown.
		taskAgents taskagent.Controller
		// acpV1Hub holds the native ACP v1 connections, told on shutdown.
		acpV1Hub *acpv1.Hub
		// taskListeners holds the supervisor's listens to tasks, ended on
		// shutdown.
		taskListeners interface{ Close() }
		// probes is told on shutdown, so readiness fails while it drains.
		probes *health.Handler
		// memq holds the queued emails, sent before shutdown returns.
		memq memq.Service
		// gitQueue holds the queued git sync pushes, on disk, closed on
		// shutdown once its workers stopped.
		gitQueue fq.FileQueue
		// db is closed last on shutdown, when New opened it: closing waits
		// for the background sweeps' queries in flight.
		db         dbconn.DBConn
		drainDelay time.Duration
		cancel     context.CancelFunc
	}
)

func New(cfg Config) (*App, error) {
	if err := checkJWTSecrets(cfg); err != nil {
		return nil, err
	}
	if err := applyLimits(cfg); err != nil {
		return nil, err
	}
	hookSettings, err := cfg.Hooks.Settings()
	if err != nil {
		return nil, err
	}
	if cfg.App.DrainDelay < 0 {
		return nil, fmt.Errorf("app.drainDelay: %s is negative", cfg.App.DrainDelay)
	}
	clients, err := clientip.New(cfg.Network.TrustedProxies, cfg.Network.ClientIPHeader)
	if err != nil {
		return nil, fmt.Errorf("network.trustedProxies: %w", err)
	}
	certStore, err := newCertStore(cfg.SSL.S3)
	if err != nil {
		return nil, err
	}

	cfg.App.BaseURL = strings.TrimSuffix(cfg.App.BaseURL, "/")
	if cfg.App.BaseURL == "" {
		cfg.App.BaseURL = fmt.Sprintf("http://localhost:%d", cfg.App.Port)
	}

	// Normalize base path: strip trailing slash, ensure leading slash if non-empty.
	cfg.App.BasePath = strings.TrimSuffix(cfg.App.BasePath, "/")
	if cfg.App.BasePath != "" {
		if !strings.HasPrefix(cfg.App.BasePath, "/") {
			cfg.App.BasePath = "/" + cfg.App.BasePath
		}
		// Disallow ambiguous absolute-URL-like prefixes.
		if strings.HasPrefix(cfg.App.BasePath, "//") || strings.HasPrefix(cfg.App.BasePath, "/\\") {
			cfg.App.BasePath = ""
		}
	}

	// Compute effective cookie Secure flag: explicit config wins, otherwise follow SSL.
	cookieSecure := cfg.SSL.Enabled
	switch strings.ToLower(strings.TrimSpace(cfg.App.CookieSecure)) {
	case "true", "1", "yes":
		cookieSecure = true
	case "false", "0", "no":
		cookieSecure = false
	}

	appCtx, appCancel := context.WithCancel(context.Background())
	// cancelOnErr holds the cancel func until the App takes ownership at successful return.
	// Any early-error return will trigger this defer, preventing a context leak.
	cancelOnErr := appCancel
	defer func() {
		if cancelOnErr != nil {
			cancelOnErr()
		}
	}()

	svclog.Setup(cfg.ConfigSvc)
	if err := startSentry(cfg.Sentry, cfg.ConfigSvc); err != nil {
		return nil, err
	}

	// ── Database (config-driven) ──────────────────────────────────────────
	db := cfg.DB
	var ownDB dbconn.DBConn
	if db == nil {
		if db, err = openMigratedDatabase(cfg.ConfigSvc); err != nil {
			return nil, err
		}
		ownDB = db
	}

	// ── Core Services ──────────────────────────────────────────────────────────
	idgenNode := idgenNodeFor(cfg.Idgen.Node, net.Interfaces)
	ids, err := idgen.New(idgenNode)
	if err != nil {
		return nil, fmt.Errorf("idgen: %w", err)
	}
	repo := base.New(db)
	taskAgentCtrl, err := startTaskAgents(appCtx, repo)
	if err != nil {
		return nil, err
	}
	bus := eventbus.New()

	cfg.Storage.StorageDir = storageDir(cfg.Storage)
	// Local files are read publicly through the public file routes; see handlerapi.
	filesURL := cfg.App.BaseURL + handlerapi.PublicFilesPrefix
	storageSvc, err := newAttachmentStorage(cfg.ConfigSvc, cfg.Storage.StorageDir, filesURL+"/"+handlerapi.PublicFilesArtifacts)
	if err != nil {
		return nil, fmt.Errorf("storage: %w", err)
	}

	skillStorageSvc, err := newSkillStorage(cfg.ConfigSvc, filepath.Join(cfg.Storage.StorageDir, handlerapi.PublicFilesSkills), filesURL+"/"+handlerapi.PublicFilesSkills)
	if err != nil {
		return nil, fmt.Errorf("skill storage: %w", err)
	}

	panoStorageSvc, err := newPanoStorage(cfg.ConfigSvc, filepath.Join(cfg.Storage.StorageDir, handlerapi.PublicFilesPano), filesURL+"/"+handlerapi.PublicFilesPano)
	if err != nil {
		return nil, fmt.Errorf("pano storage: %w", err)
	}

	hookStorageSvc, err := newHookStorage(cfg.ConfigSvc, filepath.Join(cfg.Storage.StorageDir, hookStorageDir))
	if err != nil {
		return nil, fmt.Errorf("hook storage: %w", err)
	}

	avatarSvc, err := newAvatars(cfg.ConfigSvc, image.New())
	if err != nil {
		return nil, fmt.Errorf("avatars: %w", err)
	}

	loginIconStorageSvc, err := newLoginIconStorage(cfg.ConfigSvc, filepath.Join(cfg.Storage.StorageDir, handlerapi.PublicFilesLoginIcon), filesURL+"/"+handlerapi.PublicFilesLoginIcon)
	if err != nil {
		return nil, fmt.Errorf("login icon storage: %w", err)
	}

	cleanupSvc, err := cleanup.New(cfg.Storage)
	if err != nil {
		return nil, fmt.Errorf("cleanup: %w", err)
	}
	cleanupSvc.Start(appCtx)

	imgSvc := image.New()

	mqSvc, err := memq.New(memq.Params{})
	if err != nil {
		return nil, fmt.Errorf("memq: %w", err)
	}
	smtpSvc := smtp.New(cfg.SMTP)
	slackSvc := slacksvc.New(cfg.Slack)
	zlog.Info().
		Bool("configured_enabled", cfg.Slack.Enabled).
		Bool("is_enabled", slackSvc.IsEnabled()).
		Str("client_id", cfg.Slack.ClientID).
		Msg("[slack] integration startup status")

	pubsubSvc, err := pubsub.New(pubsub.Params{
		Config: cfg.ConfigSvc,
		IDGen:  ids,
	})
	if err != nil {
		return nil, fmt.Errorf("pubsub: %w", err)
	}

	// Ensure global topics exist
	if _, err := pubsubSvc.Create(context.Background(), pubsub.CreatePubSubRequest{ID: entity.PubSubTopicCRUD}); err != nil {
		return nil, fmt.Errorf("create global pubsub (id:%d): %w", entity.PubSubTopicCRUD, err)
	}
	if _, err := pubsubSvc.Create(context.Background(), pubsub.CreatePubSubRequest{ID: entity.PubSubTopicMCP}); err != nil {
		return nil, fmt.Errorf("create global pubsub (id:%d): %w", entity.PubSubTopicMCP, err)
	}
	if _, err := pubsubSvc.Create(context.Background(), pubsub.CreatePubSubRequest{ID: entity.PubSubTopicEvents}); err != nil {
		return nil, fmt.Errorf("create global pubsub (id:%d): %w", entity.PubSubTopicEvents, err)
	}

	// ── Controllers ────────────────────────────────────────────────────────────
	// One registry for /metrics: the HTTP metrics and the telemetry actions,
	// all labelled with app_version. Nil when prometheus is off, so nothing is
	// counted at all.
	var metricsReg *prometheus.Registry
	var metricsRegisterer prometheus.Registerer
	if cfg.Prometheus.Enabled {
		metricsReg, metricsRegisterer = metricsRegistry(cfg.ConfigSvc.Version())
	}
	telemetryCtrl := telemetry.New(telemetryParams(cfg.Telemetry, db, pubsubSvc, metricsRegisterer))
	if err := telemetryCtrl.Start(appCtx); err != nil {
		zlog.Error().Err(err).Msg("failed to start telemetry controller")
	}

	tokenSvc := auth.NewTokenService(auth.TokenConfig{
		APISecret: cfg.Auth.APIJWTSecret,
		MCPSecret: cfg.Auth.MCPJWTSecret,
	})

	rateLimiter := svclimit.New()

	gitQueue, err := newGitSyncQueue(cfg.Storage.StorageDir)
	if err != nil {
		return nil, fmt.Errorf("git sync queue: %w", err)
	}
	crudCtrl := crud.New(crud.Params{
		IDGen:            ids,
		Repository:       repo,
		Storage:          storageSvc,
		SkillStorage:     skillStorageSvc,
		PanoStorage:      panoStorageSvc,
		LoginIconStorage: loginIconStorageSvc,
		Image:            imgSvc,
		Avatars:          avatarSvc,
		PubSub:           pubsubSvc,
		Limiter:          rateLimiter,
		SkillImport:      skillimport.New(cfg.GitLabApp.Host),
		GitHubApp:        githubapp.New(cfg.GitHubApp),
		GitLabApp:        gitlabapp.New(cfg.GitLabApp, cfg.App.BaseURL),
		TokenKey:         cfg.Auth.WorkspaceTokenKey,
		TaskAgents:       taskAgentCtrl,
		GitSync:          gitsync.New(),
		GitQueue:         gitQueue,
		MemoryPeers:      teamview.MemoryPeersFor(repo),
	})
	// Its workers stop with the app context; what is still queued then
	// stays on disk, and is pushed after the next start.
	if err := crudCtrl.StartGitSync(appCtx); err != nil {
		return nil, fmt.Errorf("git sync: %w", err)
	}
	hookCtrl := hook.New(hook.Params{
		Repository: repo,
		Storage:    hookStorageSvc,
		Runner:     hookrunner.New(appCtx, hookrunner.Config{MaxPayloadSize: hookSettings.MaxPayloadSize}),
		IDGen:      ids,
		Events:     repo,
		PubSub:     pubsubSvc,
		// Off, an account's own hooks can be neither registered nor run.
		AllowUserHooks:    hookSettings.AllowUserHooks,
		TokenKey:          cfg.Auth.WorkspaceTokenKey,
		BaseURL:           cfg.App.BaseURL,
		DeliveryRetention: hookSettings.DeliveryRetention,
	})
	hookCtrl.Start(appCtx)
	teamCtrl := team.New(team.Params{
		Repository:              repo,
		IDGen:                   ids,
		PubSub:                  pubsubSvc,
		Skills:                  crudCtrl,
		Mailer:                  teamMailer(cfg.Teams.EmailInvites, cfg.SMTP, smtpSvc),
		BaseURL:                 cfg.App.BaseURL,
		MaxInvitesPerDay:        cfg.Teams.MaxInvitesPerDay,
		MaxInvitesPerUserPerDay: cfg.Teams.MaxInvitesPerUserPerDay,
	})
	startInvitationExpirySweep(appCtx, teamCtrl, invitationExpirySweep)
	teamViewCtrl := teamview.New(teamview.Params{
		Teams:      teamCtrl,
		Owner:      crudCtrl,
		Repository: repo,
		PubSub:     pubsubSvc,
	})
	// Agents read the docs shared with their account's teams too, by id.
	agentPano := teamview.AgentPano(crudCtrl, teamViewCtrl)
	moveLegacySkills(context.Background(), crudCtrl)
	startPanoSweep(appCtx, crudCtrl, panoSweepInterval, sweepJitter)
	startMachineSweep(appCtx, crudCtrl, machineSweepInterval, sweepJitter)
	go backfillPanoDocTasks(appCtx, repo, crudCtrl)

	// ── Pub/Stats ─────────────────────────────────────────────────────────────
	pubStatsCtrl := pub.NewStatsController(pub.Params{
		Repository: repo,
		PubSub:     pubsubSvc,
	})
	if err := pubStatsCtrl.Start(context.Background()); err != nil {
		zlog.Error().Err(err).Msg("failed to start pub stats controller")
	}

	// ── Scheduler ─────────────────────────────────────────────────────────────
	schedSvc := scheduler.New(repo, ids, bus, pubsubSvc)
	schedSvc.Start(context.Background())

	// ── Telemetry aggregator ─────────────────────────────────────────────────
	telemetryAggSvc := telemetryaggregator.New(repo)
	telemetryAggSvc.Start(context.Background())
	latencyaggregator.New(repo).Start(context.Background())

	// ── Auth ──────────────────────────────────────────────────────────
	authSvc := auth.NewGoogle(cfg.Auth.Google.ClientID, cfg.Auth.Google.ClientSecret, fmt.Sprintf("%s/api/v1/auth/google/callback", cfg.App.BaseURL))
	githubAuthSvc := auth.NewGitHub(cfg.Auth.GitHub.ClientID, cfg.Auth.GitHub.ClientSecret, fmt.Sprintf("%s/api/v1/auth/github/callback", cfg.App.BaseURL))
	oauth2Logins := newOAuth2Logins(cfg.App.BaseURL, cfg.Auth.OAuth2Providers)

	// The daemon sockets this process holds. Created up here because three
	// things need it: the API handler (revoking a machine has to close its
	// socket, and only the process holding it can), the daemon mount below, and
	// each workspace's MCP server, which sends /clear down a session's terminal
	// before pushing a task that asked for a clean context.
	machineRegistry := machine.NewRegistry(instanceID(idgenNode))
	// The browsers whose sockets this process holds. Call ids must be
	// unguessable: a result is matched to its call by id alone.
	siteHub := sitetools.NewHub(instanceID(idgenNode), rand.Text)
	machineRelay := machine.NewRelay(machineRegistry)

	// The agent launch, built below once the MCP manager it needs exists; the
	// workspace servers read it only when they hand a task over.
	var launcher *agentlaunch.Launcher

	// ── MCP manager ───────────────────────────────────────────────────────────
	mcpManager := mcp.NewManager(func(workspaceID int64, userID string) *mcp.WorkspaceServer {
		workspace, workspaceOwner, contentID := mcpWorkspace(context.Background(), repo, workspaceID, userID)
		memory := workspaceMemory{repo: repo, ids: ids, workspaceID: contentID, userID: workspaceOwner, changed: crudCtrl.GitSyncChanged}
		tasks := workspaceTaskList{repo: repo, workspaceID: workspaceID, owner: workspaceOwner}

		srv := mcp.NewWorkspaceServer(
			workspaceID,
			contentID,
			workspaceOwner,
			cfg.App.BaseURL,
			func(ctx context.Context, task entity.Task) (entity.Task, error) {
				row := mcpTaskDefaults(ctx, repo, workspaceID, workspace, modelMapper.FromTaskEntityToTaskModel(task))
				res, err := repo.CreateTask(ctx, row)
				if err == nil {
					uid := monoflake.IDFromBase62(workspaceOwner).Int64()
					pubsubSvc.Publish(context.Background(), pubsub.PublishRequest{
						PubSubID: entity.PubSubTopicCRUD,
						Event: entity.CRUDEvent{
							Action:       entity.ActionTaskCreate,
							WorkspaceID:  workspaceID,
							UserID:       uid,
							ResourceType: entity.ResourceTask,
							ResourceID:   res.ID,
							Actor:        entity.ActorAgent,
							Origin:       entity.OriginMCP,
						},
					})
				}
				return modelMapper.FromTaskModelToTaskEntity(res), err
			},
			func(ctx context.Context, taskID int64, status string) (entity.Task, error) {
				m, err := setAgentTaskStatus(ctx, repo, pubsubSvc, workspaceID, workspaceOwner, taskID, status)
				return modelMapper.FromTaskModelToTaskEntity(m), err
			},
			taskAgentCtrl.Register,
			func(ctx context.Context, taskID int64) (entity.Task, error) {
				uid := monoflake.IDFromBase62(workspaceOwner).Int64()
				m, err := repo.GetTask(ctx, workspaceID, taskID, uid)
				return modelMapper.FromTaskModelToTaskEntity(m), err
			},
			tasks.ListTasks,
			func(ctx context.Context) (entity.Task, error) {
				uid := monoflake.IDFromBase62(workspaceOwner).Int64()
				m, err := repo.GetNextTask(ctx, workspaceID, uid)
				return modelMapper.FromTaskModelToTaskEntity(m), err
			},
			agentTasks{repo: repo, pubsub: pubsubSvc, bus: bus, ids: ids, workspaceID: workspaceID, owner: workspaceOwner, agents: crudCtrl}.reply,
			func(ctx context.Context, taskID int64, messageID int64, metadata any) error {
				existingMetadata := make(map[string]any)
				if m, err := repo.SystemGetMessage(ctx, messageID); err == nil && len(m.Metadata) > 0 {
					_ = json.Unmarshal(m.Metadata, &existingMetadata)
				}

				newMetaBytes, _ := json.Marshal(metadata)
				newMetaMap := make(map[string]any)
				_ = json.Unmarshal(newMetaBytes, &newMetaMap)

				for k, v := range newMetaMap {
					existingMetadata[k] = v
				}

				b, _ := json.Marshal(existingMetadata)
				err := repo.UpdateMessageMetadata(ctx, taskID, messageID, b)
				if err == nil {
					uid := monoflake.IDFromBase62(workspaceOwner).Int64()
					latest, _ := repo.GetTask(ctx, workspaceID, taskID, uid)
					bus.Publish(workspaceID, workspaceOwner, eventbus.Event{
						Type:    "task.updated",
						Payload: mapper.FromModelTaskToView(latest),
					})

					// Publish ActionMessageUpdate event to pubsub so Slack and telemetry pick it up
					pubsubSvc.Publish(context.Background(), pubsub.PublishRequest{
						PubSubID: entity.PubSubTopicCRUD,
						Event: entity.CRUDEvent{
							Action:       entity.ActionMessageUpdate,
							WorkspaceID:  workspaceID,
							UserID:       uid,
							ResourceType: entity.ResourceMessage,
							ResourceID:   messageID,
							Actor:        entity.ActorHuman,
							Origin:       entity.OriginAPI,
						},
					})
				}
				return err
			},
			agentTasks{repo: repo, pubsub: pubsubSvc, bus: bus, ids: ids, workspaceID: workspaceID, owner: workspaceOwner, agents: crudCtrl}.editMessage,
			func(ctx context.Context, tools []string) error {
				return crudCtrl.UpdateWorkspaceAutoAllowedTools(ctx, entity.UpdateWorkspaceAutoAllowedToolsRequest{
					WorkspaceID: workspace.ID,
					Tools:       tools,
					UserID:      monoflake.ID(workspace.UserID).String(),
				})
			},
			// Type /clear, /model and /effort down this workspace's agent
			// terminal before it is handed a task.
			//
			// Every early return is a workspace that simply has no terminal to
			// type into right now, which is why they are errors only so the
			// caller can log one — the task is pushed either way.
			claudeTerminal{
				claudeClear: claudeClear{repo: repo, relay: machineRelay, workspaceID: workspace.ID, userID: workspace.UserID},
				options:     launchOptions(&launcher),
			}.prepare,
			func(ctx context.Context, eventName string, payload string, faq []entity.EventFAQ, run mcp.WorkflowRunContext) error {
				uid := monoflake.IDFromBase62(workspaceOwner).Int64()
				ev, err := repo.GetEventByName(ctx, eventName, uid)
				if err != nil {
					return fmt.Errorf("event %q not found", eventName)
				}

				// The run comes from the publishing task and nowhere else: the
				// agent identifies its task, and the task row carries both the
				// workflow and the hop count. A workflow is never named by the
				// caller, so there is no second source to reconcile against.
				pubsubSvc.Publish(ctx, pubsub.PublishRequest{
					PubSubID: entity.PubSubTopicEvents,
					Event: entity.EventPublishedPayload{
						EventID:    ev.ID,
						Name:       ev.Name,
						Payload:    payload,
						FAQ:        faq,
						WorkflowID: run.WorkflowID,
						Depth:      run.Depth,
					},
				})
				return nil
			},
			memory.load,
			memory.save,
			memory.delete,
			&skillStore{crud: crudCtrl, workspaceID: workspaceID, userID: workspaceOwner},
			agentPano,
			siteToolsBackend{repo: repo, hub: siteHub},
			toolCallRecorder{repo: repo, bus: bus, workspaceID: workspaceID, owner: workspaceOwner}.create,
			toolCallRecorder{repo: repo, bus: bus, workspaceID: workspaceID, owner: workspaceOwner}.answer,
			taskPlanStore{repo: repo, bus: bus, workspaceID: workspaceID, owner: workspaceOwner},
			bus,
			ids,
			storageSvc,
			workspace.Icon,
			workspace.Name,
			workspace.Description,
			workspace.ArchivedAt,
			func() []string {
				var tools []string
				if len(workspace.AutoAllowedTools) > 0 {
					_ = json.Unmarshal(workspace.AutoAllowedTools, &tools)
				}
				return tools
			}(),
			tokenSvc,
			pubsubSvc,
		)
		srv.SetWorkspaceNotes(workspaceNotes(repo, workspaceID, workspace), recordAgentNote(repo, workspace.UserID))
		srv.SetWorkspaceMission(workspaceMission(repo, workspaceID, workspace))
		srv.SetAgentSessions(agentSessionStore{repo: repo, names: taskAgentCtrl, workspaceID: workspaceID, owner: workspaceOwner})
		srv.StartPoller(tasks)
		srv.StartPing()
		return srv
	})

	slackCtrl := slackctrl.New(slackctrl.Params{
		Repository: repo,
		SlackSvc:   slackSvc,
		Crud:       crudCtrl,
		MCPManager: mcpManager,
		PubSub:     pubsubSvc,
		TokenSvc:   tokenSvc,
		TokenKey:   cfg.Auth.WorkspaceTokenKey,
		BaseURL:    cfg.App.BaseURL,
	})
	if err := slackCtrl.Start(context.Background()); err != nil {
		zlog.Error().Err(err).Msg("failed to start slack controller")
	}

	notificationSvc, err := notification.New(notification.Params{
		Repository: repo,
		PubSub:     pubsubSvc,
		MemQ:       mqSvc,
		SMTP:       smtpSvc,
		BaseURL:    cfg.App.BaseURL,

		SMTPEnabled: cfg.SMTP.Enabled && cfg.SMTP.Host != "",
	})
	if err != nil {
		return nil, fmt.Errorf("notification: %w", err)
	}
	if err := notificationSvc.Start(context.Background()); err != nil {
		zlog.Error().Err(err).Msg("failed to start notification controller")
	}

	pushCtrl := pushctrl.New(pushctrl.Params{
		Config:     cfg.WebPush,
		Repository: repo,
		PubSub:     pubsubSvc,
		IDGen:      ids,
		BasePath:   cfg.App.BasePath,
	})
	if err := pushCtrl.Start(context.Background()); err != nil {
		zlog.Error().Err(err).Msg("failed to start push controller")
	}

	eventConsumer := eventctrl.New(eventctrl.Params{
		Repository: repo,
		PubSub:     pubsubSvc,
		IDGen:      ids,
	})
	if err := eventConsumer.Start(context.Background()); err != nil {
		zlog.Error().Err(err).Msg("failed to start event consumer")
	}

	// The supervisor's listens to tasks, told of changes by the forwarder below.
	taskListeners := handlercoremcp.NewTaskListeners()

	// Central PubSub to EventBus SSE Forwarder
	go func() {
		sub, err := pubsubSvc.Subscribe(context.Background(), pubsub.SubscribeRequest{
			PubSubID: entity.PubSubTopicCRUD,
		})
		if err != nil {
			zlog.Error().Err(err).Msg("[app] failed to subscribe to CRUD topic for SSE forwarding")
			return
		}
		zlog.Info().Msg("[app] started central SSE event forwarder")
		for eventMsg := range sub.Events {
			event, ok := eventMsg.(entity.CRUDEvent)
			if !ok {
				continue
			}

			// Forwarded in the background, so a slow read never holds up the topic.
			go forwardCRUDEvent(context.Background(), repo, crudCtrl, bus, event)
			go syncPanoAssignees(context.Background(), crudCtrl, bus, event)
			go notifyTaskListeners(context.Background(), repo, taskListeners, event)
		}
		zlog.Warn().Msg("[app] central SSE forwarder pubsub channel closed")
	}()

	// ── Fiber & Routing ────────────────────────────────────────────────────────
	fiberApp := fiber.New(fiber.Config{
		BodyLimit: 4 * 1024 * 1024, // 4 MB
	})
	if cfg.Sentry.Enabled {
		fiberApp.Use(sentryFiber()...)
	}
	if cfg.Prometheus.Enabled {
		fiberApp.Use(prometheusFiber(cfg.Prometheus, metricsReg, metricsRegisterer)...)
	}
	fiberApp.Use(cors.New(cors.Config{
		AllowOrigins:  []string{"*"},
		AllowHeaders:  []string{"Origin", "Content-Type", "Accept", "mcp-session-id", "mcp-protocol-version"},
		ExposeHeaders: []string{"mcp-session-id", "mcp-protocol-version"},
	}))
	fiberApp.Use(fiberzerolog.New(fiberzerolog.Config{
		Logger: &zlog.Logger,
		Fields: []string{
			"ip",
			"latency",
			"method",
			"path",
			"error",
			"status",
		},
		Next: func(c fiber.Ctx) bool {
			return c.Method() == fiber.MethodOptions
		},
	}))

	// Static Assets
	fiberApp.Use("/", staticHandler(cfg.Web))

	mux := http.NewServeMux()

	// Slack Webhook Handler
	handlerslack.New(handlerslack.Params{
		SlackCtrl: slackCtrl,
		SlackSvc:  slackSvc,
		TokenSvc:  tokenSvc,
		BaseURL:   cfg.App.BaseURL,
		Mux:       mux,
	})

	// One fork merge for REST and CoreMCP, so both stop the fork's agent first.
	forkMerger := &forkmerge.Merger{Crud: crudCtrl, Machines: machineRegistry, Servers: mcpManager, Bus: bus}

	// One agent launch for REST and CoreMCP, so both keep every gate.
	launcher = newLauncher(cfg, cookieSecure, crudCtrl, mcpManager, machineRegistry, tokenSvc)

	// CoreMCP Handler
	if _, err := handlercoremcp.New(handlercoremcp.Params{
		Crud:       crudCtrl,
		Pano:       agentPano,
		ForkMerger: forkMerger,
		Launcher:   launcher,
		Agents:     mcpManager,
		Notifier:   mcpManager,
		TokenSvc:   tokenSvc,
		BaseURL:    cfg.App.BaseURL,
		Domain:     cfg.App.Domain,
		Mux:        mux,
		PubSub:     pubsubSvc,
		Public:     cfg.Web,
		MCPURL:     launcher.URLs.Core(),

		OpenAIAppsChallenge: cfg.MCP.OpenAIAppsChallenge,
		TaskListeners:       taskListeners,
	}); err != nil {
		return nil, fmt.Errorf("coremcp handler: %w", err)
	}

	// MCP Handler
	if _, err := handlermcp.New(handlermcp.Params{
		MCPManager: mcpManager,
		Crud:       crudCtrl,
		TokenSvc:   tokenSvc,
		BaseURL:    cfg.App.BaseURL,
		Mux:        mux,
	}); err != nil {
		return nil, fmt.Errorf("mcp handler: %w", err)
	}

	// API Handler
	apiGroup := fiberApp.Group("/api/v1")
	if _, err := handlerapi.New(handlerapi.Params{
		Crud:             crudCtrl,
		Auth:             authSvc,
		GithubAuth:       githubAuthSvc,
		TokenSvc:         tokenSvc,
		MCPManager:       mcpManager,
		MachineRegistry:  machineRegistry,
		EventBus:         bus,
		ForkMerger:       forkMerger,
		Launcher:         launcher,
		BaseURL:          cfg.App.BaseURL,
		MCPBaseURL:       cfg.App.BaseURL,
		Domain:           cfg.App.Domain,
		CookieSecure:     cookieSecure,
		BasePath:         cfg.App.BasePath,
		RootLoginEnabled: cfg.Auth.RootLoginEnabled,
		RootToken:        cfg.Auth.RootAccessToken,
		RedirectDomains:  cfg.Auth.AllowedRedirectDomains,
		Sentry:           frontendSentry(cfg.SentryFrontend, cfg.ConfigSvc),
		GithubClientID:   cfg.Auth.GitHub.ClientID,
		Router:           apiGroup,
		Root:             fiberApp,
		SlackCtrl:        slackCtrl,
		PushCtrl:         pushCtrl,
		Hooks:            hookCtrl,
		Teams:            teamCtrl,
		TeamView:         teamViewCtrl,
		AppConfig:        cfg.AppConfig,
		LoginIcons:       loginicon.New(loginicon.Params{Storage: loginIconStorageSvc, Image: imgSvc}),
		OAuth2Logins:     oauth2Logins,
	}); err != nil {
		return nil, fmt.Errorf("api handler: %w", err)
	}

	fiberApp.Get(a2ui.CatalogPath, a2uiCatalogHandler(a2ui.Catalog))

	// SPA Fallback
	fiberApp.Get("/*", func(c fiber.Ctx) error {
		path := c.Path()
		if strings.HasPrefix(path, "/api/") || strings.HasPrefix(path, "/mcp") || strings.HasPrefix(path, "/.well-known/") {
			return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "Not Found"})
		}
		// A missing static asset is a genuine 404 rather than the app shell:
		// handing index.html back to a <script src> only turns a missing file
		// into a syntax error further down the line.
		if namesAFile(path) && !strings.HasSuffix(path, ".html") {
			return c.Status(fiber.StatusNotFound).SendString("Not Found")
		}
		c.Set("Cache-Control", "no-store, no-cache, must-revalidate, max-age=0")
		c.Set("Pragma", "no-cache")
		c.Set("Expires", "0")

		htmlBytes, err := fs.ReadFile(cfg.Web, "index.html")
		if err != nil {
			return c.Status(fiber.StatusInternalServerError).SendString("index.html not found")
		}

		htmlContent := string(htmlBytes)

		// Fix relative asset paths generated by Vite (base: '') for nested SPA routes
		baseHref := cfg.App.BasePath + "/"
		htmlContent = strings.ReplaceAll(htmlContent, `src="./`, `src="`+baseHref)
		htmlContent = strings.ReplaceAll(htmlContent, `href="./`, `href="`+baseHref)

		injectScript := fmt.Sprintf(`<script>
			window.__AGENTRQ_BASE_PATH__ = %q;
			if (window.__AGENTRQ_BASE_PATH__ && window.location.pathname === window.__AGENTRQ_BASE_PATH__) {
				window.location.replace(window.__AGENTRQ_BASE_PATH__ + '/');
			}
		</script>`, cfg.App.BasePath)

		// Search case-insensitively for the head tag
		headIndex := strings.Index(strings.ToLower(htmlContent), "<head>")
		if headIndex != -1 {
			htmlContent = htmlContent[:headIndex+6] + injectScript + htmlContent[headIndex+6:]
		} else {
			// Fallback: search for <head
			headTagIndex := strings.Index(strings.ToLower(htmlContent), "<head")
			if headTagIndex != -1 {
				// Find closing bracket
				closeBracket := strings.Index(htmlContent[headTagIndex:], ">")
				if closeBracket != -1 {
					insertPos := headTagIndex + closeBracket + 1
					htmlContent = htmlContent[:insertPos] + injectScript + htmlContent[insertPos:]
				}
			}
		}

		c.Set("Content-Type", "text/html; charset=utf-8")
		return c.SendString(htmlContent)
	})

	// ── Server Start ─────────────────────────────────────────────────
	// The daemon's socket. On the stdlib mux beside the SSE routes, and for the
	// same structural reason: Fiber is mounted here through an adaptor that
	// synthesises a fasthttp context, and a WebSocket upgrade needs to hijack
	// the real connection, which a synthesised context has none of.
	mux.Handle("/api/v1/daemon/connect", &machine.Handler{
		Registry: machineRegistry,
		Auth:     machine.StoreAuthenticator{Store: repo},
		DecodeID: func(s string) int64 { return monoflake.IDFromBase62(s).Int64() },
		OnFrame: daemonFrames(machineRelay, crudCtrl, func(userID string, evt eventbus.Event) {
			// Workspace 0: a machine belongs to an account, not a workspace,
			// and the person watching the machines page may have none open.
			bus.Publish(0, userID, evt)
		}),
	})

	// The browser's terminal socket, on the mux for the same hijacking reason.
	mux.Handle("/api/v1/sessions/{id}/terminal", &machine.ViewerHandler{
		Relay:  machineRelay,
		Lookup: sessionLookup{repo: repo, tokens: tokenSvc},
		SessionID: func(r *http.Request) uint64 {
			return uint64(monoflake.IDFromBase62(r.PathValue("id")).Int64())
		},
		// Counted here rather than inside the socket handler, which owns no
		// database and no bus on purpose.
		OnAttach: countTerminalView(crudCtrl, true),
		OnDetach: countTerminalView(crudCtrl, false),
	})

	// The Chrome extension's socket, on the mux for the same hijacking reason.
	// Never also a Fiber route: the mux would shadow it.
	mux.Handle("/api/v1/browser/connect", &sitetools.Handler{
		Hub:       siteHub,
		Store:     siteShareStore{repo: repo, ids: ids},
		Auth:      browserTicketAuth(tokenSvc),
		OnShare:   countSiteShare(crudCtrl, true),
		OnUnshare: countSiteShare(crudCtrl, false),
	})

	// Native ACP v1, for acp-gateway in native mode.
	acpV1Hub := acpv1.NewHub()
	mountACP(mux, acpDeps{
		hub:        acpV1Hub,
		auth:       acpTokenAuth{tokens: tokenSvc, workspaces: crudCtrl},
		counter:    crudCtrl,
		workspaces: mcpManager,
		mcpURL:     launcher.URLs.Workspace,
		appVersion: strings.TrimPrefix(cfg.ConfigSvc.Version(), "v"),
	})

	mux.Handle("/pub/stats", pubStatsHandler(pubStatsCtrl))
	mux.Handle("/api/v1/workspaces/{id}/events", eventsHandler(crudCtrl, bus, tokenSvc))
	mux.Handle("/api/v1/events/stream", eventsHandler(crudCtrl, bus, tokenSvc))
	fiberHandler := adaptor.FiberApp(fiberApp)
	mux.Handle("/", fiberHandler)

	var finalRouter = publicFilesFirst(mux, fiberHandler)
	finalRouter = ratelimit.New(cfg.Ratelimit.Enabled, cfg.Ratelimit.MaxPerIP, cfg.Ratelimit.MaxPerUser, cfg.Ratelimit.Window, tokenSvc)(finalRouter)
	finalRouter = ddos.New(cfg.Ddos.Enabled, cfg.Ddos.MaxRequestsPerSecond, cfg.Ddos.BlockDuration)(finalRouter)
	finalRouter = clients.Middleware(finalRouter)
	if cfg.Sentry.Enabled {
		finalRouter = reportPanics(finalRouter)
	}

	probes := health.New(pingDB(db))

	serverSvc, err := server.New(server.Params{
		Config: server.Config{
			Port:               cfg.App.Port,
			SSLPort:            cfg.App.SSLPort,
			SSLEnabled:         cfg.SSL.Enabled,
			Domain:             cfg.App.Domain,
			ProxyDomain:        cfg.App.ProxyDomain,
			AllowedHosts:       cfg.App.AllowedHosts,
			SSLCacheDir:        cfg.SSL.CacheDir,
			LetsencryptEmail:   cfg.SSL.LetsencryptEmail,
			CloudflareAPIToken: cfg.SSL.CloudflareAPIToken,
		},
		Router:    finalRouter,
		Probes:    map[string]http.Handler{health.LivePath: probes, health.ReadyPath: probes},
		CertStore: certStore,
	})
	if err != nil {
		return nil, fmt.Errorf("server service: %w", err)
	}

	cancelOnErr = nil // App takes ownership; defer must not cancel.
	return &App{server: serverSvc, bus: bus, pubsub: pubsubSvc, telemetry: telemetryCtrl, taskAgents: taskAgentCtrl, acpV1Hub: acpV1Hub, taskListeners: taskListeners, probes: probes, memq: mqSvc, gitQueue: gitQueue, db: ownDB, drainDelay: cfg.App.DrainDelay, cancel: appCancel}, nil
}

// instanceID names this backend process for the (machineId, instanceId)
// pairing, so an attach arriving at another instance knows where to relay.
//
// It has to be stable for the life of the process and unique across instances.
// AGENTRQ_INSTANCE_ID is the way to say so explicitly — in Kubernetes that is
// the pod name. The hostname is the fallback because it is right far more often
// than it is wrong, and a random value would be worse: it changes on every
// restart, leaving stale pairings that point at an instance id nothing will
// ever answer to again.
// machineKindClaudeCode is the session kind that understands /clear.
const machineKindClaudeCode = "claude-code"

// clearCommand is what gets typed into the terminal.
//
// Carriage return, not newline: this is a PTY in raw mode, and \r is what the
// Enter key actually produces — the same bytes the browser's terminal sends.
// A \n would leave the command sitting on the prompt, unsent.
const clearCommand = "/clear\r"

// newLauncher builds the agent launch, giving agents the same MCP addresses
// the API hands out: the same base, domain and scheme.
func newLauncher(cfg Config, secure bool, c agentlaunch.Crud, agents agentlaunch.Agents, machines *machine.Registry, tokens agentlaunch.Tokens) *agentlaunch.Launcher {
	return &agentlaunch.Launcher{
		Crud:     c,
		Agents:   agents,
		Machines: machines,
		Tokens:   tokens,
		URLs:     agentlaunch.URLs{Base: cfg.App.BaseURL, Domain: cfg.App.Domain, Secure: secure},
		// Only v1 exists on this server yet; v2 stays off.
		ACPEnabled: func(v string) bool { return v == "1" },
	}
}

// idgenNodeFor is the configured node id, or else one derived from this
// machine's MAC address, so instances left unconfigured still differ. A
// machine with no MAC gets 1, the value every instance had before.
func idgenNodeFor(configured uint16, interfaces func() ([]net.Interface, error)) uint16 {
	if configured != 0 {
		return configured
	}
	node, err := idgen.NodeFromMAC(interfaces)
	if err != nil {
		zlog.Warn().Err(err).Msg("idgen: no node id is configured and none could be derived; using 1, so set MONOFLAKE_NODE when running several instances")
		return 1
	}
	zlog.Info().Uint16("node", node).Msg("idgen: node id derived from the MAC address")
	return node
}

func instanceID(idgenNode uint16) string {
	if v := strings.TrimSpace(os.Getenv("AGENTRQ_INSTANCE_ID")); v != "" {
		return v
	}
	// The idgen node id, because it already has to be unique per instance:
	// monoflake ids collide otherwise. It is configured, or derived from the
	// MAC address, so it holds still across restarts.
	//
	// Far better than a random value, which changes on every restart and
	// leaves pairings pointing at an id nothing will ever answer to again.
	return fmt.Sprintf("node-%d", idgenNode)
}

// mcpTaskDefaults gives a task created over the workspace MCP server what the
// CRUD controller gives every other task, since this path does not go through
// it. The workspace is read again because the server outlives edits to it;
// started is the copy read when the server was, used if that read fails.
func mcpTaskDefaults(ctx context.Context, repo base.Repository, workspaceID int64, started model.Workspace, task model.Task) model.Task {
	workspace, err := repo.SystemGetWorkspace(ctx, workspaceID)
	if err != nil {
		workspace = started
	}
	task.AllowAllCommands = workspace.AllowAllCommands
	// Unlike allowAllCommands above, an explicit true from the tool is kept:
	// asking for a clean context is a per-task decision, and the workspace
	// setting is only the default for callers that said nothing.
	if !task.ClearContext {
		task.ClearContext = workspace.ClearContextDefault
	}
	return task
}

// workspaceTaskList is a workspace's tasks as its server lists and counts
// them, for its tools and its poller.
type workspaceTaskList struct {
	repo        base.Repository
	workspaceID int64
	owner       string
}

// ListTasks lists the workspace's tasks as filter asks.
func (l workspaceTaskList) ListTasks(ctx context.Context, filter mcp.ListTasksFilter) ([]entity.Task, error) {
	rows, err := l.repo.ListTasks(ctx, l.filter(filter), monoflake.IDFromBase62(l.owner).Int64())
	if err != nil {
		return nil, err
	}
	return modelMapper.FromTaskModelsToTaskEntities(rows), nil
}

// CountTasks counts the workspace's tasks filter names.
func (l workspaceTaskList) CountTasks(ctx context.Context, filter mcp.ListTasksFilter) (int64, error) {
	return l.repo.CountTasks(ctx, l.filter(filter), monoflake.IDFromBase62(l.owner).Int64())
}

func (l workspaceTaskList) filter(f mcp.ListTasksFilter) base.TaskFilter {
	return base.TaskFilter{WorkspaceID: l.workspaceID, Status: f.Status, Assignee: f.Assignee, Limit: f.Limit}
}

// workspaceNotes reads the workspace's notes for its agent as they are now, so
// an edit reaches tasks already queued; started is the copy read when the
// server was, used if that read fails. A team workspace's note its share
// uses replaces the workspace's own.
func workspaceNotes(repo base.Repository, workspaceID int64, started model.Workspace) mcp.WorkspaceNotesFunc {
	return func(ctx context.Context) string {
		_, note := workspaceTexts(ctx, repo, workspaceID, started)
		return note
	}
}

// workspaceMission is the team workspace's mission the workspace's agent
// gets in place of its own, read as it is now; "" when it gets its own, or
// the team's cannot be read, which leaves the server's own description.
func workspaceMission(repo base.Repository, workspaceID int64, started model.Workspace) mcp.WorkspaceNotesFunc {
	return func(ctx context.Context) string {
		_, teams := teamTextsOf(ctx, repo, workspaceID, started)
		for _, t := range teams {
			if t.MissionInUse {
				return t.Mission
			}
		}
		return ""
	}
}

// workspaceTexts is the mission and self-learning note the workspace's agent
// gets: its team workspace's where its share uses them, its own otherwise.
func workspaceTexts(ctx context.Context, repo base.Repository, workspaceID int64, started model.Workspace) (mission, note string) {
	workspace, teams := teamTextsOf(ctx, repo, workspaceID, started)
	mission, note = workspace.Description, workspace.SelfLearningLoopNote
	for _, t := range teams {
		if t.MissionInUse {
			mission = t.Mission
		}
		if t.SelfLearningLoopNoteInUse {
			note = t.SelfLearningLoopNote
		}
	}
	return mission, note
}

// teamTextsOf is the workspace as it is now (the copy read at start when it
// cannot be read), and the team texts of the team workspaces it is shared
// into: a fork follows its parent's shares. A failed team read is logged
// and reads none.
func teamTextsOf(ctx context.Context, repo base.Repository, workspaceID int64, started model.Workspace) (model.Workspace, []base.TeamWorkspaceTexts) {
	workspace, err := repo.SystemGetWorkspace(ctx, workspaceID)
	if err != nil {
		workspace = started
	}
	teams, err := repo.ListWorkspaceTeamTexts(ctx, workspace.ContentID())
	if err != nil {
		zlog.Warn().Err(err).Int64("workspaceID", workspaceID).Msg("could not read the team's mission and note")
		return workspace, nil
	}
	return workspace, teams
}

// recordAgentNote records the note a task of userID was handed with, unless
// the task already names it or has never been handed any. A failure is
// logged: the task goes to the agent all the same.
func recordAgentNote(repo base.Repository, userID int64) mcp.AgentNoteRecorder {
	return func(ctx context.Context, taskID, recorded int64, note string) {
		if (recorded == 0 && note == "") || model.AgentNoteID(userID, note) == recorded {
			return
		}
		if err := repo.RecordAgentNote(ctx, userID, taskID, note); err != nil {
			zlog.Warn().Err(err).Int64("taskID", taskID).Msg("could not record the note a task was handed with")
		}
	}
}

// taskEventPayload loads the task an SSE event is about, with its messages.
//
// Tool calls are left out: they arrive one at a time as toolCall.updated, and
// a client keeps the relations a payload does not carry (mergeTaskUpdate).
// Reloading every call on each event grew as N² over a long run (#921).
//
// A relation that fails to load is left as it is instead of failing the
// publish: an event that reports a status change late-but-complete is worth
// more than no event at all.
func taskEventPayload(ctx context.Context, repo base.Repository, taskID int64) (model.Task, error) {
	t, err := repo.SystemGetTask(ctx, taskID)
	if err != nil {
		return model.Task{}, err
	}
	if messages, err := repo.ListMessages(ctx, t.ID); err == nil {
		t.Messages = messages
	}
	return t, nil
}

// namesAFile reports whether a request path names a file rather than a page.
//
// A file carries an extension in its last segment; an SPA route — /login, or
// /workspaces/abc — does not. The frontend build has no extensionless output,
// so the distinction holds for everything actually on disk.
func namesAFile(path string) bool {
	dot := strings.LastIndex(path, ".")
	return dot != -1 && dot > strings.LastIndex(path, "/")
}

// staticHandler serves the web app's files from web, each as its .br or .gz
// copy when the build carries one and the client accepts it.
func staticHandler(web fs.FS) fiber.Handler {
	// A miss goes on to the routes behind as a 404, which the app shell keeps.
	files := static.New("", static.Config{FS: web, NotFoundHandler: func(c fiber.Ctx) error {
		return c.Status(fiber.StatusNotFound).Next()
	}})
	return func(c fiber.Ctx) error {
		if skipStaticHandler(c.Path()) {
			return c.Next()
		}
		// Embedded files all date from year 1, so a Last-Modified never
		// changes between releases and an If-Modified-Since check is always
		// a 304: the browser would never see a new sw.js.
		c.Request().Header.Del(fiber.HeaderIfModifiedSince)
		defer c.Response().Header.Del(fiber.HeaderLastModified)
		if c.Get(fiber.HeaderAcceptEncoding) == "" {
			return files(c)
		}
		// Ours, not the header's, is the order of preference: browsers list
		// gzip first.
		name := strings.TrimPrefix(c.Path(), "/")
		for _, enc := range [][2]string{{"br", ".br"}, {"gzip", ".gz"}} {
			if c.AcceptsEncodings(enc[0]) == "" {
				continue
			}
			if _, err := fs.Stat(web, name+enc[1]); err != nil {
				continue
			}
			err := c.SendFile(name+enc[1], fiber.SendFile{FS: web})
			c.Type(filepath.Ext(name))
			c.Set(fiber.HeaderContentEncoding, enc[0])
			c.Vary(fiber.HeaderAcceptEncoding)
			return err
		}
		return files(c)
	}
}

// skipStaticHandler reports whether a request should bypass the static file
// handler and go straight to the routes behind it.
//
// SPA routes are skipped because there is no file to find: the static handler
// would open a path that was never going to exist, and it logs every such miss
// before passing the request on. That log is not suppressed here — the app is
// mounted into the stdlib mux through an adaptor, whose synthetic request
// context has no server carrying Fiber's silent logger — so each page a user
// navigated to wrote an error line for a request that then succeeded.
//
// A path that does name a file is still handed over, so a genuinely missing
// asset is still reported.
func skipStaticHandler(path string) bool {
	if strings.HasPrefix(path, "/api/") || strings.HasPrefix(path, "/mcp") {
		return true
	}
	if path == "/" || path == "/index.html" {
		return true
	}
	return !namesAFile(path)
}

func pubStatsHandler(ctrl pub.StatsController) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("Connection", "keep-alive")
		w.Header().Set("Access-Control-Allow-Origin", "https://agentrq.com")

		flusher, ok := w.(http.Flusher)
		if !ok {
			http.Error(w, "Streaming unsupported", http.StatusInternalServerError)
			return
		}

		ch := ctrl.Subscribe()
		defer ctrl.Unsubscribe(ch)

		for {
			select {
			case data, ok := <-ch:
				if !ok {
					return
				}
				_, _ = w.Write([]byte("data: "))
				_, _ = w.Write(data)
				_, _ = w.Write([]byte("\n\n"))
				flusher.Flush()
			case <-r.Context().Done():
				return
			}
		}
	})
}

// terminalViewCounter is the one thing the terminal hooks need.
//
// Narrow rather than the whole controller, so the hook can be tested with four
// lines of stub instead of a database.
type terminalViewCounter interface {
	RecordTerminalView(context.Context, entity.RecordTerminalViewRequest)
}

// countTerminalView builds the hook the terminal socket calls when a viewer
// arrives or leaves.
//
// A function rather than two closures written inline at the mux, because this
// is the only part of that wiring with anything to get wrong — which id goes
// where, and which end of the visit it is — and inline in a server constructor
// is where it could never be tested.
//
// The request's context is deliberately unused: it is cancelled the moment the
// socket closes, which is precisely when the detach fires, so counting the
// departure through it would drop every one of them.
func countTerminalView(rec terminalViewCounter, open bool) func(*http.Request, uint64, machine.Attachment) {
	return func(_ *http.Request, sessionID uint64, at machine.Attachment) {
		rec.RecordTerminalView(context.Background(), entity.RecordTerminalViewRequest{
			UserID:      at.UserID,
			WorkspaceID: at.WorkspaceID,
			SessionID:   int64(sessionID),
			Open:        open,
		})
	}
}

// sessionLookup answers "may this request watch this session, and as whom".
//
// It is the authorisation boundary for the terminal socket, and it is
// deliberately not the relay's job: the relay copies bytes, and a component
// that copies bytes should not also be the thing deciding who may see them.
type sessionLookup struct {
	repo   base.Repository
	tokens auth.TokenService
}

// viewerClaims says who is asking, by whichever of the two credentials the
// socket accepts.
//
// A ticket is preferred because it is the one that always works. The cookie
// only reaches this endpoint from a page on the server's own origin: the
// desktop app's page is served from app://, Electron's handler forwards HTTP
// but not WebSocket upgrades, so the socket URL there is necessarily absolute
// and its upgrade is cross-site — and a browser withholds a SameSite=Lax
// cookie from a cross-site request. That is why the desktop terminal sat on
// "connecting" and the browser's worked.
//
// The cookie stays accepted rather than being replaced. It is the same
// authorisation either way, it costs nothing to keep, and dropping it would
// mean a page loaded before a deploy loses its terminal on the next reconnect
// for no reason anybody could see.
func (l sessionLookup) viewerClaims(r *http.Request, sessionID uint64) (*auth.Claims, error) {
	if ticket := r.URL.Query().Get("ticket"); ticket != "" {
		// Bound to this session, not merely to this person. A ticket is a
		// bearer credential in a URL, so the narrowest scope that still works
		// is the right one.
		return l.tokens.ValidateTerminalTicket(ticket, strconv.FormatUint(sessionID, 10))
	}

	cookie, err := r.Cookie("at")
	if err != nil {
		return nil, err
	}
	return l.tokens.ValidateSessionToken(cookie.Value)
}

func (l sessionLookup) LookupSession(r *http.Request, sessionID uint64) (machine.Attachment, error) {
	claims, err := l.viewerClaims(r, sessionID)
	if err != nil {
		return machine.Attachment{}, err
	}
	userID := monoflake.IDFromBase62(claims.Subject).Int64()
	if userID == 0 {
		return machine.Attachment{}, fmt.Errorf("app: unreadable subject")
	}

	// Scoped to the user by the query itself rather than by a check after it.
	// A session belonging to somebody else is not found, which is also the
	// right thing to tell the caller.
	sess, err := l.repo.GetSession(r.Context(), int64(sessionID), userID)
	if err != nil {
		return machine.Attachment{}, err
	}
	m, err := l.repo.GetMachine(r.Context(), sess.MachineID, userID)
	if err != nil {
		return machine.Attachment{}, err
	}

	// A display name, never the email address: presence answers "who else is
	// typing", which does not require handing every viewer another person's
	// contact details. A user with no name set is still someone, so they get
	// a placeholder rather than an empty entry nobody can interpret.
	name := "Someone"
	if u, err := l.repo.SystemGetUser(r.Context(), userID); err == nil && u.Name != "" {
		name = u.Name
	}

	return machine.Attachment{
		MachineID:   m.ID,
		InstanceID:  m.InstanceID,
		UserID:      userID,
		WorkspaceID: sess.WorkspaceID,
		ViewerName:  name,
	}, nil
}

func eventsHandler(ctrl crud.Controller, bus *eventbus.Bus, tokenSvc auth.TokenService) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cookie, err := r.Cookie("at")
		if err != nil {
			http.Error(w, "Unauthorized", http.StatusUnauthorized)
			return
		}
		claims, err := tokenSvc.ValidateSessionToken(cookie.Value)
		if err != nil {
			http.Error(w, "Unauthorized", http.StatusUnauthorized)
			return
		}
		userID := claims.Subject

		workspaceIDParam := r.PathValue("id")
		var workspaceID int64
		if workspaceIDParam != "" {
			workspaceID = monoflake.IDFromBase62(workspaceIDParam).Int64()
			if workspaceID == 0 {
				http.Error(w, "Invalid workspace ID", http.StatusUnprocessableEntity)
				return
			}

			if ok, err := ctrl.CheckWorkspaceAccess(r.Context(), workspaceID, userID); err != nil || !ok {
				http.Error(w, "Forbidden", http.StatusForbidden)
				return
			}
		}

		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("Connection", "keep-alive")
		w.Header().Set("Access-Control-Allow-Origin", "*")

		ch := bus.Subscribe(workspaceID, userID)
		defer bus.Unsubscribe(workspaceID, userID, ch)

		flusher, ok := w.(http.Flusher)
		if !ok {
			http.Error(w, "Streaming unsupported", http.StatusInternalServerError)
			return
		}

		// Commit the header block right away. net/http buffers the response
		// until something is written or flushed, so without this the client
		// receives nothing at all until the first event or the keepalive tick
		// below — up to 30 seconds. EventSource only fires `onopen` once the
		// headers land, which left the UI reporting a healthy stream as
		// disconnected for that whole window.
		flusher.Flush()

		ticker := time.NewTicker(30 * time.Second)
		defer ticker.Stop()

		for {
			select {
			case data, ok := <-ch:
				if !ok {
					return
				}
				_, _ = w.Write(data)
				flusher.Flush()
			case <-ticker.C:
				_, _ = w.Write([]byte(": agentrq\n\n"))
				flusher.Flush()
			case <-r.Context().Done():
				return
			}
		}
	})
}

// Run serves until the server stops. It leaves the app context alone: the
// server stops as soon as Shutdown begins, while requests are still draining,
// and Shutdown cancels the context once they are done.
func (a *App) Run() error {
	return a.server.Run()
}

// Shutdown gracefully stops the app, within ctx's deadline. Readiness fails
// and the app keeps serving for the drain delay. Then the native ACP links,
// the supervisor's task listens and the event streams end, in-flight requests
// finish, and only after them the app context is cancelled, so the consumers
// wired to it still see what those requests published. Queued emails are
// sent, and buffered telemetry, agent names and Sentry events written, before
// it returns.
// Safe to call once on SIGINT/SIGTERM.
func (a *App) Shutdown(ctx context.Context) error {
	if a.probes != nil {
		a.probes.Drain()
	}
	select {
	case <-time.After(a.drainDelay):
	case <-ctx.Done():
	}
	if a.acpV1Hub != nil {
		a.acpV1Hub.CloseAll("the server is shutting down")
	}
	if a.taskListeners != nil {
		a.taskListeners.Close()
	}
	err := a.server.Shutdown(ctx)
	a.cancel()
	if a.memq != nil {
		if qerr := a.memq.Drain(ctx); qerr != nil {
			zlog.Warn().Err(qerr).Msg("shutdown: queued emails not all sent")
		}
	}
	if a.gitQueue != nil {
		a.gitQueue.Close(ctx)
	}
	if a.telemetry != nil {
		a.telemetry.Close()
	}
	if a.taskAgents != nil {
		a.taskAgents.Close()
	}
	sentry.Flush(sentryFlushTimeout)
	if a.db != nil {
		a.db.Close(ctx)
	}
	return err
}

// pingDB is the readiness check: the database every request depends on.
func pingDB(db dbconn.DBConn) func(ctx context.Context) error {
	return func(ctx context.Context) error {
		sqlDB, err := db.Conn(ctx).DB()
		if err != nil {
			return err
		}
		return sqlDB.PingContext(ctx)
	}
}

// startTaskAgents starts the controller that names the agents in a task's
// history, with every name already in kv before the first request needs one.
func startTaskAgents(ctx context.Context, repo base.Repository) (taskagent.Controller, error) {
	ctrl := taskagent.New(taskagent.Params{Repository: repo, KV: kv.New()})
	if err := ctrl.Start(ctx); err != nil {
		return nil, fmt.Errorf("load agent and model names: %w", err)
	}
	return ctrl, nil
}

// publicFilesFirst hands a public file request to Fiber before the mux sees
// it. The mux answers a path holding '..' or '//' with a redirect to its
// cleaned form, and the public file route refuses such a path outright.
func publicFilesFirst(mux, fiber http.Handler) http.Handler {
	prefix := handlerapi.PublicFilesPrefix + "/"
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.EscapedPath(), prefix) {
			fiber.ServeHTTP(w, r)
			return
		}
		mux.ServeHTTP(w, r)
	})
}

// migratedModels is every table AutoMigrate keeps in step with its model.
func migratedModels() []any {
	return []any{
		&model.Workspace{},
		&model.Task{},
		&model.Message{},
		&model.Telemetry{},
		&model.AppConfiguration{},
		&model.MCPClient{},
		&model.Agent{},
		&model.AgentModel{},
		&model.AgentEffort{},
		&model.AgentNote{},
		&model.User{},
		&model.SlackWorkspaceLink{},
		&model.SlackTaskThread{},
		&model.PushSubscription{},
		&model.Event{},
		&model.EventTrigger{},
		&model.Workflow{},
		&model.WorkflowStep{},
		&model.ToolCall{},
		&model.TaskPlan{},
		&model.TaskAgentSession{},
		&model.TaskStateTransition{},
		&model.Memory{},
		&model.Preset{},
		&model.AccountSetting{},
		&model.AccountExport{},
		&model.GitHubInstallation{},
		&model.GitLabConnection{},
		&model.WorkspaceGitSync{},
		&model.TeamWorkspaceGitSync{},
		&model.Skill{},
		&model.SkillFile{},
		&model.SkillShare{},
		&model.WorkspaceSkill{},
		&model.PanoDoc{},
		&model.PanoFile{},
		&model.PanoComment{},
		&model.PanoDocTask{},
		&model.SiteShare{},
		&model.Machine{},
		&model.EnrolmentCode{},
		&model.Session{},
		&model.ForkFolder{},
		&model.RevokedWorkspace{},
		&model.HourlyTelemetry{},
		&model.DailyTelemetry{},
		&model.MonthlyTelemetry{},
		&model.TelemetryAggregation{},
		&model.TaskLatency{},
		&model.HourlyTaskLatency{},
		&model.DailyTaskLatency{},
		&model.MonthlyTaskLatency{},
		&model.Hook{},
		&model.HookRegistration{},
		&model.HookDelivery{},
		&model.HookDeliveryKey{},
		&model.Team{},
		&model.TeamMember{},
		&model.TeamInvitation{},
		&model.WorkspaceShare{},
		&model.TeamWorkspace{},
		&model.TeamSkillChoice{},
		&model.PanoDocShare{},
		&model.TeamManagementActivity{},
		&model.MemoryExclusion{},
	}
}

// teamMailer is the mailer team invitations are sent with; nil when email
// invitations are off or SMTP is not set up, and the inviter is given the link
// instead.
func teamMailer(emailInvites bool, cfg smtp.Config, svc smtp.Service) smtp.Service {
	if !emailInvites || !cfg.Enabled || cfg.Host == "" {
		return nil
	}
	return svc
}

// applyLimits sets the memory and skill limits from the config, refusing a
// value the server could not honour rather than quietly using another.
func applyLimits(cfg Config) error {
	if err := checkLimits(cfg); err != nil {
		return err
	}
	mcp.MaxMemoryBytes = cmp.Or(cfg.Memory.MaxFileSize, mcp.DefaultMaxMemoryBytes)
	skill.MaxSkillFileBytes = cmp.Or(cfg.Skills.MaxFileSize, skill.DefaultMaxSkillFileBytes)
	skill.MaxFiles = cmp.Or(cfg.Skills.MaxFiles, skill.DefaultMaxFiles)
	crud.PanoMaxTTLDays = cmp.Or(cfg.Pano.MaxTTLDays, crud.DefaultPanoMaxTTLDays)
	crud.PanoDefaultTTLDays = cmp.Or(cfg.Pano.DefaultTTLDays, crud.PanoMaxTTLDays)
	crud.TeamSkillsPerWorkspace = cmp.Or(cfg.Teams.MaxSkillsPerWorkspace, crud.DefaultTeamSkillsPerWorkspace)
	// Not cmp.Or: 0 is no cap here, not "unset".
	crud.MachineMaxSessions = cfg.Machines.MaxSessions
	crud.AccountMaxExportsPerDay = cfg.Account.MaxExportsPerDay
	return nil
}

// checkLimits refuses a limit out of its range.
func checkLimits(cfg Config) error {
	switch {
	case cfg.Memory.MaxFileSize < 0 || cfg.Memory.MaxFileSize > model.MaxMemoryContentBytes:
		return fmt.Errorf("memory.maxFileSize: %d bytes is not between 0 and %d", cfg.Memory.MaxFileSize, model.MaxMemoryContentBytes)
	case cfg.Skills.MaxFileSize < 0:
		return fmt.Errorf("skills.maxFileSize: %d is negative", cfg.Skills.MaxFileSize)
	case cfg.Skills.MaxFiles < 0:
		return fmt.Errorf("skills.maxFiles: %d is negative", cfg.Skills.MaxFiles)
	case cfg.Pano.MaxTTLDays < 0:
		return fmt.Errorf("pano.maxTtlDays: %d is negative", cfg.Pano.MaxTTLDays)
	case cfg.Pano.DefaultTTLDays < 0 || cfg.Pano.DefaultTTLDays > cmp.Or(cfg.Pano.MaxTTLDays, crud.DefaultPanoMaxTTLDays):
		return fmt.Errorf("pano.defaultTtlDays: %d is not between 0 and pano.maxTtlDays", cfg.Pano.DefaultTTLDays)
	case cfg.Machines.MaxSessions < 0:
		return fmt.Errorf("machines.maxSessions: %d is negative", cfg.Machines.MaxSessions)
	case cfg.Account.MaxExportsPerDay < 0:
		return fmt.Errorf("account.maxExportsPerDay: %d is negative", cfg.Account.MaxExportsPerDay)
	case cfg.Teams.MaxInvitesPerDay < 0:
		return fmt.Errorf("teams.maxInvitesPerDay: %d is negative", cfg.Teams.MaxInvitesPerDay)
	case cfg.Teams.MaxInvitesPerUserPerDay < 0:
		return fmt.Errorf("teams.maxInvitesPerUserPerDay: %d is negative", cfg.Teams.MaxInvitesPerUserPerDay)
	case cfg.Teams.MaxSkillsPerWorkspace < 0:
		return fmt.Errorf("teams.maxSkillsPerWorkspace: %d is negative", cfg.Teams.MaxSkillsPerWorkspace)
	}
	return nil
}
