// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"

	"github.com/agentrq/agentrq/backend/internal/controller/acpv1"
	"github.com/agentrq/agentrq/backend/internal/controller/clusterconnections"
	"github.com/agentrq/agentrq/backend/internal/controller/mcp"
	"github.com/agentrq/agentrq/backend/internal/controller/nodelease"
	"github.com/agentrq/agentrq/backend/internal/controller/ownedaccounts"
	slackctrl "github.com/agentrq/agentrq/backend/internal/controller/slack"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/handler/api/middleware/clientip"
	"github.com/agentrq/agentrq/backend/internal/handler/api/middleware/clusteraccount"
	"github.com/agentrq/agentrq/backend/internal/handler/internalapi"
	handlerslack "github.com/agentrq/agentrq/backend/internal/handler/slack"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/agentrq/agentrq/backend/internal/repository/dbconn"
	leaserepo "github.com/agentrq/agentrq/backend/internal/repository/nodelease"
	"github.com/agentrq/agentrq/backend/internal/service/clusterauth"
	"github.com/agentrq/agentrq/backend/internal/service/config"
	"github.com/agentrq/agentrq/backend/internal/service/eventbus"
	slacksvc "github.com/agentrq/agentrq/backend/internal/service/slack"
	"github.com/gofiber/fiber/v3"
	"github.com/mustafaturan/monoflake"
	"github.com/prometheus/client_golang/prometheus"
	zlog "github.com/rs/zerolog/log"
	"gorm.io/gorm"
)

// ClusterConfig runs this instance as one of several behind the cluster proxy. Off
// by default, and off none of the cluster code runs. Env-only: the instance
// id and address differ per instance, and the stored config is shared.
type ClusterConfig struct {
	Enabled bool `yaml:"enabled"`
	// InstanceID names this instance to the cluster proxy: AGENTRQ_INSTANCE_ID.
	// Unset, it is "node-<node>", the node held in the database, which
	// differs per live instance and stays with a host across restarts.
	InstanceID string `yaml:"instanceId"`
	// InternalAddr is the private host:port /internal/v1/* is served on.
	// Either address may be a port alone: the host is then detected at
	// startup, the source address of the route to Postgres.
	InternalAddr string `yaml:"internalAddr"`
	// UpstreamAddr is the host:port the cluster proxy sends this instance's
	// public traffic to, as the live list of instances names it.
	UpstreamAddr string `yaml:"upstreamAddr"`
	// Secret signs and verifies internal calls; SecretPrevious also
	// verifies, while a secret is rotated.
	Secret         string `yaml:"secret"`
	SecretPrevious string `yaml:"secretPrevious"`
}

// clusterBlobStores are the stores that must all be in S3: another instance
// reads what this one writes.
var clusterBlobStores = []string{"artifacts", "skills", "pano", "hooks"}

