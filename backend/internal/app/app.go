// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Package app wires all dependencies and starts the server.
package app

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/getsentry/sentry-go"
	zlog "github.com/rs/zerolog/log"
	"gorm.io/gorm"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/audit"
	"github.com/agentrq/agentrq/backend/internal/controller/access"
	"github.com/agentrq/agentrq/backend/internal/controller/accountids"
	"github.com/agentrq/agentrq/backend/internal/controller/accountimport"
	"github.com/agentrq/agentrq/backend/internal/controller/acpv1"
	"github.com/agentrq/agentrq/backend/internal/controller/agentlaunch"
	"github.com/agentrq/agentrq/backend/internal/controller/agenttask"
	"github.com/agentrq/agentrq/backend/internal/controller/agentworkspace"
	"github.com/agentrq/agentrq/backend/internal/controller/appadmin"
	"github.com/agentrq/agentrq/backend/internal/controller/appconfig"
	"github.com/agentrq/agentrq/backend/internal/controller/autofork"
	"github.com/agentrq/agentrq/backend/internal/controller/claudeterminal"
	"github.com/agentrq/agentrq/backend/internal/controller/clusteraccounts"
	"github.com/agentrq/agentrq/backend/internal/controller/clusterstatus"
	"github.com/agentrq/agentrq/backend/internal/controller/crud"
	"github.com/agentrq/agentrq/backend/internal/controller/deletedaccounts"
	eventctrl "github.com/agentrq/agentrq/backend/internal/controller/event"
	"github.com/agentrq/agentrq/backend/internal/controller/flatfiles"
	"github.com/agentrq/agentrq/backend/internal/controller/forkmerge"
	"github.com/agentrq/agentrq/backend/internal/controller/hook"
	"github.com/agentrq/agentrq/backend/internal/controller/importfiles"
	"github.com/agentrq/agentrq/backend/internal/controller/livestream"
	"github.com/agentrq/agentrq/backend/internal/controller/loginicon"
	"github.com/agentrq/agentrq/backend/internal/controller/machine"
	"github.com/agentrq/agentrq/backend/internal/controller/maildelivery"
	"github.com/agentrq/agentrq/backend/internal/controller/mailing"
	"github.com/agentrq/agentrq/backend/internal/controller/maintenance"
	"github.com/agentrq/agentrq/backend/internal/controller/mcp"
	"github.com/agentrq/agentrq/backend/internal/controller/nodelease"
	"github.com/agentrq/agentrq/backend/internal/controller/notification"
	pushctrl "github.com/agentrq/agentrq/backend/internal/controller/push"
	regionctrl "github.com/agentrq/agentrq/backend/internal/controller/region"
	"github.com/agentrq/agentrq/backend/internal/controller/siteshare"
	"github.com/agentrq/agentrq/backend/internal/controller/sitetools"
	slackctrl "github.com/agentrq/agentrq/backend/internal/controller/slack"
	"github.com/agentrq/agentrq/backend/internal/controller/slackevents"
	"github.com/agentrq/agentrq/backend/internal/controller/slacklinks"
	"github.com/agentrq/agentrq/backend/internal/controller/taskagent"
	"github.com/agentrq/agentrq/backend/internal/controller/telemetry"
	"github.com/agentrq/agentrq/backend/internal/controller/terminalaccess"
	"github.com/agentrq/agentrq/backend/internal/controller/terminaltext"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/data/writepass"
	handlerapi "github.com/agentrq/agentrq/backend/internal/handler/api"
	"github.com/agentrq/agentrq/backend/internal/handler/api/middleware/callingagent"
	"github.com/agentrq/agentrq/backend/internal/handler/api/middleware/clientip"
	"github.com/agentrq/agentrq/backend/internal/handler/api/middleware/clusteraccount"
	"github.com/agentrq/agentrq/backend/internal/handler/api/middleware/ddos"
	"github.com/agentrq/agentrq/backend/internal/handler/api/middleware/leasegate"
	"github.com/agentrq/agentrq/backend/internal/handler/api/middleware/licenselock"
	"github.com/agentrq/agentrq/backend/internal/handler/api/middleware/maintenancegate"
	"github.com/agentrq/agentrq/backend/internal/handler/api/middleware/ratelimit"
	"github.com/agentrq/agentrq/backend/internal/handler/authzanswer"
	handlercoremcp "github.com/agentrq/agentrq/backend/internal/handler/coremcp"
	"github.com/agentrq/agentrq/backend/internal/handler/health"
	handlermcp "github.com/agentrq/agentrq/backend/internal/handler/mcp"
	"github.com/agentrq/agentrq/backend/internal/handler/requestbody"
	handlerslack "github.com/agentrq/agentrq/backend/internal/handler/slack"
	mapper "github.com/agentrq/agentrq/backend/internal/mapper/api"
	"github.com/agentrq/agentrq/backend/internal/repository/accounts"
	appadminsrepo "github.com/agentrq/agentrq/backend/internal/repository/appadmins"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/agentrq/agentrq/backend/internal/repository/dbconn"
	mailfailuresrepo "github.com/agentrq/agentrq/backend/internal/repository/mailfailures"
	mailingsrepo "github.com/agentrq/agentrq/backend/internal/repository/mailings"
	"github.com/agentrq/agentrq/backend/internal/repository/noticerepo"
	slackeventsrepo "github.com/agentrq/agentrq/backend/internal/repository/slackevents"
	"github.com/agentrq/agentrq/backend/internal/service/a2ui"
	"github.com/agentrq/agentrq/backend/internal/service/auth"
	"github.com/agentrq/agentrq/backend/internal/service/authz"
	"github.com/agentrq/agentrq/backend/internal/service/bigwork"
	"github.com/agentrq/agentrq/backend/internal/service/cleanup"
	"github.com/agentrq/agentrq/backend/internal/service/clustermetrics"
	"github.com/agentrq/agentrq/backend/internal/service/config"
	"github.com/agentrq/agentrq/backend/internal/service/eventbus"
	"github.com/agentrq/agentrq/backend/internal/service/githubapp"
	"github.com/agentrq/agentrq/backend/internal/service/gitlabapp"
	"github.com/agentrq/agentrq/backend/internal/service/gitsync"
	"github.com/agentrq/agentrq/backend/internal/service/hookrunner"
	"github.com/agentrq/agentrq/backend/internal/service/hosts"
	"github.com/agentrq/agentrq/backend/internal/service/idgen"
	"github.com/agentrq/agentrq/backend/internal/service/image"
	"github.com/agentrq/agentrq/backend/internal/service/kv"
	"github.com/agentrq/agentrq/backend/internal/service/latencyaggregator"
	"github.com/agentrq/agentrq/backend/internal/service/license"
	"github.com/agentrq/agentrq/backend/internal/service/linkedfile"
	svclog "github.com/agentrq/agentrq/backend/internal/service/log"
	"github.com/agentrq/agentrq/backend/internal/service/memq"
	"github.com/agentrq/agentrq/backend/internal/service/pubsub"
	svclimit "github.com/agentrq/agentrq/backend/internal/service/ratelimit"
	"github.com/agentrq/agentrq/backend/internal/service/recovery"
	"github.com/agentrq/agentrq/backend/internal/service/region"
	"github.com/agentrq/agentrq/backend/internal/service/s3"
	"github.com/agentrq/agentrq/backend/internal/service/scheduler"
	"github.com/agentrq/agentrq/backend/internal/service/security"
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
			// The operator's terms and privacy policy, which the sign-in page
			// says going on agrees to; empty for none. An add-on that needs
			// the terms' address reads it here too.
			TermsURL   string `yaml:"termsUrl"`
			PrivacyURL string `yaml:"privacyUrl"`
		} `yaml:"app"`
		// License is the edition the admin chose, and its key.
		License license.Config `yaml:"license"`
		// Regions are those a person can choose, and the one this server is in.
		Regions region.Config `yaml:"regions"`
		SSL     struct {
			Enabled          bool   `yaml:"enabled"`
			CacheDir         string `yaml:"cacheDir"`
			LetsencryptEmail string `yaml:"letsencryptEmail"`
			// S3 is an optional bucket certificates are shared through.
			S3 s3.Config `yaml:"s3"`
		} `yaml:"ssl"`
		Auth struct {
			// APIJWTSecret signs a person's session; MCPJWTSecret what agents
			// and MCP clients hold.
			APIJWTSecret         string `yaml:"apiJwtSecret"`
			MCPJWTSecret         string `yaml:"mcpJwtSecret"`
			RootAccessToken      string `yaml:"rootAccessToken"`
			RootLoginEnabled     bool   `yaml:"rootLoginEnabled"`
			SecretsEncryptionKey string `yaml:"secretsEncryptionKey"`
			// SecretsEncryptionOtherKey is only read with, while the key
			// changes: config.SecretsOtherKey, never a setting.
			SecretsEncryptionOtherKey string `yaml:"-"`
			// Hosts besides baseUrl's a sign-in may return to via redirect_url.
			AllowedRedirectDomains handlerapi.RedirectDomains `yaml:"allowedRedirectDomains"`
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
			Enabled    bool `yaml:"enabled"`
			MaxPerIP   int  `yaml:"maxPerIP"`
			MaxPerUser int  `yaml:"maxPerUser"`
			// Zero follows MaxPerUser, for these two.
			MaxPerAgent      int           `yaml:"maxPerAgent"`
			MaxPerUserAgents int           `yaml:"maxPerUserAgents"`
			Window           time.Duration `yaml:"window"`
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
			// How many times one account may import such a file in any 24
			// hours; 0 is no cap.
			MaxImportsPerDay int `yaml:"maxImportsPerDay"`
			// ImportMaxMB is the most such a file may be; 0 is the default.
			ImportMaxMB int `yaml:"importMaxMb"`
			// ImportFileHosts are the hosts, comma separated, an import's files
			// are fetched from; none fetches none. ImportMaxFiles is how many
			// of them an import has, and ImportFilesMaxMB how many MB an
			// account gets in 24 hours; 0 is the default of either.
			ImportFileHosts  string `yaml:"importFileHosts"`
			ImportMaxFiles   int    `yaml:"importMaxFiles"`
			ImportFilesMaxMB int    `yaml:"importFilesMaxMb"`
			// Whether nobody may export an account, a team or a project.
			ExportsOff        bool `yaml:"exportsOff"`
			TeamExportsOff    bool `yaml:"teamExportsOff"`
			ProjectExportsOff bool `yaml:"projectExportsOff"`
			// SignUpsOff makes no new account; SignUpURL is where people are
			// sent instead, "" for nowhere.
			SignUpsOff bool   `yaml:"signUpsOff"`
			SignUpURL  string `yaml:"signUpUrl"`
		} `yaml:"account"`
		MCP struct {
			// OpenAI's domain verification token for a plugin submission.
			OpenAIAppsChallenge string `yaml:"openaiAppsChallenge"`
			// Host is the MCP servers' host in full; empty, mcp.<domain>.
			Host string `yaml:"host"`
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
		// Cluster runs this instance as one of several behind the cluster proxy.
		Cluster   ClusterConfig  `yaml:"cluster"`
		ConfigSvc config.Service `yaml:"-"` // injected, not from YAML
		// DB is the database Load opened and migrated; nil, New opens it.
		DB dbconn.DBConn `yaml:"-"`
		// AppConfig is the stored config Load read, for the admin pages; nil,
		// they have no config page.
		AppConfig appconfig.Controller `yaml:"-"`
		// LicenseSvc is the license Load read, which an admin's save
		// changes; nil, New makes it from License.
		LicenseSvc license.Service `yaml:"-"`
		// RegionCtrl is the regions Load started the server with; nil, there
		// are none.
		RegionCtrl regionctrl.Controller `yaml:"-"`
		// The built web app, served at the root; main passes the copy built
		// into the binary.
		Web fs.FS `yaml:"-"`
		// InTest is a server started inside a test (addon/servertest), where
		// calls come all at once: nothing limits how fast an account writes,
		// a Git Sync push waits for no more changes, and the add-on that signs
		// people in is soon asked again about an open connection. It logs to the
		// process's logger as it is, which the test has set up, and pushes and
		// copies sign-in pictures over the process's default transport, which
		// the test answers for.
		InTest bool `yaml:"-"`
		// DeletedRefresh is how soon this server reads of an account deleted
		// on another one; 0 for deletedaccounts' own. A test sets it.
		DeletedRefresh time.Duration `yaml:"-"`
	}

	App struct {
		server    server.Service
		bus       *eventbus.Bus
		pubsub    pubsub.Service
		telemetry telemetry.Controller
		// taskAgents writes the agent and model names still pending on
		// shutdown.
		taskAgents    taskagent.Controller
		terminalTexts *terminaltext.Store
		// acpV1Hub holds the native ACP v1 connections, told on shutdown.
		acpV1Hub *acpv1.Hub
		// taskListeners holds the supervisor's listens to tasks, ended on
		// shutdown.
		taskListeners interface{ Close() }
		// hooks' workers are stopped on shutdown.
		hooks interface{ Stop(context.Context) }
		// maintenance is told on shutdown, so nothing goes on waiting for it.
		maintenance maintenance.Controller
		// questions are those agents wait on a human for, closed on shutdown.
		questions interface {
			CloseQuestions()
			StopPolling()
		}
		// probes is told on shutdown, so readiness fails while it drains.
		probes *health.Handler
		// memq holds the queued emails, sent before shutdown returns.
		memq memq.Service
		// queue holds the queued git sync pushes and account deletions, on
		// disk, closed on shutdown once its workers stopped.
		queue fq.FileQueue
		// addOns are the add-ons that are on, stopped on shutdown once the
		// app context is cancelled.
		addOns []builtAddOn
		// db is closed last on shutdown, when New opened it: closing waits
		// for the background sweeps' queries in flight.
		db         dbconn.DBConn
		drainDelay time.Duration
		cancel     context.CancelFunc
		// stopJobs tells the jobs the server runs on its own to end, and each
		// of jobs is closed once one has.
		stopJobs context.CancelFunc
		jobs     []<-chan struct{}
		// slackHandling are the Slack requests answered and still handled.
		slackHandling *sync.WaitGroup
		// cluster is nil unless cluster mode is on.
		cluster *clusterNode
		// lease holds the node number in cluster mode on Postgres; nil
		// otherwise.
		lease nodelease.Controller
		// liveness is the database as cluster mode's member list and node
		// lease reach it, and beats as its heartbeat does: pools of their
		// own, nil with cluster mode off.
		liveness, beats dbconn.DBConn
	}
)

