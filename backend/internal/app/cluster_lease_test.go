// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/agentrq/agentrq/backend/internal/controller/nodelease"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	leaserepo "github.com/agentrq/agentrq/backend/internal/repository/nodelease"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"
	"gorm.io/gorm"
)

// heldNode is a lease that holds node 3, with one failed renewal.
type heldNode struct{ nodelease.Controller }

func (heldNode) Lease() entity.ClusterNodeLease { return entity.ClusterNodeLease{Node: 3} }
func (heldNode) Failures() int64                { return 1 }

// The lease's metrics: the node held, and failed renewals; none without a
// lease or a registry.
func TestNodeLeaseMetrics(t *testing.T) {
	clusterNodeLeaseMetrics(newClusterMetrics(nil), heldNode{})
	reg := prometheus.NewRegistry()
	m := newClusterMetrics(reg)
	clusterNodeLeaseMetrics(m, nil)
	if n, _ := testutil.GatherAndCount(reg, "agentrq_cluster_node"); n != 0 {
		t.Fatalf("%d node gauges with no lease", n)
	}
	clusterNodeLeaseMetrics(m, heldNode{})
	if err := testutil.GatherAndCompare(reg, strings.NewReader(`
# HELP agentrq_cluster_node The idgen node number this instance holds in the database, leased or configured.
# TYPE agentrq_cluster_node gauge
agentrq_cluster_node 3
# HELP agentrq_cluster_node_lease_renewals_failed_total Renewals of this instance's node lease that failed. They are retried every 3 s; failing for 25 s, or finding the number held by another instance, the instance exits.
# TYPE agentrq_cluster_node_lease_renewals_failed_total counter
agentrq_cluster_node_lease_renewals_failed_total 1
`), "agentrq_cluster_node", "agentrq_cluster_node_lease_renewals_failed_total"); err != nil {
		t.Error(err)
	}
}

// A lease needs the Postgres pool.
func TestLeaseClusterNodeWithNoPool(t *testing.T) {
	if l, err := leaseClusterNode(context.Background(), invalidPool{}, ClusterConfig{InstanceID: "a"}, 0); l != nil || !errors.Is(err, leaserepo.ErrNoPool) {
		t.Errorf("lease %+v, %v", l, err)
	}
}

// leaseTableExists reports whether db has the lease table.
func leaseTableExists(t *testing.T, db *gorm.DB) bool {
	t.Helper()
	var exists bool
	if err := db.Raw("SELECT to_regclass('cluster_node_leases') IS NOT NULL").Scan(&exists).Error; err != nil {
		t.Fatal(err)
	}
	return exists
}

// In cluster mode on Postgres, with idgen.node unset, an instance leases a
// number, exports it, and releases it at shutdown.
func TestPGClusterModeLeasesTheNode(t *testing.T) {
	dsn := freshPostgres(t)
	db := openPostgres(t, dsn)
	a, err := New(testConfig(t, clusterOnPostgres(t, dsn, freeAddr(t)), func(cfg *Config) { cfg.Idgen.Node = 0 }))
	if err != nil {
		t.Fatal(err)
	}
	if got := a.lease.Lease(); got != (entity.ClusterNodeLease{Node: 1, Holder: "agentrq-0"}) {
		t.Fatalf("lease = %+v", got)
	}
	if !regexp.MustCompile(`(?m)^agentrq_cluster_node\{[^}]*\} 1$`).MatchString(scrapeMetrics(a)) {
		t.Error("no node gauge in /metrics")
	}
	if err := a.Shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
	var released bool
	if err := db.Raw(`SELECT released_at IS NOT NULL FROM cluster_node_leases WHERE node = 1 AND holder = 'agentrq-0'`).Scan(&released).Error; err != nil || !released {
		t.Errorf("released = %v, %v", released, err)
	}
}

// Two instances configured with one number are caught at start; a start
// that fails after the claim releases the number.
func TestPGClusterModeRegistersAConfiguredNode(t *testing.T) {
	dsn := freshPostgres(t)
	db := openPostgres(t, dsn)
	a := newTestApp(t, clusterOnPostgres(t, dsn, freeAddr(t)))
	if got := a.lease.Lease(); got.Node != 7 || !got.Pinned {
		t.Fatalf("lease = %+v", got)
	}
	_, err := New(testConfig(t, clusterOnPostgres(t, dsn, freeAddr(t)), func(cfg *Config) { cfg.Cluster.InstanceID = "agentrq-1" }))
	if !errors.Is(err, nodelease.ErrHeld) || !strings.Contains(err.Error(), `node 7, held by "agentrq-0"`) {
		t.Fatalf("second start = %v", err)
	}

	taken, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = taken.Close() }()
	_, err = New(testConfig(t, clusterOnPostgres(t, dsn, taken.Addr().String()), func(cfg *Config) {
		cfg.Cluster.InstanceID = "agentrq-2"
		cfg.Idgen.Node = 8
	}))
	if err == nil || !strings.Contains(err.Error(), "cluster.internalAddr") {
		t.Fatalf("start on a taken address = %v", err)
	}
	var released bool
	if err := db.Raw(`SELECT released_at IS NOT NULL FROM cluster_node_leases WHERE node = 8`).Scan(&released).Error; err != nil || !released {
		t.Errorf("released = %v, %v", released, err)
	}
}

