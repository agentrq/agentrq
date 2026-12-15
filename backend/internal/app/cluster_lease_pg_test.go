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
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/internal/service/idgen"
	"gorm.io/gorm"
)

// fastLease are the lease's periods shortened for tests. The quarantine
// stays long: the tests age rows by the database's clock instead.
var fastLease = leaseTimings{TTL: 2 * time.Second, Renew: 50 * time.Millisecond, Margin: 500 * time.Millisecond, Quarantine: 10 * time.Minute}

// leasePool is a pool on a fresh database with the lease table.
func leasePool(t *testing.T) *flakyDB {
	t.Helper()
	pool := membersPool(t, freshPostgres(t))
	if _, err := pool.Exec(sqlLeaseTable); err != nil {
		t.Fatal(err)
	}
	return pool
}

// pgLease is holder's lease on pool, not claimed yet, released when the
// test ends.
func pgLease(t *testing.T, pool memberDB, holder string, tm leaseTimings) (*nodeLease, *exitRecorder) {
	t.Helper()
	rec := &exitRecorder{}
	l := newNodeLease(pool, holder, tm, systemLeaseClock(), rec.exit)
	t.Cleanup(func() {
		if l.node != 0 {
			l.release(context.Background())
		}
	})
	return l, rec
}

// claimNode claims for holder and returns its number.
func claimNode(t *testing.T, pool memberDB, holder string, configured uint16, tm leaseTimings) (*nodeLease, uint16) {
	t.Helper()
	l, _ := pgLease(t, pool, holder, tm)
	if err := l.claim(context.Background(), configured); err != nil {
		t.Fatalf("%s: claim: %v", holder, err)
	}
	return l, l.node
}

type leaseRowState struct {
	holder, token          string
	live, released, pinned bool
}

func readLeaseRow(t *testing.T, pool *flakyDB, node int) leaseRowState {
	t.Helper()
	var r leaseRowState
	if err := pool.DB.QueryRow(`SELECT holder, token, released_at IS NULL AND expires_at > now(), released_at IS NOT NULL, pinned
FROM cluster_node_leases WHERE node = $1`, node).Scan(&r.holder, &r.token, &r.live, &r.released, &r.pinned); err != nil {
		t.Fatalf("row %d: %v", node, err)
	}
	return r
}

func leaseExecSQL(t *testing.T, pool *flakyDB, q string, args ...any) {
	t.Helper()
	if _, err := pool.Exec(q, args...); err != nil {
		t.Fatalf("%s: %v", q, err)
	}
}

// holdAllNodes fills every number with a live lease of another holder.
func holdAllNodes(t *testing.T, pool *flakyDB) {
	t.Helper()
	leaseExecSQL(t, pool, `INSERT INTO cluster_node_leases (node, holder, token, expires_at)
SELECT n, 'other-' || n, 'token-' || n, now() + interval '1 hour' FROM generate_series(1, 1023) AS n`)
}

// A claim takes the lowest number never held; a renewal moves expires_at
// by the database's clock; a release marks the row released and lapsed.
func TestPGLeaseClaimRenewRelease(t *testing.T) {
	pool := leasePool(t)
	a, node := claimNode(t, pool, "host-a", 0, fastLease)
	if node != 1 {
		t.Fatalf("first claim = %d, want 1", node)
	}
	if r := readLeaseRow(t, pool, 1); r.holder != "host-a" || r.token != a.token || !r.live || r.released || r.pinned {
		t.Fatalf("row = %+v", r)
	}
	if _, node := claimNode(t, pool, "host-b", 0, fastLease); node != 2 {
		t.Errorf("second claim = %d, want 2", node)
	}

	var before, after time.Time
	_ = pool.DB.QueryRow(`SELECT expires_at FROM cluster_node_leases WHERE node = 1`).Scan(&before)
	time.Sleep(20 * time.Millisecond)
	if !a.renew(context.Background()) {
		t.Fatal("a renewal stopped the lease")
	}
	_ = pool.DB.QueryRow(`SELECT expires_at FROM cluster_node_leases WHERE node = 1`).Scan(&after)
	if !after.After(before) {
		t.Errorf("expires_at %s did not move from %s", after, before)
	}
	if !a.valid() {
		t.Error("not valid after a renewal")
	}

	a.release(context.Background())
	if r := readLeaseRow(t, pool, 1); r.live || !r.released {
		t.Errorf("released row = %+v", r)
	}
	if !refuses(a) {
		t.Error("minted after release")
	}
}

