// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package nodelease

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	leaserepo "github.com/agentrq/agentrq/backend/internal/repository/nodelease"
	"github.com/agentrq/agentrq/backend/internal/service/idgen"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// fastLease are the periods shortened for tests. The quarantine stays
// long: the tests age rows by the database's clock instead.
var fastLease = Timings{TTL: 2 * time.Second, Renew: 50 * time.Millisecond, Margin: 500 * time.Millisecond, Quarantine: 10 * time.Minute}

// leaseDB is a fresh database with the lease table, on
// AGENTRQ_TEST_POSTGRES_DSN's server, or a skip.
type leaseDB struct {
	dsn string
	db  *sql.DB
}

func openPG(t *testing.T, dsn string) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() {
		sqlDB, _ := db.DB()
		_ = sqlDB.Close()
	})
	return db
}

func newLeaseDB(t *testing.T) *leaseDB {
	t.Helper()
	server := os.Getenv("AGENTRQ_TEST_POSTGRES_DSN")
	if server == "" {
		t.Skip("AGENTRQ_TEST_POSTGRES_DSN is not set")
	}
	admin := openPG(t, server)
	name := fmt.Sprintf("node_lease_%d", time.Now().UnixNano())
	if err := admin.Exec("CREATE DATABASE " + name).Error; err != nil {
		t.Fatalf("create database: %v", err)
	}
	t.Cleanup(func() { admin.Exec("DROP DATABASE IF EXISTS " + name + " WITH (FORCE)") })
	dsn := server + " dbname=" + name
	conn := openPG(t, dsn)
	if err := leaserepo.Migrate(conn); err != nil {
		t.Fatal(err)
	}
	db, _ := conn.DB()
	return &leaseDB{dsn: dsn, db: db}
}