func New(cfg Config) (*App, error) {
	startedAt := time.Now()
	if err := checkJWTSecrets(cfg); err != nil {
		return nil, err
	}
	if err := applyLimits(cfg); err != nil {
		return nil, err
	}
	if err := checkCluster(cfg, cfg.ConfigSvc); err != nil {
		return nil, err
	}
	hookSettings, err := cfg.Hooks.Settings()
	if err != nil {
		return nil, err
	}
	if cfg.App.DrainDelay < 0 {
		return nil, fmt.Errorf("app.drainDelay: %s is negative", cfg.App.DrainDelay)
	}
	if err := checkLegalLinks(cfg); err != nil {
		return nil, err
	}
	clients, err := clientip.New(cfg.Network.TrustedProxies, cfg.Network.ClientIPHeader)
	if err != nil {
		return nil, fmt.Errorf("network.trustedProxies: %w", err)
	}
	warnCloudflareToken()
	warnOldEnv()
	certStore, err := newCertStore(cfg.SSL.S3)
	if err != nil {
		return nil, err
	}

	cfg.App.BasePath = normalBasePath(cfg.App.BasePath)
	// The names and URLs this server is served at.
	deployment := newDeployment(cfg)
	cfg.App.BaseURL = deployment.BaseURL
	if cfg.LicenseSvc == nil {
		cfg.LicenseSvc = newLicense(cfg, deployment)
	}

	appCtx, appCancel := context.WithCancel(context.Background())
	// The jobs the server runs on its own end first on shutdown, while what
	// they publish is still handled: see Shutdown.
	jobsCtx, stopJobs := context.WithCancel(appCtx)
	var jobs []<-chan struct{}
	// cancelOnErr holds the cancel func until the App takes ownership at successful return.
	// Any early-error return will trigger this defer, preventing a context leak.
	cancelOnErr := appCancel
	defer func() {
		if cancelOnErr != nil {
			stopJobs()
			cancelOnErr()
		}
	}()

	// The edition as the server starts, as the add-ons read it: the logs and
	// the metrics name agentrq-pro's release under a licensed one.
	licensed := license.Edition(licenseEdition(cfg.LicenseSvc)).Licensed()
	if !cfg.InTest {
		svclog.Setup(cfg.ConfigSvc, licensed)
	}
	if err := startSentry(cfg.Sentry, cfg.ConfigSvc); err != nil {
		return nil, err
	}
	if cfg.Cluster.Enabled {
		// checkCluster read the block already.
		pg, _ := clusterPostgres(cfg.ConfigSvc)
		if err := fillClusterAddrs(appCtx, &cfg.Cluster, pg.DSN); err != nil {
			return nil, err
		}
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
	links := &lateLinks{}
	maintained, err := newMaintenance(appCtx, db, cfg.ConfigSvc, links)
	if err != nil {
		return nil, err
	}
	// Every job under these asks before it begins a round of its work.
	// The server's own, and what is asked of it, wait for the add-ons too: they
	// start late where this server starts in maintenance.
	started := make(chan struct{})
	complete := maintenance.UntilStarted(maintained, started)
	appCtx, jobsCtx = writepass.WithRounds(appCtx, maintained), writepass.WithRounds(jobsCtx, complete)
	if cfg.Cluster.Enabled {
		if err := withMigrationLock(db.Conn(context.Background()), migrateClusterSchema); err != nil {
			return nil, fmt.Errorf("migrate cluster tables: %w", err)
		}
	}

	// Cluster mode's liveness has connections of its own (clusterConns).
	var liveness, beats dbconn.DBConn
	if cfg.Cluster.Enabled {
		if liveness, beats, err = openClusterPools(db); err != nil {
			return nil, err
		}
		// Deferred before the lease's release, so it runs after it.
		defer func() {
			if cancelOnErr != nil {
				beats.Close(context.Background())
				liveness.Close(context.Background())
			}
		}()
	}

	// ── Core Services ──────────────────────────────────────────────────────────
	// In cluster mode the node number is held in the database, leased when
	// idgen.node is unset; off, it is configured or derived, as ever.
	var lease nodelease.Controller
	if cfg.Cluster.Enabled {
		if lease, err = leaseClusterNode(appCtx, liveness, db, cfg.Cluster, cfg.Idgen.Node); err != nil {
			return nil, err
		}
	}
	var idgenNode uint16
	if lease != nil {
		idgenNode = lease.Lease().Node
		defer func() {
			if cancelOnErr != nil {
				lease.Release(context.Background())
			}
		}()
	} else {
		idgenNode = idgenNodeFor(cfg.Idgen.Node, net.Interfaces)
	}
	// One id for every reader: the cluster, paired machines, site tools.
	// From the leased node in cluster mode, so a host keeps its id.
	processID := processInstanceID(cfg.Cluster, idgenNode)
	if cfg.Cluster.Enabled {
		cfg.Cluster.InstanceID = processID
	}
	ids, err := idgen.New(idgenNode)
	if err != nil {
		return nil, fmt.Errorf("idgen: %w", err)
	}
	if lease != nil {
		ids = lease.Mint(ids)
	}
	// Where the accounts are kept: an add-on's own store once it is built.
	kept := &accounts.Current{}
	repo := base.NewWithAccounts(db, kept.Store)
	taskAgentCtrl, err := startTaskAgents(appCtx, repo)
	if err != nil {
		return nil, err
	}
	bus := eventbus.New()

	cfg.Storage.StorageDir = storageDir(cfg.Storage)
	requestbody.Dir = filepath.Join(cfg.Storage.StorageDir, "uploads")
	// Local files are read publicly through the public file routes; see handlerapi.
	filesURL := cfg.App.BaseURL + handlerapi.PublicFilesPrefix
	moveBucketLinks(cfg.ConfigSvc, filesURL)
	storageSvc, err := newAttachmentStorage(cfg.ConfigSvc, cfg.Storage.StorageDir, filesURL+"/"+handlerapi.PublicFilesArtifacts, flatfiles.Owner(appCtx, repo), flatfiles.Merged(appCtx, repo))
	if err != nil {
		return nil, fmt.Errorf("storage: %w", err)
	}
	// Before anything is served: a file not yet recorded is nobody's.
	if err := flatfiles.Claim(writepass.WithAdmin(appCtx), repo, cfg.Storage.StorageDir); err != nil {
		return nil, err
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

	avatarStorageSvc, err := newAvatarStorage(cfg.ConfigSvc, filesURL+"/"+handlerapi.PublicFilesAvatars)
	if err != nil {
		return nil, fmt.Errorf("avatars: %w", err)
	}
	avatarSvc := newAvatars(avatarStorageSvc, image.New(), outsideClient(cfg.InTest))

	loginIconStorageSvc, err := newLoginIconStorage(cfg.ConfigSvc, filepath.Join(cfg.Storage.StorageDir, handlerapi.PublicFilesLoginIcon), filesURL+"/"+handlerapi.PublicFilesLoginIcon)
	if err != nil {
		return nil, fmt.Errorf("login icon storage: %w", err)
	}

	importStorageSvc, err := newImportStorage(cfg.ConfigSvc, filepath.Join(cfg.Storage.StorageDir, importStorageDir))
	if err != nil {
		return nil, fmt.Errorf("import storage: %w", err)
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
	// Every email goes through it, so the admin pages can say when none does.
	mailSetUp := cfg.SMTP.Enabled && cfg.SMTP.Host != ""
	mailCtrl := maildelivery.New(maildelivery.Params{
		SMTP:     smtp.New(cfg.SMTP),
		SetUp:    mailSetUp,
		Failures: mailfailuresrepo.New(db),
		Admins:   appadminsrepo.New(db),
		BaseURL:  cfg.App.BaseURL,
	})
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

	// ── Controllers ────────────────────────────────────────────────────────────
	// One registry for /metrics: the HTTP metrics and the telemetry actions,
	// all labelled with app_version. Nil when prometheus is off, so nothing is
	// counted at all.
	var metricsReg *prometheus.Registry
	var metricsRegisterer prometheus.Registerer
	if cfg.Prometheus.Enabled {
		metricsReg, metricsRegisterer = metricsRegistry(config.Running(cfg.ConfigSvc.Version(), licensed))
	}
	// Cluster mode's metrics, nil with it off: the pieces built before the
	// cluster node (the daemon guard, hook labels read on a miss) are then
	// not there at all.
	var clusterStats *clustermetrics.Metrics
	if cfg.Cluster.Enabled {
		clusterStats = newClusterMetrics(metricsRegisterer)
		clusterNodeLeaseMetrics(clusterStats, lease)
	}
	// Read once the add-ons are built, before anything asks.
	deletedAccounts := deletedaccounts.New(deletedaccounts.Params{Repository: repo, RefreshEvery: cfg.DeletedRefresh})
	accountIDs, err := accountids.Load(appCtx, repo)
	if err != nil {
		return nil, fmt.Errorf("account ids: %w", err)
	}
	// Members' agent tokens are answered for once there is somebody to ask.
	members := access.NewMembers()
	// Launched agents' tokens end when somebody leaves their account.
	numbers := access.NewNumbers(repo)
	tokenSvc := auth.NewTokenService(auth.TokenConfig{
		Members:        members,
		Numbers:        numbers,
		APISecret:      cfg.Auth.APIJWTSecret,
		MCPSecret:      cfg.Auth.MCPJWTSecret,
		Region:         tokenRegion(hostsConfig(cfg, deployment)),
		AccountDeleted: deletedAccounts.Has,
		CurrentAccount: accountIDs.CurrentBase62,
	})

	rateLimiter, gitSyncDelay, recheckEvery := svclimit.New(), time.Duration(0), time.Duration(0)
	if cfg.InTest {
		rateLimiter, gitSyncDelay, recheckEvery = nil, time.Millisecond, 50*time.Millisecond
	}

	// The daemon sockets this process holds. Created up here because
	// four things need it: the controller (deleting an account stops its
	// agents), the API handler (revoking a machine has to close its
	// socket, and only the process holding it can), the daemon mount below, and
	// each workspace's MCP server, which sends /clear down a session's terminal
	// before pushing a task that asked for a clean context.
	machineRegistry := machine.NewRegistry(processID)
	// Nothing more goes to a machine of an account somebody just left, until it
	// is checked again.
	numbers.OnRaise = machineRegistry.HoldAccount

	queue, err := newQueues(cfg.Storage.StorageDir)
	if err != nil {
		return nil, fmt.Errorf("queues: %w", err)
	}
	// The add-ons that are on: none unless one registered. They are built
	// before the controller, which runs their parts; their host reads it
	// once it exists.
	addOnSvc := &addOnServices{
		cfg: cfg, deployment: deployment, db: db.Conn, nextID: ids.NextID, repo: repo, pubsub: pubsubSvc, bus: bus, names: taskAgentCtrl,
		mailer: smtpMailer(cfg.SMTP, mailCtrl), baseURL: cfg.App.BaseURL, storageDir: cfg.Storage.StorageDir, tokenKey: cfg.Auth.SecretsEncryptionKey, otherKey: cfg.Auth.SecretsEncryptionOtherKey,
		accounts: kept.Store,
		news:     mailingsrepo.New(db, kept.Store, nil),
		numbers:  numbers,
		authn:    auth.NewAuthenticator(tokenSvc),
	}
	var addOns []builtAddOn
	var addOnsOff map[string]string
	err = maintained.Build(func() (err error) {
		addOns, addOnsOff, err = buildAddOns(cfg.ConfigSvc, addOnSvc.host)
		return err
	})
	if err != nil {
		return nil, err
	}
	addOnsBuilt(cfg.AppConfig, addOnsOff)
	// Read before the first request, so a restart opens nobody.
	closing := addOnClosedAccounts(addOns)
	closed := newClosedAccounts(closing, db, ids, cfg.InTest)
	addOnSvc.closed = closed
	jobs = append(jobs, closed.Start(jobsCtx))
	if err := chooseAccounts(appCtx, db, kept, addOnAccounts(addOns)); err != nil {
		return nil, err
	}
	if err := deletedAccounts.Load(appCtx); err != nil {
		return nil, fmt.Errorf("deleted accounts: %w", err)
	}
	if err := numbers.Load(appCtx); err != nil {
		return nil, fmt.Errorf("accounts' numbers: %w", err)
	}
	// As soon as a test may ask.
	jobs = append(jobs, numbers.Start(jobsCtx, cmp.Or(recheckEvery, numbersEvery)))
	// One check of a session for every reader of its cookie.
	unused := unusedAccounts(appCtx, db, kept.Store())
	signInAddOn, signInOff := addOnAuthn(cfg.ConfigSvc, addOns, unused.Moved)
	authn := access.NewAuthenticator(tokenSvc, signInAddOn, recheckEvery)
	warnUnused(unused, signInOff)
	accountsUnused(cfg.AppConfig, unused.Accounts)
	// The login page says there is no sign-in with a provider where accounts
	// are kept that only one would open.
	noProviders := signInAddOn == nil && unused.Accounts > 0
	access.WarnRootToken(cfg.Auth.RootAccessToken, signInAddOn != nil, signInOff)
	// And one answer to what that person may do, asked by every door a
	// session opens; nil, without an add-on that gives it, says yes.
	checker := authz.New(addOnAuthz(addOns), recheckEvery)
	addOnSvc.authz = checker
	// The team skills' files are kept in the Teams add-on's own store; those
	// the migration handed over are moved there first.
	teamSkillFiles, err := addOnSvc.files(teamsFiles)
	if err != nil {
		return nil, err
	}
	// In maintenance an earlier start of this same release has done it.
	if !maintained.Now().Active() {
		if err := withMigrationLock(db.Conn(context.Background()), func(conn *gorm.DB) error {
			return moveTeamSkillFiles(conn, crud.AddOnSkillFiles(skillStorageSvc), teamSkillFiles)
		}); err != nil {
			return nil, err
		}
	}
	// After the add-ons, whose tools' series it primes.
	telemetryCtrl := telemetry.New(telemetryParams(cfg.Telemetry, db, pubsubSvc, metricsRegisterer, addOnToolLabels(addOns)))
	// It names the actions of an add-on an admin has just turned on.
	_ = maintained.Build(func() error { startTelemetry(appCtx, telemetryCtrl); return nil })
	base.SetHooks(addOnHooks(addon.Registered()))
	sharedMemory, sharedMemoryBy := addOnWorkspaceMemory(addOns)
	workspaceSkills := addOnWorkspaceSkills(addOns)
	// Built below, once the accounts it asks about can be read.
	var terminalTexts *terminaltext.Store
	slackLinks := slacklinks.New(slacklinks.Params{
		Repository:    repo,
		SlackSvc:      slackSvc,
		TokenKey:      cfg.Auth.SecretsEncryptionKey,
		TokenOtherKey: cfg.Auth.SecretsEncryptionOtherKey,
	})
	// The workspace servers, made further down, end turns for the CRUD controller.
	turns := &agentTurns{}
	// Set once what it closes is there, before any add-on can empty one.
	var onEmptied func(userID int64, workspaceIDs []int64)
	// One at a time on a server: an account's export, or the file of an import.
	bigWork := bigwork.New(1)
	askedNews := addOnNews(addOns)
	var newsIs addon.News
	if askedNews != nil {
		newsIs = *askedNews
	}
	mailingsRepo := mailingsrepo.New(db, kept.Store, askedNews)
	var news crud.News
	if askedNews != nil {
		news = mailingsRepo
	}
	crudCtrl := crud.New(crud.Params{
		News:             news,
		NewsToAll:        newsIs.Everybody,
		BigWork:          bigWork,
		Turns:            turns,
		SlackLinks:       slackLinks,
		IDGen:            ids,
		Repository:       repo,
		Storage:          storageSvc,
		SkillStorage:     skillStorageSvc,
		PanoStorage:      panoStorageSvc,
		LoginIconStorage: loginIconStorageSvc,
		AvatarStorage:    avatarStorageSvc,
		Image:            imgSvc,
		Avatars:          avatarSvc,
		PubSub:           pubsubSvc,
		Limiter:          rateLimiter,
		SkillImport:      skillimport.New(cfg.GitLabApp.Host),
		GitHubApp:        githubapp.New(cfg.GitHubApp),
		GitLabApp:        gitlabapp.New(cfg.GitLabApp, cfg.App.BaseURL),
		TokenKey:         cfg.Auth.SecretsEncryptionKey,
		TokenOtherKey:    cfg.Auth.SecretsEncryptionOtherKey,
		TaskAgents:       taskAgentCtrl,
		GitSync:          gitsync.New(),
		Queue:            queue,
		Machines:         machineRegistry,
		MachineGone:      func(machineID int64) { terminalTexts.DropMachine(machineID) },
		// In cluster mode a failed push is retried by its account's owner.
		GitSyncRetryOnJoin: cfg.Cluster.Enabled,
		GitSyncDelay:       gitSyncDelay,
		MemoryPeers:        memoryPeers(sharedMemory),
		MemoryPeersBy:      sharedMemoryBy,
		GitSyncLegacyBy:    teamsFiles.Name, // team skills and teammates' memory, the server's before Teams became an add-on
		GitSyncAddOns:      addOnGitSync(addOns),
		AddOns:             addOnCrud(addOns),
		License:            cfg.LicenseSvc,
		Region:             signUpRegion(cfg.Regions),
		SignUpsOff:         cfg.Account.SignUpsOff,
		HookStorage:        hookStorageSvc,
		ImportStorage:      importStorageSvc,
		// An add-on may have taken them out of others' accounts as it was deleted.
		AccountDeleted: func(userID int64) { deletedAccounts.Add(userID); numbers.Refresh(appCtx) },
		AccountEmptied: func(userID int64, workspaceIDs []int64) { onEmptied(userID, workspaceIDs) },
		AccountIDs:     accountIDs,
		Closed:         closed.Closed,
	})
	members.Use(authn, crudCtrl)
	// Before Git Sync, whose workers call the add-ons.
	addOnSvc.workspaces = crudCtrl
	// Its workers stop with the app context; what is still queued then
	// stays on disk, and is pushed after the next start.
	if err := crudCtrl.StartGitSync(jobsCtx); err != nil {
		return nil, fmt.Errorf("git sync: %w", err)
	}
	eventConsumer := eventctrl.New(eventctrl.Params{
		Repository: repo,
		PubSub:     pubsubSvc,
		IDGen:      ids,
		Targets:    addOnTriggers(addOns),
	})
	hookCtrl := hook.New(hook.Params{
		Closed:     closed.Closed,
		Repository: repo,
		Storage:    hookStorageSvc,
		Runner:     hookrunner.New(appCtx, hookrunner.Config{MaxPayloadSize: hookSettings.MaxPayloadSize}),
		IDGen:      ids,
		Events:     repo,
		Firer:      eventConsumer,
		PubSub:     pubsubSvc,
		// Off, an account's own hooks can be neither registered nor run.
		AllowUserHooks:    hookSettings.AllowUserHooks,
		TokenKey:          cfg.Auth.SecretsEncryptionKey,
		TokenOtherKey:     cfg.Auth.SecretsEncryptionOtherKey,
		BaseURL:           cfg.App.BaseURL,
		DeliveryRetention: hookSettings.DeliveryRetention,
		OnLabelRead:       clusterStats.HookLabelReads(),
	})
	// Agents read the docs add-ons let their account read too, by id: those
	// shared with its teams.
	agentPano := crud.WithPanoAccess(crudCtrl, addOnPanoAccess(addOns))
	if !maintained.Now().Active() {
		moveLegacySkills(context.Background(), crudCtrl)
	}
	jobs = append(jobs,
		startPanoSweep(jobsCtx, crudCtrl, panoSweepInterval, sweepJitter),
		startMachineSweep(jobsCtx, crudCtrl, machineSweepInterval, sweepJitter),
		ending(func() {
			defer recovery.Log("pano: backfilling doc-task links")
			backfillPanoDocTasks(jobsCtx, repo, crudCtrl)
		}),
		ending(func() { sweepOrphanedMemories(jobsCtx, crudCtrl) }))

	// ── Telemetry aggregator ─────────────────────────────────────────────────
	telemetryAggSvc := telemetryaggregator.New(repo)
	jobs = append(jobs, telemetryAggSvc.Start(jobsCtx), latencyaggregator.New(repo).Start(jobsCtx))

	// ── Auth ──────────────────────────────────────────────────────────
	// The browsers whose sockets this process holds. Call ids must be
	// unguessable: a result is matched to its call by id alone.
	siteHub := sitetools.NewHub(processID, rand.Text)
	machineRelay := machine.NewRelay(machineRegistry)
	// What agents' terminals showed: in this process's memory only.
	terminalTexts = terminaltext.New(terminaltext.Params{
		Repo:    repo,
		Allowed: access.TerminalStillAllowed(checker, authn, crudCtrl),
		KeptOut: access.AccountKeptOut(authn, crudCtrl),
	})

	// The agent launch, built below once the MCP manager it needs exists; the
	// workspace servers read it only when they hand a task over.
	var launcher *agentlaunch.Launcher

	// ── MCP manager ───────────────────────────────────────────────────────────
	addOnTools, addOnGets := addOnWorkspaceParts(addOns)
	addOnMessages := addOnCrud(addOns).Messages
	mcpManager := mcp.NewManager(func(workspaceID int64, userID string) *mcp.WorkspaceServer {
		workspace, workspaceOwner, contentID := agentworkspace.Resolve(context.Background(), repo, workspaceID, userID)
		agentWorkspace := agentworkspace.New(agentworkspace.Deps{Repo: repo, IDs: ids, Events: eventConsumer, Changed: crudCtrl.GitSyncChanged, Texts: addOnWorkspaceTexts(addOns), SharedMemory: sharedMemory}, workspaceID, contentID, workspaceOwner, workspace)
		memory := agentWorkspace.Memory()
		tasks := agenttask.New(agenttask.Deps{Repo: repo, PubSub: pubsubSvc, Bus: bus, IDs: ids, Writers: crudCtrl, Names: taskAgentCtrl, Messages: addOnMessages}, workspaceID, workspaceOwner, workspace)

		srv := mcp.NewWorkspaceServer(
			workspaceID,
			contentID,
			workspaceOwner,
			cfg.App.BaseURL,
			tasks.CreateTask,
			tasks.SetStatus,
			taskAgentCtrl.Register,
			tasks.GetTask,
			tasks.ListTasks,
			tasks.NextTask,
			tasks.Reply,
			tasks.UpdateMessageMetadata,
			tasks.EditMessage,
			func(ctx context.Context, rule string) ([]string, error) {
				return crudCtrl.AllowWorkspaceTool(ctx, entity.AllowWorkspaceToolRequest{
					WorkspaceID: workspace.ID,
					Rule:        rule,
					UserID:      monoflake.ID(workspace.UserID).String(),
				})
			},
			// Type /clear, /model and /effort down this workspace's agent
			// terminal before it is handed a task.
			//
			// Every early return is a workspace that simply has no terminal to
			// type into right now, which is why they are errors only so the
			// caller can log one — the task is pushed either way.
			claudeterminal.New(claudeterminal.Deps{Sessions: repo, Relay: machineRelay, Options: launchOptions(&launcher)}, workspace.ID, workspace.UserID).Prepare,
			agentWorkspace.PublishEvent,
			memory.Load,
			memory.Save,
			memory.Delete,
			&skillStore{crud: crudCtrl, workspaceID: workspaceID, userID: workspaceOwner, groups: workspaceSkills},
			agentPano,
			siteshare.Tools{Repo: repo, Hub: siteHub},
			tasks.RecordToolCall,
			tasks.AnswerToolCall,
			tasks.Plans(),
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
		srv.SetWorkspaceNotes(agentWorkspace.Notes, tasks.RecordAgentNote)
		srv.SetWorkspaceMission(agentWorkspace.Mission)
		srv.SetSupervisor(agentWorkspace.Supervisor)
		if closed != nil {
			srv.SetClosed(closed, monoflake.IDFromBase62(workspaceOwner).Int64())
		}
		srv.SetWritableCheck(agentWorkspace.Writable)
		srv.SetArchivedCheck(agentWorkspace.Archived)
		srv.SetTaskCounter(tasks.CountTasks)
		if sharedMemory != nil {
			srv.SetMemoryHelp(mcp.MemoryHelp{LoadName: sharedMemory.LoadName, SaveName: sharedMemory.SaveName, SaveDetails: sharedMemory.SaveDetails})
		}
		if workspaceSkills != nil {
			srv.SetSkillGroups(*workspaceSkills)
		}
		srv.SetAgentSessions(tasks.Sessions())
		srv.SetWaitingMessages(tasks.Waiting())
		srv.SetTaskBodies(tasks.UpdateBody)
		srv.SetTaskBlockers(tasks)
		srv.SetTaskRow(tasks.GetTaskRow)
		srv.SetFamilyTask(tasks.GetFamilyTask)
		srv.SetTasksInHand(tasks.InHand)
		srv.SetDenyBlock(tasks.BlockAfterDeny)
		srv.SetDenyTold(tasks.EmptyMessageField)
		srv.SetClosings(tasks.Closings)
		srv.SetTaken(tasks.Taken)
		srv.SetEvents(crudCtrl.GetEvent)
		srv.Extend(addOnTools, addOnGets)
		srv.StartPoller(tasks)
		srv.StartPing()
		return srv
	})
	if cfg.Cluster.Enabled {
		mcpManager.SetRouted()
	}
	mcpManager.SetPaused(func() bool { return complete.Now().Active() })
	turns.Manager = mcpManager

	mcpManager.StartWaitingCheck(appCtx, agenttask.WaitedOn(repo))

	// Its launcher and merger are built below, before anything is served.
	taskForks := &autofork.Forker{Crud: crudCtrl, Servers: mcpManager, Bus: bus,
		View: func(t entity.Task) any { return mapper.FromTaskEntityToEventView(t) }}
	slackCtrl := slackctrl.New(slackctrl.Params{
		TaskForks:     taskForks,
		Repository:    noticerepo.New(repo),
		SlackSvc:      slackSvc,
		Crud:          crudCtrl,
		MCPManager:    mcpManager,
		PubSub:        pubsubSvc,
		TokenSvc:      tokenSvc,
		TokenKey:      cfg.Auth.SecretsEncryptionKey,
		TokenOtherKey: cfg.Auth.SecretsEncryptionOtherKey,
		BaseURL:       cfg.App.BaseURL,
		Closed:        closed.Notice,
	})
	if err := slackCtrl.Start(context.Background()); err != nil {
		zlog.Error().Err(err).Msg("failed to start slack controller")
	}
	// Once a start, beside the requests: what an earlier release left.
	jobs = append(jobs, ending(func() {
		defer recovery.Log("slack: removing the links of workspaces that are gone")
		slackLinks.Sweep(jobsCtx)
	}))

	sendsNothing := access.SentNothing(access.IsKeptOut(signInAddOn, authn, crudCtrl, access.SendWait), closed)
	// Emails to the accounts, sent by each instance, a row claimed before its
	// email goes.
	mailingCtrl := mailing.New(mailing.Params{
		Mail:       mailCtrl,
		Repository: mailingsRepo,
		NewsToAll:  newsIs.Everybody,
		NewsSender: newsIs.Sender,
		NewsLacks:  newsIs.Lacks,
		NextID:     ids.NextID,
		SetUp:      mailSetUp,
		Secret:     cfg.Auth.APIJWTSecret,
		BaseURL:    cfg.App.BaseURL,
		KeptOut:    sendsNothing,
	})

	notificationSvc, err := notification.New(notification.Params{
		Repository: noticerepo.New(repo),
		PubSub:     pubsubSvc,
		MemQ:       mqSvc,
		SMTP:       mailCtrl,
		BaseURL:    cfg.App.BaseURL,

		SMTPEnabled:   mailSetUp,
		KeptOut:       sendsNothing,
		ClosedWelcome: closedWelcome(closing),
	})
	if err != nil {
		return nil, fmt.Errorf("notification: %w", err)
	}
	if err := notificationSvc.Start(context.Background()); err != nil {
		zlog.Error().Err(err).Msg("failed to start notification controller")
	}

	importFiles := importfiles.New(importfiles.Params{Repository: repo, Adder: crudCtrl, Getter: linkedfile.New(), Closed: closed.Closed, Email: notificationSvc.EmailAccount})
	importCtrl := accountimport.New(accountimport.Params{
		Repository:   repo,
		Importer:     crudCtrl,
		Store:        importStorageSvc,
		Read:         mapper.FromAccountImportFileToEntity,
		ReadDataFile: mapper.FromDataFileToEntity,
		NextID:       ids.NextID,
		Email:        notificationSvc.EmailAccount,
		Emit:         func(ctx context.Context, e entity.CRUDEvent) { crud.EmitEvent(ctx, pubsubSvc, e) },
		Closed:       closed.Closed,
		Files:        importFiles,
		Work:         bigWork,
		OneWriter:    db.Conn(context.Background()).Dialector.Name() != "postgres",
	})
	uploads := &handlerapi.Uploads{}

	pushCtrl := pushctrl.New(pushctrl.Params{
		Config:     cfg.WebPush,
		Repository: noticerepo.New(repo),
		PubSub:     pubsubSvc,
		IDGen:      ids,
		BasePath:   cfg.App.BasePath,
		KeptOut:    sendsNothing,
		Client:     outsideClient(cfg.InTest),
	})
	if err := pushCtrl.Start(context.Background()); err != nil {
		zlog.Error().Err(err).Msg("failed to start push controller")
	}

	// A clean-up, left to the next start in maintenance.
	if !maintained.Now().Active() {
		eventConsumer.Start(context.Background())
	}

	// The supervisor's listens to tasks, told of changes by the forwarder below.
	taskListeners := handlercoremcp.NewTaskListeners()

	// Central PubSub to EventBus SSE Forwarder. It subscribes before New
	// returns: from a goroutine, the first events could go before it listened.
	// It publishes while it handles an event, and Slack hears it.
	forwarderSub, err := pubsubSvc.Subscribe(context.Background(), pubsub.SubscribeRequest{
		PubSubID: entity.PubSubTopicCRUD,
		Tells:    2,
	})
	if err != nil {
		return nil, fmt.Errorf("subscribe the SSE forwarder to pubsub (id:%d): %w", entity.PubSubTopicCRUD, err)
	}
	go func() {
		zlog.Info().Msg("[app] started central SSE event forwarder")
		var forwarding sync.WaitGroup
		defer func() {
			forwarding.Wait()
			forwarderSub.Done()
		}()
		// apart runs f without holding up the topic.
		apart := func(what string, f func()) {
			forwarding.Go(func() {
				defer recovery.Log(what)
				f()
			})
		}
		for eventMsg := range forwarderSub.Events {
			event, ok := eventMsg.(entity.CRUDEvent)
			if !ok {
				continue
			}

			// Forwarded in the background, so a slow read never holds up the topic.
			apart("forwarding an event to open pages", func() { livestream.ForwardCRUDEvent(context.Background(), repo, crudCtrl, bus, event) })
			apart("syncing pano assignees", func() { livestream.SyncPanoAssignees(context.Background(), crudCtrl, bus, event) })
			apart("refreshing waiting tasks", func() { livestream.RefreshWaitingTasks(context.Background(), repo, pubsubSvc, event) })
			apart("telling task listeners", func() { livestream.NotifyTaskListeners(context.Background(), repo, taskListeners, event) })
			apart("answering for allow all", func() { allowWhenAllowAll(context.Background(), mcpManager, event) })
			apart("refusing for a closed task", func() { livestream.RefuseClosedTaskRequests(context.Background(), repo, mcpManager, event) })
		}
		zlog.Info().Msg("[app] central SSE forwarder pubsub channel closed")
	}()

	// ── Fiber & Routing ────────────────────────────────────────────────────────
	fiberApp := fiber.New(fiber.Config{
		BodyLimit: entity.RequestMaxBytes, // one with files is read past it: see Uploads
	})
	fiberApp.Use(maintenancegate.Mark)
	if cfg.Sentry.Enabled {
		fiberApp.Use(sentryFiber()...)
	}
	if cfg.Prometheus.Enabled {
		registerConnectionGauges(metricsRegisterer, mcpManager.ConnectionCount, machineRegistry.Count)
		fiberApp.Use(prometheusFiber(cfg.Prometheus, metricsReg, metricsRegisterer)...)
	}
	fiberApp.Use(cors.New(cors.Config{
		AllowOrigins:  []string{"*"},
		AllowHeaders:  []string{"Origin", "Content-Type", "Accept", "mcp-session-id", "mcp-protocol-version"},
		ExposeHeaders: []string{"mcp-session-id", "mcp-protocol-version"},
	}))
	fiberApp.Use(fiberzerolog.New(fiberzerolog.Config{
		GetLogger: accessLogger,
		Fields: []string{
			"ip",
			"latency",
			"method",
			"error",
			"status",
		},
		Next: func(c fiber.Ctx) bool {
			return c.Method() == fiber.MethodOptions
		},
		Skip: notFound,
	}))

	// Static Assets
	fiberApp.Use("/", staticHandler(cfg.Web))

	mux := http.NewServeMux()

	// One fork merge for REST and CoreMCP, so both stop the fork's agent first.
	forkMerger := &forkmerge.Merger{Crud: crudCtrl, Machines: machineRegistry, Servers: mcpManager, Bus: bus}

	// One agent launch for REST and CoreMCP, so both keep every gate.
	launcher = newLauncher(cfg, deployment, crudCtrl, mcpManager, machineRegistry, tokenSvc)
	launcher.Number = numbers.Read
	taskForks.Launcher, taskForks.Merger = launcher, forkMerger
	jobs = append(jobs, startForkSweep(jobsCtx, taskForks, forkSweepInterval, forkSweepJitter))

	// Both authorization endpoints share one metadata cache and fetch budget.
	cimd := auth.NewCIMDResolver()

	// CoreMCP Handler
	if _, err := handlercoremcp.New(handlercoremcp.Params{
		CIMD:       cimd,
		Crud:       crudCtrl,
		Pano:       agentPano,
		ForkMerger: forkMerger,
		Launcher:   launcher,
		Agents:     mcpManager,
		Terminals:  terminalTexts,
		Notifier:   mcpManager,
		Servers:    mcpManager,
		TokenSvc:   tokenSvc,
		Authn:      authn,
		Authz:      checker,
		Deployment: deployment,
		Mux:        mux,
		PubSub:     pubsubSvc,
		Public:     cfg.Web,

		OpenAIAppsChallenge: cfg.MCP.OpenAIAppsChallenge,
		TaskListeners:       taskListeners,
		AddOns:              addOnSupervisorParts(addOns, taskAgentCtrl.Register),
		Closed:              coreClosed(closed),
	}); err != nil {
		return nil, fmt.Errorf("coremcp handler: %w", err)
	}

	apps, appAuthn := access.NewApps(signInAddOn, checker, authn, crudCtrl)

	// MCP Handler
	if _, err := handlermcp.New(handlermcp.Params{
		CIMD:         cimd,
		MCPManager:   mcpManager,
		Crud:         crudCtrl,
		TokenSvc:     tokenSvc,
		Authn:        authn,
		Authz:        checker,
		BaseURL:      deployment.AppURL(),
		CoreMCPHosts: deployment.CoreMCPHosts(),
		Deployment:   deployment,
		Mux:          mux,
		Closed:       consentClosed(closed),
		Apps:         apps,
	}); err != nil {
		return nil, fmt.Errorf("mcp handler: %w", err)
	}

	// Cluster mode only: the admin's read-only view of it. The live list
	// is joined further down, so its read is bound late.
	var cluster *clusterNode
	var clusterState clusterstatus.Controller
	if cfg.Cluster.Enabled {
		clusterState = newClusterStatus(cfg, lease, startedAt, func(ctx context.Context) (entity.ClusterInstances, error) { return cluster.instances(ctx) })
	}

	closedGate := apiClosed(closed)

	// API Handler
	apiGroup := fiberApp.Group("/api/v1")
	appAdmins := appadminsrepo.New(db)
	apiHandler, err := handlerapi.New(handlerapi.Params{
		ClusterStatus:     clusterState,
		Crud:              crudCtrl,
		TokenSvc:          tokenSvc,
		Authn:             authn,
		AddOnAuthn:        signInAddOn,
		NoProviders:       noProviders,
		AddOnSignInOff:    signInOff,
		Authz:             checker,
		AppAuthn:          appAuthn,
		Closed:            closedGate,
		MCPManager:        mcpManager,
		MachineRegistry:   machineRegistry,
		TerminalTexts:     terminalTexts,
		EventBus:          bus,
		ForkMerger:        forkMerger,
		Launcher:          launcher,
		TaskForks:         taskForks,
		ACPModeAsks:       acpv1.ModeAsks,
		BaseURL:           deployment.AppURL(),
		Deployment:        deployment,
		Domain:            cfg.App.Domain,
		CookieSecure:      deployment.Secure,
		BasePath:          cfg.App.BasePath,
		RootLoginEnabled:  cfg.Auth.RootLoginEnabled,
		RootToken:         cfg.Auth.RootAccessToken,
		RedirectDomains:   cfg.Auth.AllowedRedirectDomains,
		TermsURL:          cfg.App.TermsURL,
		SignUpsOff:        cfg.Account.SignUpsOff,
		SignUpURL:         cfg.Account.SignUpURL,
		PrivacyURL:        cfg.App.PrivacyURL,
		Sentry:            frontendSentry(cfg.SentryFrontend, cfg.ConfigSvc),
		Version:           svclog.ServiceVersion(cfg.ConfigSvc.Version(), licensed),
		Router:            apiGroup,
		Root:              fiberApp,
		SlackCtrl:         slackCtrl,
		PushCtrl:          pushCtrl,
		Hooks:             hookCtrl,
		AddOnRoutes:       addOnRoutes(addOns),
		AddOnAdminRoutes:  addOnAdminRoutes(addOns),
		AddOnPublicRoutes: addOnPublicRoutes(addOns),
		AddOns:            addOnNames(addOns),
		LinkedAddOns:      linkedAddOnNames(addon.Registered()),
		AppConfig:         cfg.AppConfig,
		License:           cfg.LicenseSvc,
		Regions:           cfg.RegionCtrl,
		LoginIcons:        loginicon.New(loginicon.Params{Storage: loginIconStorageSvc, Image: imgSvc}),
		Mail:              mailCtrl,
		Mailing:           mailingCtrl,
		Maintenance:       complete,
		Imports:           importCtrl,
		Uploads:           uploads,
		AppAdmins: appadmin.New(appadmin.Params{
			Repository: appAdmins, IDs: ids, Image: imgSvc, Key: cfg.Auth.SecretsEncryptionKey,
			OtherKey:    cfg.Auth.SecretsEncryptionOtherKey,
			CallbackURL: cfg.App.BaseURL + handlerapi.AdminOIDCCallbackPath,
		}),
	})
	if err != nil {
		return nil, fmt.Errorf("api handler: %w", err)
	}
	// A task an add-on posts for a person is offered to its agent as the
	// handler offers the person's own.
	if o, ok := apiHandler.(handlerapi.TaskOfferer); ok {
		addOnSvc.offer = o
	}
	if s, ok := apiHandler.(handlerapi.AddOnSignIn); ok {
		addOnSvc.sessions = s
	}

	fiberApp.Get(a2ui.CatalogPath, a2uiCatalogHandler(a2ui.Catalog))

	// SPA Fallback
	fiberApp.Get("/*", func(c fiber.Ctx) error {
		path := c.Path()
		// /admin/v1/ is the operator's API, as /api/ is the users': a route
		// it lacks, such as cluster mode's view with cluster mode off, is
		// not found, never the app shell. /pub/ served no page either: the
		// public stats stream that was there is gone.
		if strings.HasPrefix(path, "/api/") || strings.HasPrefix(path, "/admin/v1/") || strings.HasPrefix(path, "/pub/") || strings.HasPrefix(path, "/mcp") || strings.HasPrefix(path, "/.well-known/") {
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
	// Workspace 0: a machine belongs to an account, not a workspace, and the
	// person watching the machines page may have none open.
	toAccount := func(userID string, evt eventbus.Event) { bus.Publish(0, userID, evt) }
	machineRegistry.OnHeld = announceHeld(toAccount)
	acpV1Hub := acpv1.NewHub()
	// The daemon's socket. On the stdlib mux beside the SSE routes, and for the
	// same structural reason: Fiber is mounted here through an adaptor that
	// synthesises a fasthttp context, and a WebSocket upgrade needs to hijack
	// the real connection, which a synthesised context has none of.
	mux.Handle("/api/v1/daemon/connect", requireDaemonAccount(clusterStats, &machine.Handler{
		Registry: machineRegistry,
		Auth:     machine.StoreAuthenticator{Store: repo},
		// agentrqd sends the account id it was enrolled with, root's former
		// one included.
		DecodeID: func(s string) int64 { return accountIDs.Current(monoflake.IDFromBase62(s).Int64()) },
		Stamped: func(r *http.Request) (int64, bool) {
			stamped, ok := clusteraccount.Stamped(r)
			return accountIDs.Current(stamped), ok
		},
		Serves:  func(userID int64) bool { return cluster != nil && cluster.owned.Owns(userID) },
		OnFrame: daemonFrames(machineRelay, sessionEnds{crudCtrl, acpV1Hub.SessionEnded}, toAccount, newRestarter(cfg, crudCtrl, launcher, closed.Closed), terminalTexts),
		Gone:    func(machineID int64) { terminalTexts.Disconnected(machineID) },
	}))

	// The browser's terminal socket, on the mux for the same hijacking reason.
	mux.Handle("/api/v1/sessions/{id}/terminal", &machine.ViewerHandler{
		Relay:   machineRelay,
		Lookup:  terminalaccess.Lookup{Repo: repo, Tokens: tokenSvc, Authn: authn, Allowed: access.TerminalAllowed(checker, authn), Closed: closed.Closed},
		KeptOut: access.KeptOut(authn, crudCtrl),
		Shut:    access.OrClosed(closed),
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
		Store:     siteshare.Store{Repo: repo, IDs: ids},
		Auth:      browserTicketAuth(tokenSvc),
		Admit:     access.StillAdmitted(authn, crudCtrl),
		Closed:    closed.Closed,
		KeptOut:   access.KeptOut(authn, crudCtrl),
		Shut:      access.OrClosed(closed),
		OnShare:   countSiteShare(crudCtrl, true),
		OnUnshare: countSiteShare(crudCtrl, false),
		MayShare:  access.ShareAllowed(checker, authn, crudCtrl),
		// As the streams and terminals are asked again.
		RecheckPeriod: recheckEvery,
	})

	// Native ACP v1, for acp-gateway in native mode.
	mountACP(mux, acpDeps{
		hub:          acpV1Hub,
		auth:         acpTokenAuth{tokens: tokenSvc, workspaces: crudCtrl},
		counter:      crudCtrl,
		workspaces:   mcpManager,
		mcpURL:       deployment.WorkspaceMCPURL(),
		coreMCPHosts: deployment.CoreMCPHosts(),
		appVersion:   strings.TrimPrefix(cfg.ConfigSvc.Version(), "v"),
	})

	onEmptied = closeEmptied(acpV1Hub, mcpManager, siteHub, machineRelay)
	crudCtrl.StartAccountDeletions(jobsCtx)
	crudCtrl.StartAccountMoves(jobsCtx)
	jobs = append(jobs, deletedAccounts.Start(jobsCtx, deletedaccounts.Work{
		Clear: crudCtrl.ClearDeletedAccount, RemoveFiles: crudCtrl.RemoveDeletedFiles, EraseAdmins: appAdmins.EraseDeleted,
		Close: closeAccount(acpV1Hub, mcpManager, siteHub, machineRelay, bus),
	}))

	streams := handlerapi.ClosedStreams(closedGate, authn, tokenSvc, eventsHandler(crudCtrl, bus, authn, tokenSvc, checker))
	mux.Handle("/api/v1/workspaces/{id}/events", streams)
	mux.Handle("/api/v1/events/stream", streams)
	fiberHandler := uploads.Handler(adaptor.FiberApp(fiberApp))
	mux.Handle("/", fiberHandler)

	// The log shows the fixed words of these routes, add-ons' included.
	for _, route := range fiberApp.GetRoutes(true) {
		svclog.AddRoutes(route.Path)
	}

	var finalRouter = handlerapi.PublicBody(publicFilesFirst(mux, fiberHandler), deployment.CoreMCPHosts())
	// Inside the throttles, so a server that refuses still counts what it does.
	finalRouter = licenselock.New(cfg.LicenseSvc, deployment.CoreMCPHosts())(finalRouter)
	finalRouter = maintenancegate.New(complete, deployment.CoreMCPHosts(), tokenSvc.MintedMCPSession)(finalRouter)
	// By the server's own check, never the add-on's: this runs on every request,
	// static files too, and only asks whose it is.
	finalRouter = ratelimit.New(cfg.Ratelimit.Enabled, ratelimit.Limits{
		PerIP: cfg.Ratelimit.MaxPerIP, PerUser: cfg.Ratelimit.MaxPerUser,
		PerAgent: cfg.Ratelimit.MaxPerAgent, PerUserAgents: cfg.Ratelimit.MaxPerUserAgents,
		Window: cfg.Ratelimit.Window,
	}, tokenSvc, addOnSvc.authn)(finalRouter)
	floodGuard := ddos.New(cfg.Ddos.Enabled, cfg.Ddos.MaxRequestsPerSecond, cfg.Ddos.BlockDuration)
	finalRouter = floodGuard(finalRouter)
	// Where the rate limiter limits nobody, as with a window of zero, agents
	// stay in the flood guard's count of their address.
	if cfg.Ratelimit.Enabled && cfg.Ratelimit.Window > 0 {
		finalRouter = callingagent.Middleware(tokenSvc, routeOf(mux), deployment.CoreMCPHosts())(finalRouter)
	}
	finalRouter = clients.Middleware(finalRouter)
	// Cluster mode only: off, there is no listener, set or middleware.
	if cfg.Cluster.Enabled {
		// checkCluster read the block already.
		pg, _ := clusterPostgres(cfg.ConfigSvc)
		if cluster, err = newClusterNode(cfg.Cluster, clients, clusterHeld{acp: acpV1Hub, mcp: mcpManager}, clusterStats, clusteraccounts.GitSyncOnJoin(appCtx, crudCtrl.GitSyncJoined, clusterStats.GitSyncJoin), bus, notifyStore{DSN: pg.DSN, DB: db}); err != nil {
			return nil, err
		}
		defer func() {
			if cancelOnErr != nil {
				_ = cluster.listener.Close()
			}
		}()
		mcpManager.SetAway(cluster.away)
		// Outside clients.Middleware, so it sees the proxy's own address.
		// Inside record, whose stamp it reads.
		finalRouter = sessionHome(tokenSvc, finalRouter)
		finalRouter = cluster.record(finalRouter)
		cluster.formerAccounts = accountIDs.All()
		if lease != nil {
			cluster.lapsed = lease.Lapsed
			// Outermost, so a refused request reaches no handler or throttle.
			finalRouter = leasegate.New(lease.Lapsed, metricsPath)(finalRouter)
		}
		if err := joinClusterMembers(appCtx, cluster, liveness, beats, cfg.Cluster); err != nil {
			return nil, err
		}
	}

	// Slack Webhook Handler, after the cluster node: in cluster mode a
	// request runs only on its account's owner.
	var slackOwner func(string, http.Handler) http.Handler
	if cluster != nil {
		slackOwner = cluster.homeSlack(slackSvc, repo)
		// The CRUD consumers that hold memory run on the account's owner too.
		if err := cluster.homeCRUD(pubsubSvc, crudInMemory(repo, taskListeners, mcpManager, machineRegistry, terminalTexts)); err != nil {
			return nil, err
		}
	}
	slackEvents := slackevents.New(slackevents.Params{Repository: slackeventsrepo.New(db)})
	jobs = append(jobs, slackEvents.Start(jobsCtx))
	jobs = append(jobs, mailingCtrl.Run(jobsCtx))
	slackHandling := &sync.WaitGroup{}
	handlerslack.New(handlerslack.Params{
		SlackCtrl: slackCtrl,
		Events:    slackEvents,
		SlackSvc:  slackSvc,
		TokenSvc:  tokenSvc,
		BaseURL:   cfg.App.BaseURL,
		Mux:       mux,
		Wrap:      slackOwner,
		Handling:  slackHandling,
	})
	if cfg.Sentry.Enabled {
		finalRouter = reportPanics(finalRouter)
	}

	probes := health.New(pingDB(db))
	if cluster != nil {
		cluster.databaseAway = probes.Away
	}
	if lease != nil {
		probes.WaitWhile(lease.Lapsed)
	}
	jobs = append(jobs, ending(func() {
		probes.WatchDatabase(jobsCtx, func() { bus.Broadcast(eventbus.Event{Type: eventDatabaseAway, Payload: struct{}{}}) })
	}))

	// Outside every gate above: net/http reads what is left of a refused
	// request's body before the refusal goes out.
	finalRouter = handlerapi.PublicDeadline(finalRouter, deployment.CoreMCPHosts())

	serverSvc, err := server.New(server.Params{
		Config: server.Config{
			Config:           hostsConfig(cfg, deployment),
			Port:             cfg.App.Port,
			SSLPort:          cfg.App.SSLPort,
			SSLEnabled:       cfg.SSL.Enabled,
			SSLCacheDir:      cfg.SSL.CacheDir,
			LetsencryptEmail: cfg.SSL.LetsencryptEmail,
		},
		Router:        finalRouter,
		HTTPPortGuard: func(h http.Handler) http.Handler { return clients.Middleware(floodGuard(h)) },
		Probes:        map[string]http.Handler{health.LivePath: probes, health.ReadyPath: probes},
		CertStore:     certStore,
		Listening:     onListening(afterMaintenance(appCtx, maintained, recordRegion(appCtx, cfg.RegionCtrl)), afterMaintenance(appCtx, maintained, recordAddOnsOn(appCtx, cfg.AppConfig, addOns))),
	})
	if err != nil {
		return nil, fmt.Errorf("server service: %w", err)
	}

	// Last, so no step after it can fail and leave their work running.
	if maintained.Now().Active() {
		addOns = startAddOnsLater(appCtx, maintained, addOns, started)
	} else if err := startAddOns(appCtx, appCancel, addOns); err != nil {
		return nil, err
	} else {
		close(started)
	}
	// Only now: a delivery waiting from before this start tells the listeners
	// above of its tasks, and has the add-ons make their work.
	hookCtrl.Start(appCtx)
	// The scheduler for the same reason: it reads the schedules at once, and
	// announces the runs that came due while no server ran.
	// And the crud controller's workers, all of them started by now.
	jobs = append(jobs, scheduler.New(repo, ids, bus, pubsubSvc, closed.Closed).Start(jobsCtx), ending(crudCtrl.WaitForWorkers),
		ending(func() { importCtrl.Run(jobsCtx) }), ending(func() { importFiles.Run(jobsCtx) }))

	links.set(maintenanceLinks{
		machines: machineRegistry, terminals: machineRelay, browsers: siteHub, acp: acpV1Hub, bus: bus,
		mail: mqSvc, slack: slackHandling, flush: []interface{ Flush() }{telemetryCtrl, taskAgentCtrl},
	})
	jobs = append(jobs, maintained.Follow(jobsCtx))

	if cluster != nil {
		cluster.serve()
	}

	if cfg.AppConfig != nil {
		followLicense(appCtx, cfg.AppConfig, licenseFollowEvery)
	}

	cancelOnErr = nil // App takes ownership; defer must not cancel.
	return &App{maintenance: maintained, cluster: cluster, lease: lease, liveness: liveness, beats: beats, hooks: hookCtrl, server: serverSvc, bus: bus, pubsub: pubsubSvc, telemetry: telemetryCtrl, taskAgents: taskAgentCtrl, terminalTexts: terminalTexts, acpV1Hub: acpV1Hub, taskListeners: taskListeners, questions: mcpManager, probes: probes, memq: mqSvc, queue: queue, addOns: addOns, db: ownDB, drainDelay: cfg.App.DrainDelay, cancel: appCancel, stopJobs: stopJobs, jobs: jobs, slackHandling: slackHandling}, nil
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
// newLauncher builds the agent launch, giving agents the same MCP addresses
// the API hands out.
func newLauncher(cfg Config, d hosts.Deployment, c agentlaunch.Crud, agents agentlaunch.Agents, machines *machine.Registry, tokens agentlaunch.Tokens) *agentlaunch.Launcher {
	return &agentlaunch.Launcher{
		Crud:     c,
		Agents:   agents,
		Machines: machines,
		Tokens:   tokens,
		URLs:     d,
		TokenKey: security.SecretFingerprint(cfg.Auth.SecretsEncryptionKey, cfg.Auth.MCPJWTSecret),
		// Only v1 exists on this server yet; v2 stays off.
		ACPEnabled: func(v string) bool { return v == "1" },
		License:    cfg.LicenseSvc,
	}
}

// numbersEvery is how long after another server raised an account's number
// this one still takes the tokens it ended.
const numbersEvery = 10 * time.Second

// newRestarter builds what starts agents again after their token is refused.
func newRestarter(cfg Config, sessions agentlaunch.RestartSessions, l *agentlaunch.Launcher, closed func(int64) bool) *agentlaunch.Restarter {
	return agentlaunch.NewRestarter(agentlaunch.RestarterParams{
		Config: cfg.AppConfig, Secret: cfg.Auth.MCPJWTSecret, Sessions: sessions, Launch: l.StartAgain, Closed: closed, Number: l.Number,
		Fingerprint: func(secret string) string {
			return security.SecretFingerprint(cfg.Auth.SecretsEncryptionKey, secret)
		},
	})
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
		zlog.Warn().Err(err).Msg("idgen: no node id is configured and none could be derived; using 1, so set AGENTRQ_NODE_ID when running several instances")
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

// namesAFile reports whether a request path names a file rather than a page.
//
// A file carries an extension in its last segment; an SPA route — /login, or
// /workspaces/abc — does not. The frontend build has no extensionless output,
// so the distinction holds for everything actually on disk.
func namesAFile(path string) bool {
	dot := strings.LastIndex(path, ".")
	return dot != -1 && dot > strings.LastIndex(path, "/")
}

// hashedFileCacheControl is sent with a file whose name carries a hash of its
// content: a new version is a new name, so a kept copy is never stale.
const hashedFileCacheControl = "public, max-age=31536000, immutable"

// drawerScript is a diagram drawer's script, named for its content by
// frontend/drawers.vite.js. Its document, drawers/<format>.html, is not.
var drawerScript = regexp.MustCompile(`^/drawers/[a-z]+-[0-9a-f]{8}\.js$`)

// namesHashedFile reports whether path names a file whose name changes with
// its content: everything the build writes under /assets/, and the drawer
// scripts. index.html, sw.js and the manifest name the new files, so they
// keep fixed names and are never cached.
func namesHashedFile(path string) bool {
	return strings.HasPrefix(path, "/assets/") || drawerScript.MatchString(path)
}

// staticHandler serves the web app's files from web, each as its .br or .gz
// copy when the build carries one and the client accepts it, and lets the
// browser keep a file whose name changes with its content.
func staticHandler(web fs.FS) fiber.Handler {
	serve := serveStaticFile(web)
	return func(c fiber.Ctx) error {
		if skipStaticHandler(c.Path()) {
			return c.Next()
		}
		err := serve(c)
		// Only a file that was found: a 404 must not be kept for a year.
		if err == nil && c.Response().StatusCode() == fiber.StatusOK && namesHashedFile(c.Path()) {
			c.Set(fiber.HeaderCacheControl, hashedFileCacheControl)
		}
		return err
	}
}

// serveStaticFile sends the file a request names from web.
func serveStaticFile(web fs.FS) fiber.Handler {
	// A miss goes on to the routes behind as a 404, which the app shell keeps.
	files := static.New("", static.Config{FS: web, NotFoundHandler: func(c fiber.Ctx) error {
		return c.Status(fiber.StatusNotFound).Next()
	}})
	return func(c fiber.Ctx) error {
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
// asset is still reported. Not under an API: the miss would leave its 404 on
// the answer of a route such as /export.csv.
func skipStaticHandler(path string) bool {
	if strings.HasPrefix(path, "/api/") || strings.HasPrefix(path, "/admin/v1/") || strings.HasPrefix(path, "/mcp") {
		return true
	}
	if path == "/" || path == "/index.html" {
		return true
	}
	return !namesAFile(path)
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
			UserID:      at.AccountID,
			WorkspaceID: at.WorkspaceID,
			SessionID:   int64(sessionID),
			Open:        open,
		})
	}
}

// streamPing is the event stream's heartbeat: a named event, never a comment,
// because a page sees no comment and so cannot tell a quiet stream from a
// dead one — after a sleep, a connection can die without the browser hearing.
var streamPing = []byte("event: ping\ndata: {}\n\n")

// streamPingInterval is how often it goes out; a var so a test need not wait.
var streamPingInterval = 30 * time.Second

// eventDatabaseAway tells every open page to look for itself: a page nobody
// uses asks for nothing, and would never learn it.
const eventDatabaseAway = "server.databaseAway"

func eventsHandler(ctrl crud.Controller, bus *eventbus.Bus, authn auth.Authenticator, tokens auth.TokenService, deciding ...*authz.Checker) http.Handler {
	// What the person may do; nil, everything, without an add-on that says.
	checker := append(deciding, nil)[0]
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		token := auth.SessionCookie(tokens, auth.CookieValues(r, "at"))
		if token == "" {
			http.Error(w, "Unauthorized", http.StatusUnauthorized)
			return
		}
		who, err := authn.Authenticate(r.Context(), token)
		if errors.Is(err, auth.ErrUnavailable) {
			http.Error(w, auth.ErrUnavailable.Error(), http.StatusServiceUnavailable)
			return
		}
		if reason := auth.AccountRefused(err); reason != "" {
			w.Header().Set(auth.RefusalHeader, reason)
			http.Error(w, reason, http.StatusForbidden)
			return
		}
		if err != nil {
			http.Error(w, "Unauthorized", http.StatusUnauthorized)
			return
		}
		if !who.ShowsAccount(auth.PageAccount(r)) {
			w.Header().Set(auth.RefusalHeader, auth.ErrPageAccount.Error())
			w.Header().Set(auth.PageAccountHeader, who.AccountID())
			http.Error(w, auth.ErrPageAccount.Error(), http.StatusConflict)
			return
		}
		// Who may is the person's; what is watched is the account's.
		personID, accountID := who.PersonID, who.AccountID()

		workspaceIDParam := r.PathValue("id")
		var workspaceID int64
		if workspaceIDParam != "" {
			workspaceID = monoflake.IDFromBase62(workspaceIDParam).Int64()
			if workspaceID == 0 {
				http.Error(w, "Invalid workspace ID", http.StatusUnprocessableEntity)
				return
			}

		}
		// Asked before it is looked up, so one refused is answered as one that
		// is not there, and an add-on failing too.
		scope, objects := access.StreamQuestion(workspaceID)
		if refused, err := checker.Allow(r.Context(), who, scope, objects...); err != nil {
			authzanswer.Answer(w, r, audit.RequestSourceAPI, personID, accountID, scope, refused, err)
			return
		}
		if workspaceID != 0 {
			ok, err := ctrl.CheckWorkspaceAccess(r.Context(), workspaceID, accountID)
			if err != nil {
				status, msg := mapper.FromErrorToStatus(err)
				http.Error(w, msg, status)
				return
			}
			if !ok {
				if checker != nil {
					authzanswer.NotFound(w)
					return
				}
				http.Error(w, "Forbidden", http.StatusForbidden)
				return
			}
		}

		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("Connection", "keep-alive")
		w.Header().Set("Access-Control-Allow-Origin", "*")

		ch := bus.Subscribe(workspaceID, personID, accountID)
		defer bus.Unsubscribe(workspaceID, accountID, ch)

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

		ticker := time.NewTicker(streamPingInterval)
		defer ticker.Stop()
		keptOut := authn.Watch(r.Context(), func(context.Context) (auth.Identity, error) { return who, nil })
		if checker != nil {
			keptOut = checker.Watch(r.Context(), keptOut, access.AsPerson(checker, authn, r, who, scope, objects))
		}

		for {
			select {
			case <-keptOut:
				return
			case data, ok := <-ch:
				if !ok {
					return
				}
				_, _ = w.Write(data)
				flusher.Flush()
			case <-ticker.C:
				_, _ = w.Write(streamPing)
				flusher.Flush()
			case <-r.Context().Done():
				return
			}
		}
	})
}

// Handler answers every request the server does, without listening: a test
// calls it (addon/servertest).
func (a *App) Handler() http.Handler { return a.server.(http.Handler) }

// hookStopTimeout is how long shutdown waits for the hook workers, which cut
// a hook short and only finish their writes.
const hookStopTimeout = 5 * time.Second

// jobStopTimeout is how long shutdown waits for the job under way, and
// eventStopTimeout then for the events not yet handled.
var (
	jobStopTimeout   = 5 * time.Second
	eventStopTimeout = 5 * time.Second
)

// ending runs f on a goroutine of its own, and answers a channel closed once
// it has returned.
func ending(f func()) <-chan struct{} {
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer recovery.Log("a job of the server")
		f()
	}()
	return done
}

// stopWork ends the jobs and then has every event handled, while there is
// still a database: left running, they would fail on a closed one, and a run
// or a roll-up could be left half made. Each has time of its own, since the
// requests may have used all of ctx's.
func (a *App) stopWork(ctx context.Context) {
	ctx = context.WithoutCancel(ctx)
	jobsCtx, cancel := context.WithTimeout(ctx, jobStopTimeout)
	defer cancel()
	if a.stopJobs != nil {
		a.stopJobs()
	}
	jobs := a.jobs
	if a.questions != nil {
		jobs = append(jobs, ending(a.questions.StopPolling))
	}
	if a.slackHandling != nil {
		jobs = append(jobs, ending(a.slackHandling.Wait))
	}
	for _, done := range jobs {
		select {
		case <-done:
		case <-jobsCtx.Done():
		}
	}
	if jobsCtx.Err() != nil {
		zlog.Warn().Msg("shutdown: not every job ended in time")
	}
	if a.pubsub == nil {
		return
	}
	eventsCtx, cancel := context.WithTimeout(ctx, eventStopTimeout)
	defer cancel()
	if err := a.pubsub.Close(eventsCtx); err != nil {
		zlog.Warn().Err(err).Msg("shutdown: not every event was handled")
	}
}

// Run serves until the server stops. It leaves the app context alone: the
// server stops as soon as Shutdown begins, while requests are still draining,
// and Shutdown cancels the context once they are done.
func (a *App) Run() error {
	return a.server.Run()
}

// Shutdown gracefully stops the app, within ctx's deadline. Readiness fails
// and the app keeps serving for the drain delay. Then the native ACP links,
// the supervisor's task listens, the questions agents wait on and the event
// streams end, in-flight requests finish, and only after them the app context is cancelled, so the consumers
// wired to it still see what those requests published. Queued emails are
// sent, and buffered telemetry, agent names and Sentry events written, before
// it returns.
// Safe to call once on SIGINT/SIGTERM.
func (a *App) Shutdown(ctx context.Context) error {
	// Before anything is waited for: in maintenance it may wait itself.
	if a.maintenance != nil {
		a.maintenance.Stop()
	}
	// First, so the next live list leaves this instance out while it drains.
	if a.cluster != nil {
		a.cluster.drain(ctx)
	}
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
	if a.questions != nil {
		a.questions.CloseQuestions()
	}
	err := a.server.Shutdown(ctx)
	waited := time.Now()
	// Before the context ends, and while there is a database: what the hook
	// workers cannot finish is released for another instance or the next
	// start. With time of its own, since the requests may have used it all.
	if a.hooks != nil {
		stopCtx, stop := context.WithTimeout(context.WithoutCancel(ctx), hookStopTimeout)
		a.hooks.Stop(stopCtx)
		stop()
	}
	a.stopWork(ctx)
	// Those waits had time of their own: the steps below keep what was left
	// for them, to send what is queued and give the lease back. Not when the
	// caller gave up.
	if deadline, ok := ctx.Deadline(); ok && !errors.Is(ctx.Err(), context.Canceled) {
		rest, cancel := context.WithDeadline(context.WithoutCancel(ctx), deadline.Add(time.Since(waited)))
		defer cancel()
		ctx = rest
	}
	if a.cluster != nil {
		if cerr := a.cluster.shutdown(ctx); cerr != nil {
			zlog.Warn().Err(cerr).Msg("shutdown: the internal listener did not stop cleanly")
		}
	}
	a.cancel()
	if a.memq != nil {
		if qerr := a.memq.Drain(ctx); qerr != nil {
			zlog.Warn().Err(qerr).Msg("shutdown: queued emails not all sent")
		}
	}
	if a.queue != nil {
		a.queue.Close(ctx)
	}
	if aerr := stopAddOns(ctx, a.addOns); aerr != nil {
		zlog.Warn().Err(aerr).Msg("shutdown: an add-on did not stop")
	}
	if a.telemetry != nil {
		a.telemetry.Close()
	}
	if a.taskAgents != nil {
		a.taskAgents.Close()
	}
	a.terminalTexts.Close()
	// Last before the database: nothing mints an id after it.
	if a.lease != nil {
		a.lease.Release(ctx)
	}
	sentry.Flush(sentryFlushTimeout)
	if a.liveness != nil {
		a.beats.Close(ctx)
		a.liveness.Close(ctx)
	}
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
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if isPublicFile(r) {
			fiber.ServeHTTP(w, r)
			return
		}
		mux.ServeHTTP(w, r)
	})
}

func isPublicFile(r *http.Request) bool {
	return strings.HasPrefix(r.URL.EscapedPath(), handlerapi.PublicFilesPrefix+"/")
}

// routeOf answers the mux's pattern a request goes to, "" for a public file,
// which the mux never sees.
func routeOf(mux *http.ServeMux) func(*http.Request) string {
	return func(r *http.Request) string {
		if isPublicFile(r) {
			return ""
		}
		_, pattern := mux.Handler(r)
		return pattern
	}
}

// migratedModels is every table AutoMigrate keeps in step with its model.
func migratedModels() []any {
	return append(model.Migrated(), addOnModels()...)
}

// smtpMailer is svc when SMTP is set up, else nil: the server sends no email.
func smtpMailer(cfg smtp.Config, svc smtp.Service) smtp.Service {
	if !cfg.Enabled || cfg.Host == "" {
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
	crud.MemoryRule = mcp.MemoryRule
	skill.MaxSkillFileBytes = cmp.Or(cfg.Skills.MaxFileSize, skill.DefaultMaxSkillFileBytes)
	skill.MaxFiles = cmp.Or(cfg.Skills.MaxFiles, skill.DefaultMaxFiles)
	crud.PanoMaxTTLDays = cmp.Or(cfg.Pano.MaxTTLDays, crud.DefaultPanoMaxTTLDays)
	crud.PanoDefaultTTLDays = cmp.Or(cfg.Pano.DefaultTTLDays, crud.PanoMaxTTLDays)
	// Not cmp.Or: 0 is no cap here, not "unset".
	crud.MachineMaxSessions = cfg.Machines.MaxSessions
	crud.AccountMaxExportsPerDay = cfg.Account.MaxExportsPerDay
	accountimport.MaxPerDay = cfg.Account.MaxImportsPerDay
	entity.AttachmentMaxMB = cmp.Or(cfg.Storage.AttachmentMaxMB, entity.DefaultAttachmentMaxMB)
	entity.AccountImportMaxMB = cmp.Or(cfg.Account.ImportMaxMB, entity.DefaultAccountImportMaxMB)
	entity.AccountImportFileHosts, _ = linkedfile.ParseHosts(cfg.Account.ImportFileHosts) // checked above
	entity.AccountImportMaxFiles = cmp.Or(cfg.Account.ImportMaxFiles, entity.DefaultAccountImportMaxFiles)
	entity.AccountImportFilesMaxMB = cmp.Or(cfg.Account.ImportFilesMaxMB, entity.DefaultAccountImportFilesMaxMB)
	entity.ExportsOff = entity.ExportSwitches{Accounts: cfg.Account.ExportsOff, Teams: cfg.Account.TeamExportsOff, Projects: cfg.Account.ProjectExportsOff}
	return nil
}

// checkLimits refuses a limit out of its range.
func checkLimits(cfg Config) error {
	if _, err := linkedfile.ParseHosts(cfg.Account.ImportFileHosts); err != nil {
		return fmt.Errorf("account.importFileHosts: %w", err)
	}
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
	case cfg.Account.MaxImportsPerDay < 0:
		return fmt.Errorf("account.maxImportsPerDay: %d is negative", cfg.Account.MaxImportsPerDay)
	case cfg.Storage.AttachmentMaxMB < 0 || cfg.Storage.AttachmentMaxMB > entity.MostAttachmentMaxMB:
		return fmt.Errorf("storage.attachmentMaxMb: %d is not between 0 and %d", cfg.Storage.AttachmentMaxMB, entity.MostAttachmentMaxMB)
	case cfg.Account.ImportMaxMB < 0 || cfg.Account.ImportMaxMB > entity.MostAccountImportMaxMB:
		return fmt.Errorf("account.importMaxMb: %d is not between 0 and %d", cfg.Account.ImportMaxMB, entity.MostAccountImportMaxMB)
	case cfg.Account.ImportMaxFiles < 0 || cfg.Account.ImportMaxFiles > entity.MostAccountImportMaxFiles:
		return fmt.Errorf("account.importMaxFiles: %d is not between 0 and %d", cfg.Account.ImportMaxFiles, entity.MostAccountImportMaxFiles)
	case cfg.Account.ImportFilesMaxMB < 0:
		return fmt.Errorf("account.importFilesMaxMb: %d is negative", cfg.Account.ImportFilesMaxMB)
	}
	return nil
}

// effectiveCookieSecure is the auth cookie's Secure flag: app.cookieSecure
// when set, otherwise on with ssl, and on in cluster mode, where ssl is
// refused because TLS is terminated in front of the instances.
func effectiveCookieSecure(cfg Config) bool {
	switch strings.ToLower(strings.TrimSpace(cfg.App.CookieSecure)) {
	case "true", "1", "yes":
		return true
	case "false", "0", "no":
		return false
	}
	return cfg.SSL.Enabled || cfg.Cluster.Enabled
}