// checkCluster refuses cluster mode without what several instances need,
// naming the missing setting.
func checkCluster(cfg Config, c config.Service) error {
	cl := cfg.Cluster
	if !cl.Enabled {
		return nil
	}
	pg, err := clusterPostgres(c)
	if err != nil {
		return err
	}
	if !pg.Enabled {
		return errors.New("cluster: postgres.enabled (AGENTRQ_POSTGRES_ENABLED) must be true, SQLite cannot run cluster mode: it is one instance's file, and instances send each other events through Postgres")
	}
	if strings.TrimSpace(pg.DSN) == "" {
		return errors.New("cluster: postgres.dsn must be set: instances send each other events through Postgres")
	}
	for _, section := range clusterBlobStores {
		var store BlobStorageConfig
		if err := c.Populate(section, &store); err != nil {
			return fmt.Errorf("cluster: %s: %w", section, err)
		}
		if !strings.EqualFold(strings.TrimSpace(store.Storage), blobStorageS3) {
			return fmt.Errorf("cluster: %s.storage (AGENTRQ_%s_STORAGE) must be s3", section, strings.ToUpper(section))
		}
	}
	if _, ok, err := bucketConfig(c); err != nil || !ok {
		return errors.New("cluster: s3.endpoint and s3.bucket (AGENTRQ_S3_ENDPOINT, AGENTRQ_S3_BUCKET) must be set, for avatars and sign-in icons")
	}
	switch {
	case cfg.Idgen.Node > nodelease.MaxNode:
		// Unset, the instance leases one; set, it must fit monoflake's 10 bits.
		return fmt.Errorf("%w: %d", nodelease.ErrConfiguredNode, cfg.Idgen.Node)
	case len(cl.Secret) < clusterauth.MinSecretBytes:
		return fmt.Errorf("cluster: cluster.secret (AGENTRQ_CLUSTER_SECRET) must be at least %d bytes", clusterauth.MinSecretBytes)
	case cl.SecretPrevious != "" && len(cl.SecretPrevious) < clusterauth.MinSecretBytes:
		return fmt.Errorf("cluster: cluster.secretPrevious (AGENTRQ_CLUSTER_SECRET_PREVIOUS) must be at least %d bytes when set", clusterauth.MinSecretBytes)
	case cfg.SSL.Enabled:
		// Each instance would renew the same certificate on its own, with no
		// shared lock, and overwrite the others' copy in S3.
		return errors.New("cluster: ssl.enabled (AGENTRQ_SSL_ENABLED, or /admin/config once stored) must be off in cluster mode: TLS is terminated in front of the instances, which obtain no certificates")
	case strings.TrimSpace(cfg.Network.TrustedProxies) == "":
		// The owned set believes the proxy's stamp only from a trusted peer.
		return errors.New("cluster: network.trustedProxies (AGENTRQ_TRUSTED_PROXIES) must name the cluster proxy's addresses")
	}
	// A port alone (":8080") is completed at startup with the address
	// detected from the route to Postgres (clusterAddrDetector).
	if _, port, err := net.SplitHostPort(cl.UpstreamAddr); err != nil || port == "" {
		return fmt.Errorf("cluster: cluster.upstreamAddr (AGENTRQ_CLUSTER_UPSTREAM_ADDR) must be the host:port the cluster proxy reaches this instance on, or :port to detect the host: %q", cl.UpstreamAddr)
	}
	_, port, err := net.SplitHostPort(cl.InternalAddr)
	if err != nil || port == "" {
		return fmt.Errorf("cluster: cluster.internalAddr (AGENTRQ_CLUSTER_INTERNAL_ADDR) must be a host:port, or :port to detect the host: %q", cl.InternalAddr)
	}
	// The public server listens on every interface: its port would put
	// /internal/v1/* on the public address.
	if public := strconv.Itoa(cfg.App.Port); port == public {
		return fmt.Errorf("cluster: cluster.internalAddr (AGENTRQ_CLUSTER_INTERNAL_ADDR) must not use the public port (%s): %q", public, cl.InternalAddr)
	}
	return nil
}

// clusterPostgresConfig is what cluster mode reads of the postgres block.
type clusterPostgresConfig struct {
	Enabled bool   `yaml:"enabled"`
	DSN     string `yaml:"dsn"`
}

// clusterPostgres reads the postgres block: the database every instance
// shares, and the notification listener connects to on its own.
func clusterPostgres(c config.Service) (clusterPostgresConfig, error) {
	var pg clusterPostgresConfig
	if err := c.Populate("postgres", &pg); err != nil {
		return pg, fmt.Errorf("cluster: postgres: %w", err)
	}
	return pg, nil
}

// clusterNode is what cluster mode adds to an instance: the internal
// listener, the owned accounts, the notifier and membership. Nil when
// cluster mode is off.
type clusterNode struct {
	internal *fiber.App
	listener net.Listener
	owned    ownedaccounts.Controller
	// record wraps the public router, so it sees every request.
	record func(http.Handler) http.Handler
	// routes is the internal group, behind the signature check.
	routes  fiber.Router
	metrics *clusterMetrics
	// notify sends the events made here for accounts owned elsewhere to
	// their owner, and applies those sent here for accounts owned here.
	notify *clusterNotifier
	// members is this instance's part in the live list of instances; nil
	// until joinMembers, and without Postgres.
	members *membership
	// fenced is set while this instance is out of the list in force:
	// it then owns no account and does no owner's work.
	fenced atomic.Bool
	// sweeping is set while a fence's releaseHeld runs.
	sweeping atomic.Bool
	held     clusterHeld
	// counts writes this instance's agent streams to the database; nil
	// until New sets it.
	counts     *clusterconnections.Counts
	instanceID string
}

