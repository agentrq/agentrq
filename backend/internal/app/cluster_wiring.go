// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"time"

	"github.com/agentrq/agentrq/backend/internal/controller/clustermembers"
	"github.com/agentrq/agentrq/backend/internal/controller/clusternotify"
	"github.com/agentrq/agentrq/backend/internal/controller/clusterstatus"
	"github.com/agentrq/agentrq/backend/internal/controller/nodelease"
	slackctrl "github.com/agentrq/agentrq/backend/internal/controller/slack"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/handler/api/middleware/clusteraccount"
	"github.com/agentrq/agentrq/backend/internal/handler/api/middleware/daemonaccount"
	"github.com/agentrq/agentrq/backend/internal/handler/internalapi"
	handlerslack "github.com/agentrq/agentrq/backend/internal/handler/slack"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	membersrepo "github.com/agentrq/agentrq/backend/internal/repository/clustermembers"
	"github.com/agentrq/agentrq/backend/internal/repository/dbconn"
	leaserepo "github.com/agentrq/agentrq/backend/internal/repository/nodelease"
	"github.com/agentrq/agentrq/backend/internal/service/clustermetrics"
	slacksvc "github.com/agentrq/agentrq/backend/internal/service/slack"
	"github.com/prometheus/client_golang/prometheus"
	zlog "github.com/rs/zerolog/log"
	"gorm.io/gorm"
)

// newClusterMetrics registers cluster mode's metrics on registerer, nil
// when prometheus is off, each label value the controllers count by created
// at zero. New builds them only in cluster mode, so nil metrics also mean
// cluster mode is off, for the pieces built before the node (the daemon
// guard, hook labels read on a miss).
func newClusterMetrics(registerer prometheus.Registerer) *clustermetrics.Metrics {
	return clustermetrics.New(registerer, clustermetrics.Labels{
		NoticeKinds:   []string{entity.ClusterNoticeEvent, entity.ClusterNoticeCRUD},
		NoticeResults: []string{clusternotify.Published, clusternotify.Applied, clusternotify.IgnoredNotOwner, clusternotify.DroppedSelf, clusternotify.DroppedFenced, clusternotify.DroppedDuplicate, clusternotify.DroppedOverflow, clusternotify.DroppedFailed, clusternotify.Oversize},
		FenceKind:     entity.ClusterNoticeFence,
		FenceResults:  []string{clusternotify.Published, clusternotify.Applied, clusternotify.DroppedOverflow, clusternotify.DroppedFailed},
		FenceReasons:  []string{clustermembers.FenceNotListed, clustermembers.FenceHeartbeat, clustermembers.FenceUnread},
		SlackPaths:    []string{handlerslack.PathEvents, handlerslack.PathCommands, handlerslack.PathInteractions},
	})
}

// clusterNodeLeaseMetrics exports the lease's node number and its failed
// renewals and whether it is lapsed; with no lease, nothing.
func clusterNodeLeaseMetrics(m *clustermetrics.Metrics, l nodelease.Controller) {
	if l == nil {
		return
	}
	m.NodeLease(func() float64 { return float64(l.Lease().Node) }, func() float64 { return float64(l.Failures()) }, func() float64 {
		if l.Lapsed() {
			return 1
		}
		return 0
	})
}

// requireDaemonAccount refuses an agentrqd connect naming no account, in
// cluster mode, counting each on m; with cluster mode off, m is nil, and it
// is next itself.
func requireDaemonAccount(m *clustermetrics.Metrics, next http.Handler) http.Handler {
	if m == nil {
		return next
	}
	return daemonaccount.Require(next, m.DaemonRefused)
}

// migrateClusterSchema creates the tables only cluster mode uses, under the
// migration lock like every other: off, the schema has none of them.
func migrateClusterSchema(conn *gorm.DB) error {
	return leaserepo.Migrate(conn)
}

// leaseHostname is os.Hostname; a var so a test can fail it.
var leaseHostname = os.Hostname