// Another holder reuses a number only once it lapsed longer than the
// quarantine ago, by the database's clock; released or not. Numbers never
// held go first, then the one lapsed longest.
func TestPGLeaseQuarantine(t *testing.T) {
	pool := leasePool(t)
	holdAllNodes(t, pool)
	leaseExecSQL(t, pool, `UPDATE cluster_node_leases SET expires_at = now() - interval '1 minute' WHERE node = 5`)
	leaseExecSQL(t, pool, `UPDATE cluster_node_leases SET expires_at = now() - interval '9 minutes', released_at = now() - interval '9 minutes' WHERE node = 6`)
	leaseExecSQL(t, pool, `UPDATE cluster_node_leases SET expires_at = now() - interval '11 minutes' WHERE node = 7`)
	leaseExecSQL(t, pool, `UPDATE cluster_node_leases SET expires_at = now() - interval '20 minutes', released_at = now() - interval '20 minutes' WHERE node = 8`)
	if _, node := claimNode(t, pool, "host-c", 0, fastLease); node != 8 {
		t.Errorf("claim = %d, want 8, lapsed longest", node)
	}
	if _, node := claimNode(t, pool, "host-d", 0, fastLease); node != 7 {
		t.Errorf("claim = %d, want 7", node)
	}
	l, _ := pgLease(t, pool, "host-e", fastLease)
	if err := l.claim(context.Background(), 0); err == nil || !strings.Contains(err.Error(), "no node number is free") {
		t.Errorf("5 and 6 are in quarantine, yet: %v", err)
	}
	// Their own holders get them back at once.
	if _, node := claimNode(t, pool, "other-6", 0, fastLease); node != 6 {
		t.Errorf("released, back to its holder: %d", node)
	}
	if _, node := claimNode(t, pool, "other-5", 0, fastLease); node != 5 {
		t.Errorf("lapsed, back to its holder: %d", node)
	}
}

// A host restarting cleanly gets its number back at once, though lower
// numbers were never held.
func TestPGLeaseStickiness(t *testing.T) {
	pool := leasePool(t)
	claimNode(t, pool, "host-a", 0, fastLease)
	b, _ := claimNode(t, pool, "host-b", 0, fastLease)
	claimNode(t, pool, "host-c", 0, fastLease)
	b.release(context.Background())
	start := time.Now()
	b2, node := claimNode(t, pool, "host-b", 0, fastLease)
	if node != 2 || time.Since(start) > time.Second {
		t.Errorf("restart got %d after %s, want 2 at once", node, time.Since(start))
	}
	if r := readLeaseRow(t, pool, 2); r.token != b2.token || r.released {
		t.Errorf("row = %+v", r)
	}
}

// After a kill -9 the restart finds its number live under the old token,
// and waits for it to lapse rather than take another.
func TestPGLeaseRestartWithinTheTTLWaitsForItsNumber(t *testing.T) {
	pool := leasePool(t)
	dead, _ := pgLease(t, pool, "host-a", fastLease)
	if err := dead.claim(context.Background(), 0); err != nil {
		t.Fatal(err)
	}
	dead.node = 0 // killed: never renews, never releases
	start := time.Now()
	l, node := claimNode(t, pool, "host-a", 0, fastLease)
	if node != 1 {
		t.Fatalf("restart got %d, want 1", node)
	}
	if waited := time.Since(start); waited < time.Second {
		t.Errorf("took it after %s, before the old lease lapsed", waited)
	}
	if r := readLeaseRow(t, pool, 1); r.token != l.token {
		t.Error("the row keeps the dead token")
	}
}

// Two instances on one host share its name: the second waits TTL plus the
// margin for the first's number, sees it still renewed, and takes a fresh
// one. The first keeps its own.
func TestPGLeaseALiveSiblingOnTheSameHostKeepsItsNumber(t *testing.T) {
	pool := leasePool(t)
	first, _ := claimNode(t, pool, "host-a", 0, fastLease)
	first.start()
	start := time.Now()
	_, node := claimNode(t, pool, "host-a", 0, fastLease)
	if node != 2 {
		t.Fatalf("sibling got %d, want 2", node)
	}
	if waited := time.Since(start); waited < fastLease.TTL+fastLease.Margin {
		t.Errorf("gave up after %s", waited)
	}
	if r := readLeaseRow(t, pool, 1); r.token != first.token || !r.live {
		t.Errorf("the first's row = %+v", r)
	}
}