// clusterHeld is what an instance holds for an account in its own memory,
// and lets go of when the account moves.
type clusterHeld struct {
	acp *acpv1.Hub
	mcp *mcp.Manager
}

// newClusterNode binds the internal address, so a taken port stops startup,
// and builds the rest, counting on m: from then on bus hands the notifier,
// on store, what it has no subscriber for, and delivers what another
// instance sent here. held is what release lets go of; onJoin runs when an
// account joins the owned set.
func newClusterNode(cl ClusterConfig, clients *clientip.Resolver, held clusterHeld, m *clusterMetrics, onJoin func(account int64), bus *eventbus.Bus, store notifyStore) (*clusterNode, error) {
	if portOnly(cl.InternalAddr) {
		// New fills a port alone in first; bound as is, it is every interface.
		return nil, fmt.Errorf("cluster: cluster.internalAddr (AGENTRQ_CLUSTER_INTERNAL_ADDR) %q has no host: the internal listener never binds every interface", cl.InternalAddr)
	}
	ln, err := net.Listen("tcp", cl.InternalAddr)
	if err != nil {
		return nil, fmt.Errorf("cluster: listen on cluster.internalAddr: %w", err)
	}
	auth := clusterauth.New(clusterauth.Params{Secret: cl.Secret, Previous: cl.SecretPrevious, From: cl.InstanceID})
	// Set before any account can join: only a proxied request records one.
	var notify *clusterNotifier
	owned := ownedaccounts.New(func(account int64) {
		notify.join(account)
		if onJoin != nil {
			onJoin(account)
		}
	})
	m.ownedSize(owned.Len)

	notify = newClusterNotifier(cl.InstanceID, owned, m, store, bus.Deliver)
	notify.claimed = held.claimedAway
	bus.Forward(notify)

	n := &clusterNode{
		internal:   fiber.New(fiber.Config{BodyLimit: 4 * 1024 * 1024}),
		listener:   ln,
		owned:      owned,
		metrics:    m,
		notify:     notify,
		held:       held,
		instanceID: cl.InstanceID,
	}
	n.record = clusteraccount.New(owned, clients.Trusted, n.fenced.Load)
	_, n.routes = internalapi.New(internalapi.Params{Router: n.internal, Auth: auth, InstanceID: cl.InstanceID, OnRefuse: m.refused, Release: releaseAccount(held, owned, notify.forget, m), Fenced: n.fenced.Load})
	return n, nil
}

// joinMembers puts this instance in the cluster's live list, kept in db,
// fenced until a list in force names it, and serves the list to the
// cluster proxy. upstreamAddr is where the proxy sends its public traffic.
func (n *clusterNode) joinMembers(ctx context.Context, db memberDB, upstreamAddr, internalAddr string, t membersTimings) error {
	self := entity.ClusterMember{ID: n.instanceID, UpstreamAddr: upstreamAddr, InternalAddr: internalAddr}
	ms, err := newMembership(ctx, db, self, t, n.metrics, n.fence, n.unfence)
	if err != nil {
		return err
	}
	n.members = ms
	internalapi.Members(n.routes, ms.members)
	return nil
}

// fence empties the owned set and keeps it empty, forgets the dropped
// accounts' notices as a release does, so one recorded again fences its
// notices anew, and lets go, in the
// background, of everything this instance holds for any account. Membership
// calls it again on every tick while fenced, so state a request already in
// flight made after a sweep goes with the next one: fenced, every account's
// state here is a stray.
func (n *clusterNode) fence() {
	n.fenced.Store(true)
	for _, account := range n.owned.Fence() {
		n.notify.forget(account)
	}
	if n.sweeping.CompareAndSwap(false, true) {
		go func() {
			defer n.sweeping.Store(false)
			n.releaseHeld()
		}()
	}
}