// Cluster mode on a database that is not Postgres, in tests, leases
// nothing and runs on the configured node.
func TestClusterModeOnSQLiteLeasesNothing(t *testing.T) {
	a := newTestApp(t, clusterOn(t, freeAddr(t)))
	if a.cluster == nil || a.lease != nil {
		t.Fatalf("cluster %v, lease %+v", a.cluster != nil, a.lease)
	}
}

// A host that cannot be named, with no instance id, leases nothing.
func TestPGLeaseClusterNodeWithNoName(t *testing.T) {
	dsn := freshPostgres(t)
	db := openPostgres(t, dsn)
	leaseHostname = func() (string, error) { return "", errFlaky }
	t.Cleanup(func() { leaseHostname = os.Hostname })
	l, err := leaseClusterNode(context.Background(), gormConn{db}, ClusterConfig{}, 0)
	if l != nil || !errors.Is(err, nodelease.ErrNoHolder) {
		t.Errorf("lease %+v, %v", l, err)
	}
}

// With no instance id set, the lease is held under the host name and the
// instance is named after the leased node; a restart keeps both.
func TestPGClusterModeNamesTheInstanceAfterTheLeasedNode(t *testing.T) {
	t.Setenv("AGENTRQ_INSTANCE_ID", "")
	host, err := os.Hostname()
	if err != nil {
		t.Fatal(err)
	}
	dsn := freshPostgres(t)
	db := openPostgres(t, dsn)
	// The restart comes back at the same addresses, as a host does: the
	// live list refuses an id at other ones.
	addr := freeAddr(t)
	start := func() *App {
		a, err := New(testConfig(t, clusterOnPostgres(t, dsn, addr), func(cfg *Config) {
			cfg.Idgen.Node = 0
			cfg.Cluster.InstanceID = ""
		}))
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	a := start()
	node := a.lease.Lease().Node
	if a.lease.Lease().Holder != host || a.cluster.instanceID != fmt.Sprintf("node-%d", node) {
		t.Errorf("holder %q, instance id %q, node %d", a.lease.Lease().Holder, a.cluster.instanceID, node)
	}
	// Another host takes the next number meanwhile.
	if err := db.Exec(`INSERT INTO cluster_node_leases (node, holder, token, expires_at) VALUES ($1, 'elsewhere', 't', now() + interval '1 hour')`, node+1).Error; err != nil {
		t.Fatal(err)
	}
	if err := a.Shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
	b := start()
	t.Cleanup(func() { _ = b.Shutdown(context.Background()) })
	if b.lease.Lease().Node != node || b.cluster.instanceID != a.cluster.instanceID {
		t.Errorf("restart: node %d, id %q; want %d, %q", b.lease.Lease().Node, b.cluster.instanceID, node, a.cluster.instanceID)
	}
}

// With cluster mode off, a lease table left by an earlier cluster run is
// never read or written: a configured node another holder has live in it
// starts as before, and the row is untouched.
func TestPGClusterModeOffIgnoresALeaseTable(t *testing.T) {
	dsn := freshPostgres(t)
	db := openPostgres(t, dsn)
	if err := leaserepo.Migrate(db); err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`INSERT INTO cluster_node_leases (node, holder, token, expires_at) VALUES (7, 'elsewhere', 't', now() + interval '1 hour')`).Error; err != nil {
		t.Fatal(err)
	}
	row := func() string {
		var s string
		if err := db.Raw(`SELECT string_agg(concat_ws(',', node, holder, token, expires_at, released_at, pinned), ';') FROM cluster_node_leases`).Scan(&s).Error; err != nil {
			t.Fatal(err)
		}
		return s
	}
	before := row()
	a, err := New(testConfig(t, onPostgres(t, dsn, map[string][]byte{}), func(cfg *Config) { cfg.Idgen.Node = 7 }))
	if err != nil {
		t.Fatal(err)
	}
	if a.lease != nil {
		t.Fatal("cluster mode off holds a node lease")
	}
	if err := a.Shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
	if after := row(); after != before {
		t.Errorf("the lease table changed: %q, was %q", after, before)
	}
}