// A configured number is registered pinned; a second instance configured
// with it is refused while it is live, and in its quarantine; leasing
// never picks it, even once it lapsed.
func TestPGLeaseConfiguredNumbers(t *testing.T) {
	pool := leasePool(t)
	x, node := claimNode(t, pool, "host-x", 5, fastLease)
	if r := readLeaseRow(t, pool, 5); node != 5 || !r.pinned || r.holder != "host-x" {
		t.Fatalf("configured claim = %d, %+v", node, r)
	}
	y, _ := pgLease(t, pool, "host-y", fastLease)
	if err := y.claim(context.Background(), 5); err == nil || !strings.Contains(err.Error(), `idgen.node (MONOFLAKE_NODE) 5 is held by the live instance "host-x"`) {
		t.Errorf("a live collision: %v", err)
	}
	x.release(context.Background())
	if err := y.claim(context.Background(), 5); err == nil || !strings.Contains(err.Error(), `was held by "host-x" until recently, and is free for another instance from`) {
		t.Errorf("a quarantined collision: %v", err)
	}
	// Its own host gets it back at once.
	if _, node := claimNode(t, pool, "host-x", 5, fastLease); node != 5 {
		t.Errorf("restart = %d", node)
	}

	// Leasing skips it, however long ago it lapsed.
	leaseExecSQL(t, pool, `UPDATE cluster_node_leases SET expires_at = now() - interval '1 day', released_at = now() - interval '1 day'`)
	leaseExecSQL(t, pool, `INSERT INTO cluster_node_leases (node, holder, token, expires_at)
SELECT n, 'other-' || n, 'token-' || n, now() + interval '1 hour' FROM generate_series(1, 1023) AS n WHERE n <> 5`)
	z, _ := pgLease(t, pool, "host-z", fastLease)
	if err := z.claim(context.Background(), 0); err == nil || !strings.Contains(err.Error(), "no node number is free") {
		t.Errorf("leasing took a pinned number: %v", err)
	}
	// Another host may set it once its quarantine is over.
	if _, node := claimNode(t, pool, "host-y", 5, fastLease); node != 5 {
		t.Errorf("after the quarantine = %d", node)
	}
	// A leased number another instance holds is refused as well.
	if err := z.claim(context.Background(), 9); err == nil || !strings.Contains(err.Error(), `held by the live instance "other-9"`) {
		t.Errorf("a leased number: %v", err)
	}
}

// Two instances on one host configured with one number: the second waits
// for the first's lease, then refuses, naming the shared name.
func TestPGLeaseConfiguredSiblingOnTheSameHost(t *testing.T) {
	pool := leasePool(t)
	first, _ := claimNode(t, pool, "host-a", 5, fastLease)
	first.start()
	second, _ := pgLease(t, pool, "host-a", fastLease)
	err := second.claim(context.Background(), 5)
	if err == nil || !strings.Contains(err.Error(), `5 is held by another live instance named "host-a", this instance's name`) {
		t.Errorf("claim = %v", err)
	}
}

// Every number held: the start is refused, and nothing wraps to 0 or past
// 1023.
func TestPGLeaseExhaustion(t *testing.T) {
	pool := leasePool(t)
	for i := range 1023 {
		if _, node := claimNode(t, pool, "host-"+strconv.Itoa(i), 0, fastLease); int(node) != i+1 {
			t.Fatalf("claim %d = %d", i, node)
		}
	}
	l, _ := pgLease(t, pool, "host-last", fastLease)
	err := l.claim(context.Background(), 0)
	if err == nil || err.Error() != "cluster: no node number is free: all of 1-1023 are held, pinned by a configured idgen.node, or released less than 10m0s ago. Stop an instance, or wait for a released number" {
		t.Errorf("claim = %v", err)
	}
	var count, lo, hi int
	if err := pool.DB.QueryRow(`SELECT count(*), min(node), max(node) FROM cluster_node_leases`).Scan(&count, &lo, &hi); err != nil {
		t.Fatal(err)
	}
	if count != 1023 || lo != 1 || hi != 1023 {
		t.Errorf("%d rows, %d-%d", count, lo, hi)
	}
}