// unfence lets the owned set record accounts again.
func (n *clusterNode) unfence() {
	n.owned.Unfence()
	n.fenced.Store(false)
}

// releaseHeld ends every native ACP link and MCP workspace server here.
func (n *clusterNode) releaseHeld() {
	accounts := n.held.acp.Accounts()
	for _, userID := range n.held.mcp.Accounts() {
		if !slices.Contains(accounts, userID) {
			accounts = append(accounts, userID)
		}
	}
	for _, userID := range accounts {
		links := n.held.acp.CloseAccount(userID, "this instance left the cluster")
		servers := n.held.mcp.RemoveAccount(userID)
		zlog.Info().Str("user_id", userID).Int("acp_links", links).Int("mcp_servers", servers).Msg("[cluster] fenced: let go of an account")
	}
}

// drain marks this instance draining in the live list, so the next list
// leaves it out. Nothing without membership.
func (n *clusterNode) drain(ctx context.Context) {
	if n.members != nil {
		n.members.drain(ctx)
	}
}

// newClusterConnections counts the agent streams on every instance from
// the counts each writes to the database, and writes this instance's,
// local's, once the node serves. Each write, prune, read and delete is counted by
// result in m.
func newClusterConnections(cl ClusterConfig, store clusterconnections.Store, local func() map[string]int, m *clusterMetrics) *clusterconnections.Counts {
	return clusterconnections.New(clusterconnections.Params{
		InstanceID: cl.InstanceID,
		Store:      store,
		Local:      local,
		Observe:    m.streamCount,
		Every:      streamCountEvery,
	})
}

// streamCountEvery is how often an instance writes its count; a var so a
// test need not wait.
var streamCountEvery = clusterconnections.WriteEvery

// migrateClusterSchema creates the tables only cluster mode uses, under the
// migration lock like every other: off, the schema has none of them.
func migrateClusterSchema(conn *gorm.DB) error {
	if err := conn.AutoMigrate(&model.ClusterStreamCount{}); err != nil {
		return err
	}
	return leaserepo.Migrate(conn)
}

// leaseHostname is os.Hostname; a var so a test can fail it.
var leaseHostname = os.Hostname

// leaseClusterNode holds this instance's node number in db, configured when
// set, else leased, and starts renewing it. checkCluster demands Postgres,
// so only a database handed to New, in tests, can be another, and that runs
// without a lease, on the configured or derived node: nil.
func leaseClusterNode(ctx context.Context, db dbconn.DBConn, cl ClusterConfig, configured uint16) (nodelease.Controller, error) {
	conn := db.Conn(ctx)
	if conn.Name() != "postgres" {
		zlog.Warn().Msg("[cluster] the database is not Postgres: this instance leases no node number")
		return nil, nil
	}
	repo, err := leaserepo.Open(conn)
	if err != nil {
		return nil, err
	}
	holder, err := nodelease.Holder(cl.InstanceID, leaseHostname)
	if err != nil {
		return nil, err
	}
	l := nodelease.New(nodelease.Params{Repository: repo, Holder: holder})
	if _, err := l.Claim(ctx, configured); err != nil {
		return nil, err
	}
	l.Start()
	return l, nil
}

// homeSlack runs each Slack request on its account's owner only, which
// holds the account's workspace servers and caps. Slack's requests carry no
// AgentRQ credential, so the cluster proxy first asks an instance, on the
// internal route served here, which account a request acts for, then sends
// it to that account's owner stamped with it. It returns the public Slack
// routes' wrap, which runs a request only on the stamped account's owner.
func (n *clusterNode) homeSlack(slack slacksvc.Service, repo base.Repository) func(string, http.Handler) http.Handler {
	accounts := slackctrl.Accounts{Repository: repo}
	internalapi.Slack(internalapi.SlackParams{
		Routes:     n.routes,
		Lookup:     handlerslack.Lookup{SlackSvc: slack, Accounts: accounts},
		Unreadable: handlerslack.ErrUnreadable,
		Observe:    n.metrics.slackStep(slackLookup),
	})
	return handlerslack.Owner(handlerslack.OwnerParams{SlackSvc: slack, Accounts: accounts, Stamped: clusteraccount.Stamped, Observe: n.metrics.slackStep(slackOwner)})
}