// leaseTimings are the node lease's periods; tests shorten them.
var leaseTimings = nodelease.DefaultTimings

// leaseClusterNode holds this instance's node number in db, configured when
// set, else leased, and starts renewing it; guarded is the server's database,
// refused while the lease is lapsed. checkCluster demands Postgres,
// so only a database handed to New, in tests, can be another, and that runs
// without a lease, on the configured or derived node: nil.
func leaseClusterNode(ctx context.Context, db, guarded dbconn.DBConn, cl ClusterConfig, configured uint16) (nodelease.Controller, error) {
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
	l := nodelease.New(nodelease.Params{Timings: leaseTimings, Repository: repo, Holder: holder})
	if _, err := l.Claim(ctx, configured); err != nil {
		return nil, err
	}
	// Lapsed, the instance leaves the database alone, but for the lease's own
	// statements, on db, and the readiness ping: both use the pool itself.
	if err := dbconn.Refuse(guarded.Conn(ctx), l.Lapsed); err != nil {
		l.Release(ctx)
		return nil, fmt.Errorf("%w: %w", ErrClusterGuard, err)
	}
	l.Start()
	return l, nil
}

// openClusterPools opens the pools cluster mode's liveness has beside db:
// one for the heartbeat, and one for the rest of it.
func openClusterPools(db dbconn.DBConn) (rest, beats dbconn.DBConn, err error) {
	if rest, err = asideOf(db, clusterConns); err != nil {
		return nil, nil, err
	}
	if beats, err = asideOf(db, clusterBeatConns); err != nil {
		rest.Close(context.Background())
		return nil, nil, err
	}
	return rest, beats, nil
}

// joinClusterMembers puts the node in the live list kept in db. checkCluster
// demands Postgres, so only a database handed to New, in tests, can be
// another, and that runs without a live list.
func joinClusterMembers(ctx context.Context, n *clusterNode, db, beats dbconn.DBConn, cl ClusterConfig) error {
	conn := db.Conn(ctx)
	if conn.Dialector.Name() != "postgres" {
		zlog.Warn().Msg("[cluster] the database is not Postgres: this instance keeps no live list and never fences")
		return nil
	}
	sqlDB, err := conn.DB()
	if err != nil {
		return fmt.Errorf("%w: %w", ErrClusterMembershipPool, err)
	}
	beatDB, err := beats.Conn(ctx).DB()
	if err != nil {
		return fmt.Errorf("%w: %w", ErrClusterMembershipPool, err)
	}
	return n.joinMembers(ctx, membersrepo.NewWithBeats(sqlDB, beatDB), cl.UpstreamAddr, cl.InternalAddr, clustermembers.DefaultTimings)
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
		Observe:    n.metrics.SlackStep(clustermetrics.SlackLookup),
	})
	return handlerslack.Owner(handlerslack.OwnerParams{SlackSvc: slack, Accounts: accounts, Stamped: clusteraccount.Stamped, Observe: n.metrics.SlackStep(clustermetrics.SlackOwner)})
}

// newClusterStatus is the admin's read-only view of cluster mode on this
// instance, started at startedAt. Of the secrets, only whether each is set
// goes in.
func newClusterStatus(cfg Config, lease nodelease.Controller, startedAt time.Time, instances clusterstatus.Instances) clusterstatus.Controller {
	cl := cfg.Cluster
	return clusterstatus.New(clusterstatus.Params{
		Self:              entity.ClusterSelf{InstanceID: cl.InstanceID, UpstreamAddr: cl.UpstreamAddr, InternalAddr: cl.InternalAddr, StartedAt: startedAt},
		Instances:         instances,
		SecretSet:         cl.Secret != "",
		SecretPreviousSet: cl.SecretPrevious != "",
		TrustedProxies:    cfg.Network.TrustedProxies,
		Stores:            clusterStores(cfg.ConfigSvc),
		Lease:             lease,
	})
}
