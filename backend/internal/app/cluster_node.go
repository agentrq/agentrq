// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"context"
	"fmt"
	"net"
	"net/http"

	"github.com/agentrq/agentrq/backend/internal/controller/clusteraccounts"
	"github.com/agentrq/agentrq/backend/internal/controller/clustermembers"
	"github.com/agentrq/agentrq/backend/internal/controller/clusternotify"
	"github.com/agentrq/agentrq/backend/internal/controller/ownedaccounts"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/handler/api/middleware/clientip"
	"github.com/agentrq/agentrq/backend/internal/handler/api/middleware/clusteraccount"
	"github.com/agentrq/agentrq/backend/internal/handler/internalapi"
	membersrepo "github.com/agentrq/agentrq/backend/internal/repository/clustermembers"
	"github.com/agentrq/agentrq/backend/internal/repository/clusternotices"
	"github.com/agentrq/agentrq/backend/internal/repository/dbconn"
	"github.com/agentrq/agentrq/backend/internal/service/clusteraddr"
	"github.com/agentrq/agentrq/backend/internal/service/clusterauth"
	"github.com/agentrq/agentrq/backend/internal/service/clustermetrics"
	"github.com/agentrq/agentrq/backend/internal/service/eventbus"
	"github.com/agentrq/agentrq/backend/internal/service/recovery"
	"github.com/gofiber/fiber/v3"
	fiberrecover "github.com/gofiber/fiber/v3/middleware/recover"
	zlog "github.com/rs/zerolog/log"
)

// clusterNode is what cluster mode adds to an instance: the internal
// listener, the owned accounts, the notifier, membership, and what lets go
// of an account. Nil when cluster mode is off. It only builds, starts and
// stops these: the rules are theirs.
type clusterNode struct {
	internal *fiber.App
	listener net.Listener
	owned    ownedaccounts.Controller
	// record wraps the public router, so it sees every request.
	record func(http.Handler) http.Handler
	// routes is the internal group, behind the signature check.
	routes  fiber.Router
	metrics *clustermetrics.Metrics
	// notify sends the events made here for accounts owned elsewhere to
	// their owner, and applies those sent here for accounts owned here.
	notify clusternotify.Controller
	// members is this instance's part in the live list of instances; nil
	// until joinMembers, and without Postgres.
	members clustermembers.Controller
	// accounts lets go of what this instance holds for an account, and
	// says whether it is fenced.
	accounts   clusteraccounts.Controller
	instanceID string
	// formerAccounts are the accounts that got a new id, which the live
	// list's answer names to the cluster proxy.
	formerAccounts []entity.FormerAccount
	// lapsed reports the node lease lapsed, which silences this instance in
	// the live list; nil without a lease.
	lapsed func() bool
	// databaseAway reports the database lost; set before anything is served.
	databaseAway func() bool
}

// clusterHeld is what an instance holds for an account in its own memory,
// and lets go of when the account moves.
type clusterHeld struct {
	acp clusteraccounts.ACP
	mcp clusteraccounts.MCP
}

// notifyStore is the database instances share: DSN for the listener's own
// connection, DB for the rest.
type notifyStore struct {
	DSN string
	DB  dbconn.DBConn
}

// clusterAddrs is the detector New uses; a var so a test can route it.
var clusterAddrs = clusteraddr.New()

// clusterNotifyTimings are the notifier's; a var so a test need not wait
// them out.
var clusterNotifyTimings = clusternotify.DefaultTimings

// fillClusterAddrs completes cl's port-only addresses with the address
// detected from the route to the Postgres hosts of dsn.
func fillClusterAddrs(ctx context.Context, cl *ClusterConfig, dsn string) error {
	return clusterAddrs.Complete(ctx, dsn,
		clusteraddr.Setting{Name: "cluster.upstreamAddr (AGENTRQ_CLUSTER_UPSTREAM_ADDR)", Addr: &cl.UpstreamAddr},
		clusteraddr.Setting{Name: "cluster.internalAddr (AGENTRQ_CLUSTER_INTERNAL_ADDR)", Addr: &cl.InternalAddr})
}