// releaseAccount lets go of an account that moved to another instance: its
// native ACP links end as at shutdown, so no task is left blocked or told the
// connection was lost; its MCP workspace servers stop, so none polls or offers
// tasks here; and it leaves the owned set, so the events made for it here go to the
// new owner, and forget, so joining it again fences it again.
func releaseAccount(held clusterHeld, owned ownedaccounts.Controller, forget func(account int64), m *clusterMetrics) internalapi.ReleaseFunc {
	return func(_ context.Context, account int64) (int, int) {
		links, servers := held.letGo(account)
		owned.Release(account)
		forget(account)
		m.released(links, servers)
		zlog.Info().Int64("account", account).Int("acp_links", links).Int("mcp_servers", servers).Msg("[cluster] released an account")
		return links, servers
	}
}

// letGo ends the native ACP links of an account that moved to another
// instance, as at shutdown, and stops its MCP workspace servers, and returns
// how many of each it ended.
func (h clusterHeld) letGo(account int64) (links, servers int) {
	userID := monoflake.ID(account).String()
	return h.acp.CloseAccount(userID, "the account moved to another instance"), h.mcp.RemoveAccount(userID)
}

// claimedAway lets go of an account another instance claimed, as a release
// does, once the notifier dropped it from the owned set and forgot it.
func (h clusterHeld) claimedAway(account int64) {
	links, servers := h.letGo(account)
	zlog.Info().Int64("account", account).Int("acp_links", links).Int("mcp_servers", servers).Msg("[cluster] let go of an account another instance claimed")
}

// serve answers on the internal listener, and sends and receives events,
// until shutdown.
func (n *clusterNode) serve() {
	if n.counts != nil {
		n.counts.Start()
	}
	if n.members != nil {
		n.members.start()
	}
	n.notify.start()
	go n.listen()
}

func (n *clusterNode) listen() {
	if err := n.internal.Listener(n.listener, fiber.ListenConfig{DisableStartupMessage: true}); err != nil {
		zlog.Error().Err(err).Msg("[cluster] the internal listener stopped")
	}
}

// shutdown stops the internal listener, letting calls in flight finish
// within ctx. The listener is closed as well: a Serve that had not started
// yet would otherwise miss the shutdown and keep it open.
func (n *clusterNode) shutdown(ctx context.Context) error {
	err := n.internal.ShutdownWithContext(ctx)
	_ = n.listener.Close()
	if n.members != nil {
		n.members.stop()
	}
	n.notify.stop()
	if n.counts != nil {
		// After the listener: the row goes once this instance serves no
		// more.
		n.counts.Stop(ctx)
	}
	return err
}

// clusterMetrics counts what cluster mode does; with no registerer, nothing.
// New builds it only in cluster mode, so a nil one also means cluster mode
// is off, for the pieces built before the node (requireDaemonAccount,
// hookLabelReads).
type clusterMetrics struct {
	refusals       *prometheus.CounterVec
	streamCounts   *prometheus.CounterVec
	slack          *prometheus.CounterVec
	releases       prometheus.Counter
	claims         prometheus.Counter
	releasedHeld   *prometheus.CounterVec
	gitSyncJoins   *prometheus.CounterVec
	labelReads     *prometheus.CounterVec
	daemonRefusals prometheus.Counter
	notices        *prometheus.CounterVec
	swepts         prometheus.Counter
	connects       *prometheus.CounterVec
	listener       prometheus.Gauge
	heartbeats     *prometheus.CounterVec
	lockHolder     prometheus.Gauge
	publishes      prometheus.Counter
	fences         *prometheus.CounterVec
	fencedGauge    prometheus.Gauge
	registerer     prometheus.Registerer
}