// The table refuses 0 and anything past 1023; Go refuses them before
// idgen, even from a table that lost its check.
func TestPGLeaseNodeRange(t *testing.T) {
	pool := leasePool(t)
	for _, n := range []int{0, 1024, 1025, -1} {
		if _, err := pool.Exec(`INSERT INTO cluster_node_leases (node, holder, token, expires_at) VALUES ($1, 'h', 't', now())`, n); err == nil || !strings.Contains(err.Error(), "check constraint") {
			t.Errorf("node %d: %v", n, err)
		}
	}
	for _, n := range []int{1, 1023} {
		leaseExecSQL(t, pool, `INSERT INTO cluster_node_leases (node, holder, token, expires_at) VALUES ($1, 'h', 't', now())`, n)
	}
	if _, err := idgen.New(1024); err == nil {
		t.Error("idgen took 1024")
	}

	for _, n := range []int{0, 1024} {
		t.Run(strconv.Itoa(n), func(t *testing.T) {
			bad := leasePool(t)
			leaseExecSQL(t, bad, `ALTER TABLE cluster_node_leases DROP CONSTRAINT cluster_node_leases_node_check`)
			leaseExecSQL(t, bad, `INSERT INTO cluster_node_leases (node, holder, token, expires_at) VALUES ($1, 'host-a', 't', now() - interval '1 hour')`, n)
			l, _ := pgLease(t, bad, "host-a", fastLease)
			err := l.claim(context.Background(), 0)
			if want := fmt.Sprintf("cluster: node number %d is out of range: it must be 1-1023", n); err == nil || err.Error() != want {
				t.Errorf("claim = %v, want %s", err, want)
			}
			if l.node != 0 {
				t.Errorf("node = %d", l.node)
			}
		})
	}
}

// Many instances claiming at once never share a number.
func TestPGLeaseConcurrentClaimsNeverShare(t *testing.T) {
	pool := leasePool(t)
	const n = 48
	var (
		wg    sync.WaitGroup
		mu    sync.Mutex
		nodes = map[uint16]string{}
		errs  []error
	)
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			holder := "host-" + strconv.Itoa(i)
			// Its own pool, as its own process would have.
			l := newNodeLease(membersPool(t, poolDSN(t, pool)), holder, fastLease, systemLeaseClock(), (&exitRecorder{}).exit)
			err := l.claim(context.Background(), 0)
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				errs = append(errs, err)
				return
			}
			if other, ok := nodes[l.node]; ok {
				t.Errorf("node %d given to %s and %s", l.node, other, holder)
			}
			nodes[l.node] = holder
		}()
	}
	wg.Wait()
	if len(errs) != 0 || len(nodes) != n {
		t.Fatalf("%d numbers, errors %v", len(nodes), errs)
	}
	for node := range nodes {
		if node < 1 || node > n {
			t.Errorf("node %d, want 1-%d", node, n)
		}
	}
}

// poolDSN is the dsn pool was opened on.
func poolDSN(t *testing.T, pool *flakyDB) string {
	t.Helper()
	var name string
	if err := pool.DB.QueryRow(`SELECT current_database()`).Scan(&name); err != nil {
		t.Fatal(err)
	}
	return postgresDSN(t) + " dbname=" + name
}

// A renewal that finds the row another's exits.
func TestPGALostLeaseExits(t *testing.T) {
	pool := leasePool(t)
	l, rec := pgLease(t, pool, "host-a", fastLease)
	if err := l.claim(context.Background(), 0); err != nil {
		t.Fatal(err)
	}
	leaseExecSQL(t, pool, `UPDATE cluster_node_leases SET token = 'taken' WHERE node = 1`)
	if l.renew(context.Background()) {
		t.Error("went on with a lost lease")
	}
	if got := rec.got(); len(got) != 1 || got[0] != 1 {
		t.Errorf("exits = %v", got)
	}
}