// repo is a repository on a pool of its own, as its own process has.
func (d *leaseDB) repo(t *testing.T) leaserepo.Repository {
	t.Helper()
	r, err := leaserepo.Open(openPG(t, d.dsn))
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func (d *leaseDB) exec(t *testing.T, q string, args ...any) {
	t.Helper()
	if _, err := d.db.Exec(q, args...); err != nil {
		t.Fatalf("%s: %v", q, err)
	}
}

// pgLease is holder's lease, not claimed yet, released when the test ends.
func pgLease(t *testing.T, d *leaseDB, holder string, tm Timings) (*lease, *exitRecorder) {
	t.Helper()
	rec := &exitRecorder{}
	l := New(Params{Repository: d.repo(t), Holder: holder, Timings: tm, Exit: rec.exit}).(*lease)
	t.Cleanup(func() {
		if l.node != 0 {
			l.Release(context.Background())
		}
	})
	return l, rec
}

// claimNode claims for holder and returns its number.
func claimNode(t *testing.T, d *leaseDB, holder string, configured uint16, tm Timings) (*lease, uint16) {
	t.Helper()
	l, _ := pgLease(t, d, holder, tm)
	got, err := l.Claim(context.Background(), configured)
	if err != nil {
		t.Fatalf("%s: claim: %v", holder, err)
	}
	return l, got.Node
}

type leaseRowState struct {
	holder, token          string
	live, released, pinned bool
}

func readLeaseRow(t *testing.T, d *leaseDB, node int) leaseRowState {
	t.Helper()
	var r leaseRowState
	if err := d.db.QueryRow(`SELECT holder, token, released_at IS NULL AND expires_at > now(), released_at IS NOT NULL, pinned
FROM cluster_node_leases WHERE node = $1`, node).Scan(&r.holder, &r.token, &r.live, &r.released, &r.pinned); err != nil {
		t.Fatalf("row %d: %v", node, err)
	}
	return r
}

// holdAllNodes fills every number with a live lease of another holder.
func holdAllNodes(t *testing.T, d *leaseDB) {
	t.Helper()
	d.exec(t, `INSERT INTO cluster_node_leases (node, holder, token, expires_at)
SELECT n, 'other-' || n, 'token-' || n, now() + interval '1 hour' FROM generate_series(1, 1023) AS n`)
}

// A claim takes the lowest number never held; a renewal moves expires_at
// by the database's clock; a release marks the row released and lapsed.
func TestPGLeaseClaimRenewRelease(t *testing.T) {
	d := newLeaseDB(t)
	// Renew is also each try's timeout, and nothing here runs the loop: at
	// 50 ms a slow runner's renewal timed out, which renew forgives, and
	// expires_at stayed put.
	tm := fastLease
	tm.Renew = 10 * time.Second
	a, node := claimNode(t, d, "host-a", 0, tm)
	if node != 1 {
		t.Fatalf("first claim = %d, want 1", node)
	}
	if r := readLeaseRow(t, d, 1); r.holder != "host-a" || r.token != a.token || !r.live || r.released || r.pinned {
		t.Fatalf("row = %+v", r)
	}
	if _, node := claimNode(t, d, "host-b", 0, tm); node != 2 {
		t.Errorf("second claim = %d, want 2", node)
	}

	var before, after time.Time
	_ = d.db.QueryRow(`SELECT expires_at FROM cluster_node_leases WHERE node = 1`).Scan(&before)
	time.Sleep(20 * time.Millisecond)
	if !a.renew(context.Background()) {
		t.Fatal("a renewal stopped the lease")
	}
	if n := a.failures.Load(); n != 0 {
		t.Fatalf("%d renewals failed", n)
	}
	_ = d.db.QueryRow(`SELECT expires_at FROM cluster_node_leases WHERE node = 1`).Scan(&after)
	if !after.After(before) {
		t.Errorf("expires_at %s did not move from %s", after, before)
	}
	if !a.valid() {
		t.Error("not valid after a renewal")
	}

	ids, _ := idgen.New(1)
	a.Mint(ids)
	a.Release(context.Background())
	if r := readLeaseRow(t, d, 1); r.live || !r.released {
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
	d := newLeaseDB(t)
	holdAllNodes(t, d)
	d.exec(t, `UPDATE cluster_node_leases SET expires_at = now() - interval '1 minute' WHERE node = 5`)
	d.exec(t, `UPDATE cluster_node_leases SET expires_at = now() - interval '9 minutes', released_at = now() - interval '9 minutes' WHERE node = 6`)
	d.exec(t, `UPDATE cluster_node_leases SET expires_at = now() - interval '11 minutes' WHERE node = 7`)
	d.exec(t, `UPDATE cluster_node_leases SET expires_at = now() - interval '20 minutes', released_at = now() - interval '20 minutes' WHERE node = 8`)
	if _, node := claimNode(t, d, "host-c", 0, fastLease); node != 8 {
		t.Errorf("claim = %d, want 8, lapsed longest", node)
	}
	if _, node := claimNode(t, d, "host-d", 0, fastLease); node != 7 {
		t.Errorf("claim = %d, want 7", node)
	}
	l, _ := pgLease(t, d, "host-e", fastLease)
	if _, err := l.Claim(context.Background(), 0); !errors.Is(err, ErrNoFreeNode) {
		t.Errorf("5 and 6 are in quarantine, yet: %v", err)
	}
	// Their own holders get them back at once.
	if _, node := claimNode(t, d, "other-6", 0, fastLease); node != 6 {
		t.Errorf("released, back to its holder: %d", node)
	}
	if _, node := claimNode(t, d, "other-5", 0, fastLease); node != 5 {
		t.Errorf("lapsed, back to its holder: %d", node)
	}
}

// A host restarting cleanly gets its number back at once, though lower
// numbers were never held.
func TestPGLeaseStickiness(t *testing.T) {
	d := newLeaseDB(t)
	claimNode(t, d, "host-a", 0, fastLease)
	b, _ := claimNode(t, d, "host-b", 0, fastLease)
	claimNode(t, d, "host-c", 0, fastLease)
	b.Release(context.Background())
	start := time.Now()
	b2, node := claimNode(t, d, "host-b", 0, fastLease)
	if node != 2 || time.Since(start) > time.Second {
		t.Errorf("restart got %d after %s, want 2 at once", node, time.Since(start))
	}
	if r := readLeaseRow(t, d, 2); r.token != b2.token || r.released {
		t.Errorf("row = %+v", r)
	}
}

// After a kill -9 the restart finds its number live under the old token,
// and waits for it to lapse rather than take another.
func TestPGLeaseRestartWithinTheTTLWaitsForItsNumber(t *testing.T) {
	d := newLeaseDB(t)
	dead, _ := pgLease(t, d, "host-a", fastLease)
	if _, err := dead.Claim(context.Background(), 0); err != nil {
		t.Fatal(err)
	}
	dead.node = 0 // killed: never renews, never releases
	start := time.Now()
	l, node := claimNode(t, d, "host-a", 0, fastLease)
	if node != 1 {
		t.Fatalf("restart got %d, want 1", node)
	}
	if waited := time.Since(start); waited < time.Second {
		t.Errorf("took it after %s, before the old lease lapsed", waited)
	}
	if r := readLeaseRow(t, d, 1); r.token != l.token {
		t.Error("the row keeps the dead token")
	}
}

// Two instances on one host share its name: the second waits TTL plus the
// margin for the first's number, sees it still renewed, and takes a fresh
// one. The first keeps its own.
func TestPGLeaseALiveSiblingOnTheSameHostKeepsItsNumber(t *testing.T) {
	d := newLeaseDB(t)
	first, _ := claimNode(t, d, "host-a", 0, fastLease)
	first.Start()
	start := time.Now()
	_, node := claimNode(t, d, "host-a", 0, fastLease)
	if node != 2 {
		t.Fatalf("sibling got %d, want 2", node)
	}
	if waited := time.Since(start); waited < fastLease.TTL+fastLease.Margin {
		t.Errorf("gave up after %s", waited)
	}
	if r := readLeaseRow(t, d, 1); r.token != first.token || !r.live {
		t.Errorf("the first's row = %+v", r)
	}
}

// A configured number is registered pinned; a second instance configured
// with it is refused while it is live, and in its quarantine; leasing
// never picks it, even once it lapsed.
func TestPGLeaseConfiguredNumbers(t *testing.T) {
	d := newLeaseDB(t)
	x, node := claimNode(t, d, "host-x", 5, fastLease)
	if r := readLeaseRow(t, d, 5); node != 5 || !r.pinned || r.holder != "host-x" {
		t.Fatalf("configured claim = %d, %+v", node, r)
	}
	y, _ := pgLease(t, d, "host-y", fastLease)
	if _, err := y.Claim(context.Background(), 5); !errors.Is(err, ErrHeld) || !strings.Contains(err.Error(), `node 5, held by "host-x"`) {
		t.Errorf("a live collision: %v", err)
	}
	x.Release(context.Background())
	if _, err := y.Claim(context.Background(), 5); !errors.Is(err, ErrInQuarantine) || !strings.Contains(err.Error(), `node 5, held by "host-x", free for another instance from`) {
		t.Errorf("a quarantined collision: %v", err)
	}
	// Its own host gets it back at once.
	if _, node := claimNode(t, d, "host-x", 5, fastLease); node != 5 {
		t.Errorf("restart = %d", node)
	}

	// Leasing skips it, however long ago it lapsed.
	d.exec(t, `UPDATE cluster_node_leases SET expires_at = now() - interval '1 day', released_at = now() - interval '1 day'`)
	d.exec(t, `INSERT INTO cluster_node_leases (node, holder, token, expires_at)
SELECT n, 'other-' || n, 'token-' || n, now() + interval '1 hour' FROM generate_series(1, 1023) AS n WHERE n <> 5`)
	z, _ := pgLease(t, d, "host-z", fastLease)
	if _, err := z.Claim(context.Background(), 0); !errors.Is(err, ErrNoFreeNode) {
		t.Errorf("leasing took a pinned number: %v", err)
	}
	// Another host may set it once its quarantine is over.
	if _, node := claimNode(t, d, "host-y", 5, fastLease); node != 5 {
		t.Errorf("after the quarantine = %d", node)
	}
	// A leased number another instance holds is refused as well.
	if _, err := z.Claim(context.Background(), 9); !errors.Is(err, ErrHeld) || !strings.Contains(err.Error(), `held by "other-9"`) {
		t.Errorf("a leased number: %v", err)
	}
}

// Two instances on one host configured with one number: the second waits
// for the first's lease, then refuses, naming the shared name.
func TestPGLeaseConfiguredSiblingOnTheSameHost(t *testing.T) {
	d := newLeaseDB(t)
	first, _ := claimNode(t, d, "host-a", 5, fastLease)
	first.Start()
	second, _ := pgLease(t, d, "host-a", fastLease)
	_, err := second.Claim(context.Background(), 5)
	if !errors.Is(err, ErrHeldBySibling) || !strings.Contains(err.Error(), `node 5, name "host-a"`) {
		t.Errorf("claim = %v", err)
	}
}

// Every number held: the start is refused, and nothing wraps to 0 or past
// 1023.
func TestPGLeaseExhaustion(t *testing.T) {
	d := newLeaseDB(t)
	repo := d.repo(t)
	for i := range 1023 {
		l := New(Params{Repository: repo, Holder: "host-" + strconv.Itoa(i), Timings: fastLease})
		if got, err := l.Claim(context.Background(), 0); err != nil || int(got.Node) != i+1 {
			t.Fatalf("claim %d = %d, %v", i, got.Node, err)
		}
	}
	l, _ := pgLease(t, d, "host-last", fastLease)
	_, err := l.Claim(context.Background(), 0)
	if !errors.Is(err, ErrNoFreeNode) || err.Error() != ErrNoFreeNode.Error()+": the quarantine is 10m0s" {
		t.Errorf("claim = %v", err)
	}
	var count, lo, hi int
	if err := d.db.QueryRow(`SELECT count(*), min(node), max(node) FROM cluster_node_leases`).Scan(&count, &lo, &hi); err != nil {
		t.Fatal(err)
	}
	if count != 1023 || lo != 1 || hi != 1023 {
		t.Errorf("%d rows, %d-%d", count, lo, hi)
	}
}

// Go refuses 0 and anything past 1023 before idgen, even from a table that
// lost its check; idgen refuses 1024 too.
func TestPGLeaseNodeRange(t *testing.T) {
	if _, err := idgen.New(1024); err == nil {
		t.Error("idgen took 1024")
	}
	for _, n := range []int{0, 1024} {
		t.Run(strconv.Itoa(n), func(t *testing.T) {
			d := newLeaseDB(t)
			d.exec(t, `ALTER TABLE cluster_node_leases DROP CONSTRAINT cluster_node_leases_node_check`)
			d.exec(t, `INSERT INTO cluster_node_leases (node, holder, token, expires_at) VALUES ($1, 'host-a', 't', now() - interval '1 hour')`, n)
			l, _ := pgLease(t, d, "host-a", fastLease)
			_, err := l.Claim(context.Background(), 0)
			if want := fmt.Sprintf("%s: %d", ErrNodeOutOfRange, n); !errors.Is(err, ErrNodeOutOfRange) || err.Error() != want {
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
	d := newLeaseDB(t)
	const n = 48
	var (
		wg    sync.WaitGroup
		mu    sync.Mutex
		nodes = map[uint16]string{}
		errs  []error
	)
	repos := make([]leaserepo.Repository, n)
	for i := range repos {
		repos[i] = d.repo(t)
	}
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			holder := "host-" + strconv.Itoa(i)
			got, err := New(Params{Repository: repos[i], Holder: holder, Timings: fastLease}).Claim(context.Background(), 0)
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				errs = append(errs, err)
				return
			}
			if other, ok := nodes[got.Node]; ok {
				t.Errorf("node %d given to %s and %s", got.Node, other, holder)
			}
			nodes[got.Node] = holder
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

// A renewal that finds the row another's exits.
func TestPGALostLeaseExits(t *testing.T) {
	d := newLeaseDB(t)
	l, rec := pgLease(t, d, "host-a", fastLease)
	if _, err := l.Claim(context.Background(), 0); err != nil {
		t.Fatal(err)
	}
	d.exec(t, `UPDATE cluster_node_leases SET token = 'taken' WHERE node = 1`)
	if l.renew(context.Background()) {
		t.Error("went on with a lost lease")
	}
	if got := rec.got(); len(got) != 1 || got[0] != 1 {
		t.Errorf("exits = %v", got)
	}
}

// Each statement of a claim that fails stops the start, saying which.
func TestPGLeaseClaimFailures(t *testing.T) {
	ctx := context.Background()
	t.Run("reading the candidates", func(t *testing.T) {
		d := newLeaseDB(t)
		d.exec(t, `ALTER TABLE cluster_node_leases RENAME COLUMN pinned TO pinned_was`)
		l, _ := pgLease(t, d, "host-a", fastLease)
		if _, err := l.Claim(ctx, 0); !errors.Is(err, leaserepo.ErrPick) {
			t.Errorf("leased = %v", err)
		}
		if _, err := l.Claim(ctx, 5); !errors.Is(err, leaserepo.ErrClaimNode) || !strings.HasPrefix(err.Error(), "cluster: claim node number 5: ") {
			t.Errorf("configured = %v", err)
		}
	})
	t.Run("a write the table skips", func(t *testing.T) {
		d := newLeaseDB(t)
		d.exec(t, `CREATE FUNCTION skip_lease() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RETURN NULL; END $$`)
		d.exec(t, `CREATE TRIGGER skip_lease BEFORE INSERT ON cluster_node_leases FOR EACH ROW EXECUTE FUNCTION skip_lease()`)
		l, _ := pgLease(t, d, "host-a", fastLease)
		if _, err := l.Claim(ctx, 0); !errors.Is(err, ErrRefusedWhileClaimed) || err.Error() != ErrRefusedWhileClaimed.Error()+": node 1" {
			t.Errorf("leased = %v", err)
		}
		if _, err := l.Claim(ctx, 5); !errors.Is(err, leaserepo.ErrReadNode) || !strings.HasPrefix(err.Error(), "cluster: read node number 5: ") {
			t.Errorf("configured = %v", err)
		}
	})
	t.Run("the commit", func(t *testing.T) {
		d := newLeaseDB(t)
		d.exec(t, `CREATE FUNCTION refuse_lease() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'refused at commit'; END $$`)
		d.exec(t, `CREATE CONSTRAINT TRIGGER refuse_lease AFTER INSERT ON cluster_node_leases DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION refuse_lease()`)
		l, _ := pgLease(t, d, "host-a", fastLease)
		if _, err := l.Claim(ctx, 0); !errors.Is(err, leaserepo.ErrClaim) || !strings.Contains(err.Error(), "refused at commit") {
			t.Errorf("claim = %v", err)
		}
	})
	t.Run("stopped while waiting", func(t *testing.T) {
		d := newLeaseDB(t)
		long := Timings{TTL: time.Hour, Renew: 50 * time.Millisecond, Margin: time.Second, Quarantine: time.Hour}
		claimNode(t, d, "host-a", 0, long)
		l, _ := pgLease(t, d, "host-a", long)
		short, cancel := context.WithTimeout(ctx, 200*time.Millisecond)
		defer cancel()
		if _, err := l.Claim(short, 0); !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("claim = %v", err)
		}
	})
}