// newClusterMetrics registers cluster mode's metrics on registerer, nil
// when prometheus is off.
func newClusterMetrics(registerer prometheus.Registerer) *clusterMetrics {
	m := &clusterMetrics{registerer: registerer}
	if registerer == nil {
		return m
	}
	m.refusals = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "agentrq_cluster_internal_refusals_total",
		Help: "Internal calls refused, by reason: protocol, missing, time, skew, signature.",
	}, []string{"reason"})
	m.streamCounts = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "agentrq_cluster_stream_counts_total",
		Help: "Agent stream counts in the shared database, by op and result: write, this instance's every 15 s; prune, after each write, of counts not written for 10 min; read, every instance's for admin stats; delete, this instance's at shutdown; each ok or error.",
	}, []string{"op", "result"})
	for _, op := range []string{clusterconnections.OpWrite, clusterconnections.OpPrune, clusterconnections.OpRead, clusterconnections.OpDelete} {
		for _, result := range []string{clusterconnections.ResultOK, clusterconnections.ResultError} {
			m.streamCounts.WithLabelValues(op, result)
		}
	}
	m.slack = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "agentrq_cluster_slack_requests_total",
		Help: "Slack requests, by path, step and result. Step lookup, the cluster proxy asking which account a request acts for: account, none, unsigned, invalid, error. Step owner, a request on the public Slack routes: handled (its account the stamped one), none (it acts for no account), mismatch and unstamped (refused with 503, nothing run), unsigned, invalid, error.",
	}, []string{"path", "step", "result"})
	m.releases = prometheus.NewCounter(prometheus.CounterOpts{
		Name: "agentrq_cluster_releases_total",
		Help: "Accounts the cluster proxy released from this instance, those that held nothing included.",
	})
	m.claims = prometheus.NewCounter(prometheus.CounterOpts{
		Name: "agentrq_cluster_accounts_claimed_away_total",
		Help: "Accounts this instance let go of because another instance started serving them before the cluster proxy released them here. The proxy releases first, so this stays at zero; a rising count means a release was skipped.",
	})
	m.releasedHeld = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "agentrq_cluster_released_total",
		Help: "What releasing accounts ended here, by kind: acp_link, mcp_server.",
	}, []string{"kind"})
	m.gitSyncJoins = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "agentrq_cluster_git_sync_joins_total",
		Help: "Accounts joining the owned set, checked for a failed git sync push, by result: queued, clean, error.",
	}, []string{"result"})
	m.labelReads = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "agentrq_cluster_hook_label_reads_total",
		Help: "Hook labels this instance had not kept, read from the database, by result: known, missing, error.",
	}, []string{"result"})
	m.daemonRefusals = prometheus.NewCounter(prometheus.CounterOpts{
		Name: "agentrq_cluster_daemon_refusals_total",
		Help: "agentrqd connects refused for naming no account (no X-AgentRQ-User-Id).",
	})
	m.notices = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "agentrq_cluster_notify_total",
		Help: "Notifications of events for accounts owned elsewhere, by kind (event, crud; fence, an instance's own after joining an account) and result: published; applied here, the account's owner (a fence: came back); ignored_not_owner; dropped_self, made here; dropped_fenced, owned here but maybe applied by its previous owner; dropped_duplicate, an id already applied; dropped_overflow, the queue full; dropped_failed, a statement failed or a notification could not be read; oversize, sent through the notice table.",
	}, []string{"kind", "result"})
	for _, kind := range []string{entity.ClusterNoticeEvent, entity.ClusterNoticeCRUD} {
		for _, result := range []string{notifyPublished, notifyApplied, notifyIgnoredNotOwner, notifyDroppedSelf, notifyDroppedFenced, notifyDroppedDuplicate, notifyDroppedOverflow, notifyDroppedFailed, notifyOversize} {
			m.notices.WithLabelValues(kind, result)
		}
	}
	for _, result := range []string{notifyPublished, notifyApplied, notifyDroppedOverflow, notifyDroppedFailed} {
		m.notices.WithLabelValues(entity.ClusterNoticeFence, result)
	}
	m.heartbeats = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "agentrq_cluster_heartbeats_total",
		Help: "This instance's heartbeats in the database, by result: ok, failed.",
	}, []string{"result"})
	for _, result := range []string{"ok", "failed"} {
		m.heartbeats.WithLabelValues(result)
	}
	m.lockHolder = prometheus.NewGauge(prometheus.GaugeOpts{
		Name: "agentrq_cluster_members_lock_held",
		Help: "1 while this instance holds the members lock and publishes the live list of instances, else 0.",
	})
	m.publishes = prometheus.NewCounter(prometheus.CounterOpts{
		Name: "agentrq_cluster_member_lists_published_total",
		Help: "Live lists of instances this instance published, holding the members lock.",
	})
	m.fences = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "agentrq_cluster_fences_total",
		Help: "Times this instance fenced itself, dropping every account it owned, by reason: not_listed, out of the list in force; heartbeat, its heartbeats failing.",
	}, []string{"reason"})
	for _, reason := range []string{fenceNotListed, fenceHeartbeat} {
		m.fences.WithLabelValues(reason)
	}
	m.fencedGauge = prometheus.NewGauge(prometheus.GaugeOpts{
		Name: "agentrq_cluster_fenced",
		Help: "1 while this instance is fenced and serves no account, else 0.",
	})
	m.swepts = prometheus.NewCounter(prometheus.CounterOpts{
		Name: "agentrq_cluster_notify_swept_total",
		Help: "Large notifications' bodies deleted unread after their time.",
	})
	m.connects = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "agentrq_cluster_notify_listener_connects_total",
		Help: "Connections the notification listener made, by result: ok, listening; error. Notifications sent between a lost connection and the next are never applied.",
	}, []string{"result"})
	m.listener = prometheus.NewGauge(prometheus.GaugeOpts{
		Name: "agentrq_cluster_notify_listening",
		Help: "1 while the notification listener is connected and listening, else 0.",
	})
	registerer.MustRegister(m.refusals, m.streamCounts, m.slack, m.releases, m.claims, m.releasedHeld, m.gitSyncJoins, m.labelReads, m.daemonRefusals, m.notices, m.swepts, m.connects, m.listener,
		m.heartbeats, m.lockHolder, m.publishes, m.fences, m.fencedGauge)
	return m
}

