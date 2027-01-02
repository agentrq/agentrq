// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package nodelease

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/internal/data/model"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// freshDB is a new empty database on AGENTRQ_TEST_POSTGRES_DSN's server,
// dropped when the test ends, or a skip.
func freshDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := os.Getenv("AGENTRQ_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("AGENTRQ_TEST_POSTGRES_DSN is not set")
	}
	admin := open(t, dsn)
	name := fmt.Sprintf("node_lease_%d", time.Now().UnixNano())
	if err := admin.Exec("CREATE DATABASE " + name).Error; err != nil {
		t.Fatalf("create database: %v", err)
	}
	t.Cleanup(func() { admin.Exec("DROP DATABASE IF EXISTS " + name + " WITH (FORCE)") })
	return open(t, dsn+" dbname="+name)
}

func open(t *testing.T, dsn string) *gorm.DB {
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

// migrated is a fresh database with the lease table, and its repository.
func migrated(t *testing.T) (*gorm.DB, Repository) {
	t.Helper()
	db := freshDB(t)
	if err := Migrate(db); err != nil {
		t.Fatal(err)
	}
	repo, err := Open(db)
	if err != nil {
		t.Fatal(err)
	}
	return db, repo
}

func exec(t *testing.T, db *gorm.DB, q string, args ...any) {
	t.Helper()
	if err := db.Exec(q, args...).Error; err != nil {
		t.Fatalf("%s: %v", q, err)
	}
}

// inClaim runs fn in a claim that must succeed.
func inClaim(t *testing.T, repo Repository, fn func(Tx) error) {
	t.Helper()
	if err := repo.Claim(context.Background(), fn); err != nil {
		t.Fatal(err)
	}
}

func ptr(n int64) *int64 { return &n }

// same compares candidates by value.
func same(a, b model.ClusterNodeLeaseCandidates) bool {
	eq := func(x, y *int64) bool { return (x == nil) == (y == nil) && (x == nil || *x == *y) }
	return eq(a.Own, b.Own) && a.OwnLive == b.OwnLive && eq(a.Free, b.Free)
}

func lease(node int64, holder string) model.ClusterNodeLease {
	return model.ClusterNodeLease{Node: node, Holder: holder, Token: "token-" + holder}
}

// A database with no pool has no repository.
func TestOpenWithNoPool(t *testing.T) {
	db := &gorm.DB{Config: &gorm.Config{Dialector: postgres.New(postgres.Config{DSN: "host=nowhere"})}}
	if repo, err := Open(db); repo != nil || !errors.Is(err, ErrNoPool) {
		t.Errorf("repo %v, %v", repo, err)
	}
}

// Every error a caller tells apart is its constant.
func TestErrors(t *testing.T) {
	for _, e := range []error{ErrNoPool, ErrClaim, ErrPick, ErrClaimNode, ErrReadNode} {
		if !strings.HasPrefix(e.Error(), "cluster: ") {
			t.Errorf("%q", e)
		}
	}
}

// The table is logged, made once, and holds only 1-1023.
func TestPGMigrate(t *testing.T) {
	db := freshDB(t)
	for range 2 {
		if err := Migrate(db); err != nil {
			t.Fatal(err)
		}
	}
	var persistence string
	if err := db.Raw(`SELECT relpersistence FROM pg_class WHERE relname = 'cluster_node_leases'`).Scan(&persistence).Error; err != nil || persistence != "p" {
		t.Errorf("persistence %q, %v: want a logged table", persistence, err)
	}
	for _, n := range []int{0, 1024, 1025, -1} {
		if err := db.Exec(`INSERT INTO cluster_node_leases (node, holder, token, expires_at) VALUES (?, 'h', 't', now())`, n).Error; err == nil || !strings.Contains(err.Error(), "check constraint") {
			t.Errorf("node %d: %v", n, err)
		}
	}
	for _, n := range []int{1, 1023} {
		exec(t, db, `INSERT INTO cluster_node_leases (node, holder, token, expires_at) VALUES (?, 'h', 't', now())`, n)
	}
}

// Take writes a number never held, or its own holder's lapsed one, or
// another's past the quarantine; never a live one, nor another's within it.
func TestPGTakeGuard(t *testing.T) {
	db, repo := migrated(t)
	q := 10 * time.Minute
	take := func(l model.ClusterNodeLease) (got bool) {
		inClaim(t, repo, func(tx Tx) (err error) {
			got, err = tx.Take(context.Background(), l, time.Minute, q)
			return err
		})
		return got
	}
	if !take(lease(1, "a")) {
		t.Fatal("a number never held was refused")
	}
	if take(lease(1, "a")) || take(lease(1, "b")) {
		t.Error("a live lease was taken")
	}
	exec(t, db, `UPDATE cluster_node_leases SET expires_at = now() - interval '1 minute'`)
	if take(lease(1, "b")) {
		t.Error("taken by another holder within the quarantine")
	}
	if !take(lease(1, "a")) {
		t.Error("its own holder could not take it back")
	}
	exec(t, db, `UPDATE cluster_node_leases SET expires_at = now() - interval '11 minutes', released_at = now()`)
	pinned := lease(1, "b")
	pinned.Pinned = true
	if !take(pinned) {
		t.Error("refused past the quarantine")
	}
	var row struct {
		Holder, Token string
		Pinned        bool
		Released      bool
	}
	if err := db.Raw(`SELECT holder, token, pinned, released_at IS NOT NULL AS released FROM cluster_node_leases WHERE node = 1`).Scan(&row).Error; err != nil {
		t.Fatal(err)
	}
	if row.Holder != "b" || row.Token != "token-b" || !row.Pinned || row.Released {
		t.Errorf("row = %+v", row)
	}
}

// Candidates: the holder's own number and whether it is live, and a free
// one: never held first, then lapsed longest past the quarantine, never
// pinned.
func TestPGCandidates(t *testing.T) {
	db, repo := migrated(t)
	candidates := func(holder string) (c model.ClusterNodeLeaseCandidates) {
		inClaim(t, repo, func(tx Tx) (err error) {
			c, err = tx.Candidates(context.Background(), holder, 10*time.Minute)
			return err
		})
		return c
	}
	if c := candidates("a"); !same(c, model.ClusterNodeLeaseCandidates{Free: ptr(1)}) {
		t.Errorf("empty table: %+v", c)
	}
	exec(t, db, `INSERT INTO cluster_node_leases (node, holder, token, expires_at, pinned)
SELECT n, 'other-' || n, 't', now() + interval '1 hour', n = 3 FROM generate_series(1, 1023) AS n`)
	if c := candidates("a"); !same(c, model.ClusterNodeLeaseCandidates{}) {
		t.Errorf("all held: %+v", c)
	}
	if c := candidates("other-7"); !same(c, model.ClusterNodeLeaseCandidates{Own: ptr(7), OwnLive: true}) {
		t.Errorf("own live: %+v", c)
	}
	if c := candidates("other-3"); !same(c, model.ClusterNodeLeaseCandidates{}) {
		t.Errorf("a pinned number is no holder's own: %+v", c)
	}
	exec(t, db, `UPDATE cluster_node_leases SET expires_at = now() - interval '1 day' WHERE node IN (3, 9)`)
	exec(t, db, `UPDATE cluster_node_leases SET expires_at = now() - interval '2 days' WHERE node = 12`)
	if c := candidates("other-9"); !same(c, model.ClusterNodeLeaseCandidates{Own: ptr(9), Free: ptr(12)}) {
		t.Errorf("own lapsed, free lapsed longest, pinned skipped: %+v", c)
	}
}

// State is who holds a number, whether live, and when another may take it.
func TestPGState(t *testing.T) {
	db, repo := migrated(t)
	exec(t, db, `INSERT INTO cluster_node_leases (node, holder, token, expires_at) VALUES (4, 'a', 't', '2026-01-15T09:00:00Z')`)
	var s model.ClusterNodeLeaseState
	inClaim(t, repo, func(tx Tx) (err error) {
		s, err = tx.State(context.Background(), 4, 10*time.Minute)
		return err
	})
	if s.Holder != "a" || s.Live || !s.FreeAt.Equal(time.Date(2026, 1, 15, 9, 10, 0, 0, time.UTC)) {
		t.Errorf("state = %+v", s)
	}
	err := repo.Claim(context.Background(), func(tx Tx) error {
		_, err := tx.State(context.Background(), 5, time.Minute)
		return err
	})
	if !errors.Is(err, ErrReadNode) || !errors.Is(err, sql.ErrNoRows) || !strings.HasPrefix(err.Error(), "cluster: read node number 5: ") {
		t.Errorf("no row: %v", err)
	}
}

// Renew moves expires_at by the database's clock for its own token only;
// Release marks the row released and lapsed.
func TestPGRenewRelease(t *testing.T) {
	db, repo := migrated(t)
	exec(t, db, `INSERT INTO cluster_node_leases (node, holder, token, expires_at) VALUES (2, 'a', 'mine', now())`)
	ctx := context.Background()
	if ok, err := repo.Renew(ctx, 2, "mine", time.Hour); !ok || err != nil {
		t.Errorf("renew = %v, %v", ok, err)
	}
	var live bool
	_ = db.Raw(`SELECT expires_at > now() + interval '59 minutes' FROM cluster_node_leases WHERE node = 2`).Scan(&live)
	if !live {
		t.Error("expires_at did not move")
	}
	if ok, err := repo.Renew(ctx, 2, "theirs", time.Hour); ok || err != nil {
		t.Errorf("another token's renewal = %v, %v", ok, err)
	}
	if err := repo.Release(ctx, 2, "mine"); err != nil {
		t.Fatal(err)
	}
	var released, lapsed bool
	_ = db.Raw(`SELECT released_at IS NOT NULL, expires_at <= now() FROM cluster_node_leases WHERE node = 2`).Row().Scan(&released, &lapsed)
	if !released || !lapsed {
		t.Errorf("released %v, lapsed %v", released, lapsed)
	}
	if ok, err := repo.Renew(ctx, 2, "mine", time.Hour); ok || err != nil {
		t.Errorf("a released lease renewed: %v, %v", ok, err)
	}
}

// closedPool is a pool whose every call fails.
func closedPool(t *testing.T) Repository {
	t.Helper()
	db, _ := migrated(t)
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	_ = sqlDB.Close()
	return New(sqlDB)
}

// Every statement that fails says which.
func TestPGFailures(t *testing.T) {
	ctx := context.Background()
	t.Run("a closed pool", func(t *testing.T) {
		repo := closedPool(t)
		if err := repo.Claim(ctx, func(Tx) error { return nil }); !errors.Is(err, ErrClaim) {
			t.Errorf("claim = %v", err)
		}
		if _, err := repo.Renew(ctx, 1, "t", time.Second); err == nil {
			t.Error("renewed on a closed pool")
		}
		if err := repo.Release(ctx, 1, "t"); err == nil {
			t.Error("released on a closed pool")
		}
	})
	t.Run("the lock", func(t *testing.T) {
		db, repo := migrated(t)
		sqlDB, _ := db.DB()
		holder, err := sqlDB.Conn(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer func() {
			_ = holder.Raw(func(any) error { return driver.ErrBadConn })
			_ = holder.Close()
		}()
		if _, err := holder.ExecContext(ctx, `SELECT pg_advisory_lock($1)`, lockKey); err != nil {
			t.Fatal(err)
		}
		short, cancel := context.WithTimeout(ctx, 300*time.Millisecond)
		defer cancel()
		if err := repo.Claim(short, func(Tx) error { return nil }); !errors.Is(err, ErrClaim) {
			t.Errorf("claim = %v", err)
		}
	})
	t.Run("fn's own error", func(t *testing.T) {
		_, repo := migrated(t)
		const mine err = "mine"
		if err := repo.Claim(ctx, func(Tx) error { return mine }); err != mine {
			t.Errorf("claim = %v", err)
		}
	})
	t.Run("a renamed column", func(t *testing.T) {
		db, repo := migrated(t)
		exec(t, db, `ALTER TABLE cluster_node_leases RENAME COLUMN pinned TO pinned_was`)
		err := repo.Claim(ctx, func(tx Tx) error {
			_, err := tx.Candidates(ctx, "a", time.Minute)
			return err
		})
		if !errors.Is(err, ErrPick) {
			t.Errorf("candidates = %v", err)
		}
		err = repo.Claim(ctx, func(tx Tx) error {
			_, err := tx.Take(ctx, lease(5, "a"), time.Minute, time.Minute)
			return err
		})
		if !errors.Is(err, ErrClaimNode) || !strings.HasPrefix(err.Error(), "cluster: claim node number 5: ") {
			t.Errorf("take = %v", err)
		}
	})
	t.Run("the commit", func(t *testing.T) {
		db, repo := migrated(t)
		exec(t, db, `CREATE FUNCTION refuse_lease() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'refused at commit'; END $$`)
		exec(t, db, `CREATE CONSTRAINT TRIGGER refuse_lease AFTER INSERT ON cluster_node_leases DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION refuse_lease()`)
		err := repo.Claim(ctx, func(tx Tx) error {
			_, err := tx.Take(ctx, lease(1, "a"), time.Minute, time.Minute)
			return err
		})
		if !errors.Is(err, ErrClaim) || !strings.Contains(err.Error(), "refused at commit") {
			t.Errorf("claim = %v", err)
		}
	})
}

// A table of an older release gets the column, and a holder that knows of an
// account's move is told from one that does not: whichever took the number last.
func TestPGMigrateSaysWhoKnowsOfAMove(t *testing.T) {
	db, repo := migrated(t)
	exec(t, db, "ALTER TABLE cluster_node_leases DROP COLUMN moves_token")
	older := "INSERT INTO cluster_node_leases (node, holder, token, expires_at) VALUES (7, 'h', ?, now() - interval '1 day') " +
		"ON CONFLICT (node) DO UPDATE SET token = EXCLUDED.token, expires_at = EXCLUDED.expires_at"
	exec(t, db, older, "one")
	for range 2 {
		if err := Migrate(db); err != nil {
			t.Fatal(err)
		}
	}
	knows := func() (knows bool) {
		t.Helper()
		if err := db.Raw("SELECT moves_token IS NOT DISTINCT FROM token FROM cluster_node_leases WHERE node = 7").Scan(&knows).Error; err != nil {
			t.Fatal(err)
		}
		return knows
	}
	if knows() {
		t.Error("an older holder is taken for one that knows")
	}
	inClaim(t, repo, func(tx Tx) error {
		got, err := tx.Take(context.Background(), lease(7, "h"), time.Minute, time.Minute)
		if !got {
			t.Error("the number was not taken")
		}
		return err
	})
	if !knows() {
		t.Error("a holder that knows is taken for an older one")
	}
	exec(t, db, older, "two")
	if knows() {
		t.Error("an older one that took the number since is taken for one that knows")
	}
}