// newClusterNode binds the internal address, so a taken port stops startup,
// and builds the rest, counting on m: from then on bus hands the notifier,
// on store, what it has no subscriber for, and delivers what another
// instance sent here. held is what release lets go of; onJoin runs when an
// account joins the owned set.
func newClusterNode(cl ClusterConfig, clients *clientip.Resolver, held clusterHeld, m *clustermetrics.Metrics, onJoin func(account int64), bus *eventbus.Bus, store notifyStore) (*clusterNode, error) {
	if clusteraddr.PortOnly(cl.InternalAddr) {
		// New fills a port alone in first; bound as is, it is every interface.
		return nil, fmt.Errorf("cluster: cluster.internalAddr (AGENTRQ_CLUSTER_INTERNAL_ADDR) %q %w", cl.InternalAddr, ErrClusterInternalNoHost)
	}
	ln, err := net.Listen("tcp", cl.InternalAddr)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrClusterListen, err)
	}
	auth := clusterauth.New(clusterauth.Params{Secret: cl.Secret, Previous: cl.SecretPrevious, From: cl.InstanceID})
	// Set before any account can join: only a proxied request records one.
	var notify clusternotify.Controller
	owned := ownedaccounts.New(func(account int64) {
		notify.Join(account)
		if onJoin != nil {
			onJoin(account)
		}
	})
	m.OwnedSize(owned.Len)

	accounts := clusteraccounts.New(clusteraccounts.Params{ACP: held.acp, MCP: held.mcp, Owned: owned, Forget: func(account int64) { notify.Forget(account) }, Metrics: m})
	notify = clusternotify.New(clusternotify.Params{
		Origin:     cl.InstanceID,
		Owned:      owned,
		Metrics:    m,
		Repository: clusternotices.New(store.DB),
		DSN:        store.DSN,
		Deliver:    bus.Deliver,
		Claimed:    accounts.ClaimedAway,
		Timings:    clusterNotifyTimings,
	})
	bus.Forward(notify)

	n := &clusterNode{
		internal:     fiber.New(fiber.Config{BodyLimit: 4 * 1024 * 1024}),
		listener:     ln,
		owned:        owned,
		metrics:      m,
		notify:       notify,
		accounts:     accounts,
		instanceID:   cl.InstanceID,
		databaseAway: func() bool { return false },
	}
	// fasthttp recovers nothing, unlike the public listener's net/http.
	n.internal.Use(fiberrecover.New(fiberrecover.Config{EnableStackTrace: true, StackTraceHandler: func(_ fiber.Ctx, v any) {
		recovery.Report("cluster: an internal request", v)
	}}))
	n.record = clusteraccount.New(owned, clients.Trusted, accounts.Fenced, func() bool { return n.databaseAway() })
	_, n.routes = internalapi.New(internalapi.Params{Router: n.internal, Auth: auth, InstanceID: cl.InstanceID, OnRefuse: refusedBy(m), Release: accounts.Release, Fenced: accounts.Fenced})
	return n, nil
}

// refusedBy counts a refused internal call on m, by its reason.
func refusedBy(m *clustermetrics.Metrics) func(clusterauth.Reason) {
	return func(reason clusterauth.Reason) { m.Refused(string(reason)) }
}

// joinMembers puts this instance in the cluster's live list, kept in repo,
// fenced until a list in force names it, and serves the list to the
// cluster proxy. upstreamAddr is where the proxy sends its public traffic.
func (n *clusterNode) joinMembers(ctx context.Context, repo membersrepo.Repository, upstreamAddr, internalAddr string, t clustermembers.Timings) error {
	ms, err := clustermembers.New(ctx, clustermembers.Params{
		Repository: repo,
		Self:       entity.ClusterMember{ID: n.instanceID, UpstreamAddr: upstreamAddr, InternalAddr: internalAddr},
		Timings:    t,
		Metrics:    n.metrics,
		Fencer:     n.accounts,
		Silent:     n.lapsed,
	})
	if err != nil {
		return err
	}
	n.members = ms
	internalapi.Members(n.routes, ms.Members, n.formerAccounts)
	return nil
}

// instances reads the live instances; none before the node joins the
// live list, or without one.
func (n *clusterNode) instances(ctx context.Context) (entity.ClusterInstances, error) {
	if n == nil || n.members == nil {
		return entity.ClusterInstances{}, nil
	}
	return n.members.Instances(ctx)
}

// away reports that this instance has lost the database and does not serve
// its accounts yet.
func (n *clusterNode) away() bool { return n.members != nil && n.members.Away() }

// drain marks this instance draining in the live list, so the next list
// leaves it out. Nothing without membership.
func (n *clusterNode) drain(ctx context.Context) {
	if n.members != nil {
		n.members.Drain(ctx)
		// The fence lets go in the background, and shutdown waits next for the
		// agents of what it let go.
		n.accounts.Swept(ctx)
	}
}

// serve answers on the internal listener, and sends and receives events,
// until shutdown.
func (n *clusterNode) serve() {
	if n.members != nil {
		n.members.Start()
	}
	n.notify.Start()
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
		n.members.Stop()
	}
	n.notify.Stop()
	return err
}