// nodeLease exports the lease's node number and its failed renewals; with
// no lease, or no registerer, nothing.
func (m *clusterMetrics) nodeLease(l nodelease.Controller) {
	if l == nil || m.registerer == nil {
		return
	}
	m.registerer.MustRegister(
		prometheus.NewGaugeFunc(prometheus.GaugeOpts{
			Name: "agentrq_cluster_node",
			Help: "The idgen node number this instance holds in the database, leased or configured.",
		}, func() float64 { return float64(l.Lease().Node) }),
		prometheus.NewCounterFunc(prometheus.CounterOpts{
			Name: "agentrq_cluster_node_lease_renewals_failed_total",
			Help: "Renewals of this instance's node lease that failed. They are retried every 3 s; failing for 25 s, or finding the number held by another instance, the instance exits.",
		}, func() float64 { return float64(l.Failures()) }),
	)
}

func (m *clusterMetrics) notice(kind, result string) {
	if m.notices != nil {
		m.notices.WithLabelValues(kind, result).Inc()
	}
}

func (m *clusterMetrics) heartbeat(ok bool) {
	if m.heartbeats == nil {
		return
	}
	result := "ok"
	if !ok {
		result = "failed"
	}
	m.heartbeats.WithLabelValues(result).Inc()
}

func (m *clusterMetrics) lockHeld(held bool) {
	if m.lockHolder != nil {
		m.lockHolder.Set(gaugeBool(held))
	}
}

func (m *clusterMetrics) published() {
	if m.publishes != nil {
		m.publishes.Inc()
	}
}

// fence counts a fence, and fencedNow says whether the instance is fenced.
func (m *clusterMetrics) fence(reason string) {
	if m.fences != nil {
		m.fences.WithLabelValues(reason).Inc()
	}
	m.fencedNow(true)
}

func (m *clusterMetrics) fencedNow(fenced bool) {
	if m.fencedGauge != nil {
		m.fencedGauge.Set(gaugeBool(fenced))
	}
}

func gaugeBool(b bool) float64 {
	if b {
		return 1
	}
	return 0
}

func (m *clusterMetrics) swept(rows int64) {
	if m.swepts != nil {
		m.swepts.Add(float64(rows))
	}
}