// Each statement of a claim that fails stops the start.
func TestPGLeaseClaimFailures(t *testing.T) {
	ctx := context.Background()
	t.Run("the lock", func(t *testing.T) {
		pool := leasePool(t)
		holder, err := pool.DB.Conn(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer discard(holder)
		if _, err := holder.ExecContext(ctx, `SELECT pg_advisory_lock($1)`, leaseLockKey); err != nil {
			t.Fatal(err)
		}
		l, _ := pgLease(t, pool, "host-a", fastLease)
		short, cancel := context.WithTimeout(ctx, 300*time.Millisecond)
		defer cancel()
		if err := l.claim(short, 0); err == nil || !strings.Contains(err.Error(), "cluster: claim a node number") {
			t.Errorf("claim = %v", err)
		}
	})
	t.Run("reading the candidates", func(t *testing.T) {
		pool := leasePool(t)
		leaseExecSQL(t, pool, `ALTER TABLE cluster_node_leases RENAME COLUMN pinned TO pinned_was`)
		l, _ := pgLease(t, pool, "host-a", fastLease)
		if err := l.claim(ctx, 0); err == nil || !strings.Contains(err.Error(), "cluster: pick a node number") {
			t.Errorf("leased = %v", err)
		}
		if err := l.claim(ctx, 5); err == nil || !strings.Contains(err.Error(), "cluster: claim node number 5") {
			t.Errorf("configured = %v", err)
		}
	})
	t.Run("a write the table skips", func(t *testing.T) {
		pool := leasePool(t)
		leaseExecSQL(t, pool, `CREATE FUNCTION skip_lease() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RETURN NULL; END $$`)
		leaseExecSQL(t, pool, `CREATE TRIGGER skip_lease BEFORE INSERT ON cluster_node_leases FOR EACH ROW EXECUTE FUNCTION skip_lease()`)
		l, _ := pgLease(t, pool, "host-a", fastLease)
		if err := l.claim(ctx, 0); err == nil || err.Error() != "cluster: node number 1 was refused while claimed" {
			t.Errorf("leased = %v", err)
		}
		if err := l.claim(ctx, 5); err == nil || !strings.Contains(err.Error(), "cluster: read node number 5") {
			t.Errorf("configured = %v", err)
		}
	})
	t.Run("the commit", func(t *testing.T) {
		pool := leasePool(t)
		leaseExecSQL(t, pool, `CREATE FUNCTION refuse_lease() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'refused at commit'; END $$`)
		leaseExecSQL(t, pool, `CREATE CONSTRAINT TRIGGER refuse_lease AFTER INSERT ON cluster_node_leases DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION refuse_lease()`)
		l, _ := pgLease(t, pool, "host-a", fastLease)
		if err := l.claim(ctx, 0); err == nil || !strings.Contains(err.Error(), "refused at commit") {
			t.Errorf("claim = %v", err)
		}
	})
	t.Run("stopped while waiting", func(t *testing.T) {
		pool := leasePool(t)
		claimNode(t, pool, "host-a", 0, leaseTimings{TTL: time.Hour, Renew: 50 * time.Millisecond, Margin: time.Second, Quarantine: time.Hour})
		l, _ := pgLease(t, pool, "host-a", leaseTimings{TTL: time.Hour, Renew: 50 * time.Millisecond, Margin: time.Second, Quarantine: time.Hour})
		short, cancel := context.WithTimeout(ctx, 200*time.Millisecond)
		defer cancel()
		if err := l.claim(short, 0); !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("claim = %v", err)
		}
	})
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
// number, exports it, renews it, and releases it at shutdown.
func TestPGClusterModeLeasesTheNode(t *testing.T) {
	dsn := freshPostgres(t)
	db := openPostgres(t, dsn)
	a, err := New(testConfig(t, clusterOnPostgres(t, dsn, freeAddr(t)), func(cfg *Config) { cfg.Idgen.Node = 0 }))
	if err != nil {
		t.Fatal(err)
	}
	if a.lease == nil || a.lease.node != 1 || a.lease.pinned || a.lease.holder != "agentrq-0" {
		t.Fatalf("lease = %+v", a.lease)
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
	if a.lease == nil || a.lease.node != 7 || !a.lease.pinned {
		t.Fatalf("lease = %+v", a.lease)
	}
	_, err := New(testConfig(t, clusterOnPostgres(t, dsn, freeAddr(t)), func(cfg *Config) { cfg.Cluster.InstanceID = "agentrq-1" }))
	if err == nil || !strings.Contains(err.Error(), `idgen.node (MONOFLAKE_NODE) 7 is held by the live instance "agentrq-0"`) {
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
	leaseHostname = func() (string, error) { return "", errors.New("uname failed") }
	t.Cleanup(func() { leaseHostname = os.Hostname })
	l, err := leaseClusterNode(context.Background(), gormConn{db}, ClusterConfig{}, 0)
	if l != nil || err == nil || !strings.Contains(err.Error(), "AGENTRQ_INSTANCE_ID") {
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
	node := a.lease.node
	if a.lease.holder != host || a.cluster.instanceID != fmt.Sprintf("node-%d", node) {
		t.Errorf("holder %q, instance id %q, node %d", a.lease.holder, a.cluster.instanceID, node)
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
	if b.lease.node != node || b.cluster.instanceID != a.cluster.instanceID {
		t.Errorf("restart: node %d, id %q; want %d, %q", b.lease.node, b.cluster.instanceID, node, a.cluster.instanceID)
	}
}