func (m *clusterMetrics) listenerConnect(ok bool) {
	if m.connects != nil {
		result := "error"
		if ok {
			result = "ok"
		}
		m.connects.WithLabelValues(result).Inc()
	}
}

func (m *clusterMetrics) listening(on bool) {
	if m.listener != nil {
		v := 0.0
		if on {
			v = 1
		}
		m.listener.Set(v)
	}
}

// gitSyncOnJoin is the owned set's onJoin: it asks retry, in the
// background, whether the account's last git sync push failed and queue it
// again, so that only the account's owner retries it. retry is
// crud's GitSyncJoined.
func (m *clusterMetrics) gitSyncOnJoin(ctx context.Context, retry func(context.Context, int64) (bool, error)) func(int64) {
	return func(account int64) {
		go func() {
			queued, err := retry(ctx, account)
			result := "clean"
			switch {
			case err != nil:
				result = "error"
				zlog.Warn().Err(err).Int64("user", account).Msg("[cluster] read an account's failed git sync")
			case queued:
				result = "queued"
			}
			if m.gitSyncJoins != nil {
				m.gitSyncJoins.WithLabelValues(result).Inc()
			}
		}()
	}
}

// hookLabelReads is the hooks controller's OnLabelRead: nil with cluster
// mode off, where a label not kept stays "unknown" and reads nothing.
func (m *clusterMetrics) hookLabelReads() func(result string) {
	if m == nil {
		return nil
	}
	return func(result string) {
		if m.labelReads != nil {
			m.labelReads.WithLabelValues(result).Inc()
		}
	}
}

// requireDaemonAccount refuses an agentrqd connect without
// X-AgentRQ-User-Id with 401, as the cluster proxy does:
// served, the machine would register on an instance its owner's pages may
// never reach. With cluster mode off it is next itself.
func (m *clusterMetrics) requireDaemonAccount(next http.Handler) http.Handler {
	if m == nil {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get(daemonAccountHeader) == "" {
			if m.daemonRefusals != nil {
				m.daemonRefusals.Inc()
			}
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// daemonAccountHeader names the account an agentrqd connect is for.
const daemonAccountHeader = "X-AgentRQ-User-Id"

func (m *clusterMetrics) refused(reason clusterauth.Reason) {
	if m.refusals != nil {
		m.refusals.WithLabelValues(string(reason)).Inc()
	}
}

func (m *clusterMetrics) streamCount(op, result string) {
	if m.streamCounts != nil {
		m.streamCounts.WithLabelValues(op, result).Inc()
	}
}

// The steps a Slack request is counted at: the cluster proxy's lookup of
// its account, and its check on the owner.
const (
	slackLookup = "lookup"
	slackOwner  = "owner"
)

// slackStep counts Slack requests at step, by path and result. A path the
// public routes do not serve is counted as other.
func (m *clusterMetrics) slackStep(step string) func(path, result string) {
	return func(path, result string) {
		if m.slack == nil {
			return
		}
		switch path {
		case handlerslack.PathEvents, handlerslack.PathCommands, handlerslack.PathInteractions:
		default:
			path = "other"
		}
		m.slack.WithLabelValues(path, step, result).Inc()
	}
}

// claimedAway counts an account another instance claimed before the cluster
// proxy released it here.
func (m *clusterMetrics) claimedAway() {
	if m.claims != nil {
		m.claims.Inc()
	}
}

func (m *clusterMetrics) released(links, servers int) {
	if m.releases != nil {
		m.releases.Inc()
		m.releasedHeld.WithLabelValues("acp_link").Add(float64(links))
		m.releasedHeld.WithLabelValues("mcp_server").Add(float64(servers))
	}
}

// ownedSize exports the owned set's size, read at each scrape.
func (m *clusterMetrics) ownedSize(size func() int) {
	if m.registerer == nil {
		return
	}
	m.registerer.MustRegister(prometheus.NewGaugeFunc(prometheus.GaugeOpts{
		Name: "agentrq_cluster_owned_accounts",
		Help: "Accounts the cluster proxy sends to this instance.",
	}, func() float64 { return float64(size()) }))
}
