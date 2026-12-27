// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package clustermembers

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/internal/data/model"
)

// The table lock is the migration lock, "agentrq" in ASCII, so a start
// never migrates and creates the tables at once.
func TestSchemaLockIsTheMigrationLock(t *testing.T) {
	if !strings.Contains(sqlMembersSchemaLock, fmt.Sprintf("(%d)", MigrationLockKey)) {
		t.Errorf("schema lock %q is not the migration lock %d", sqlMembersSchemaLock, MigrationLockKey)
	}
}

// The tables are made once, by whichever start comes first, and a start
// that cannot make them fails.
func TestMigrate(t *testing.T) {
	pool := &flakyPool{DB: openPG(t, freshPostgres(t))}
	r := New(pool)
	ctx := context.Background()
	pool.failBegin.Store(true)
	if err := r.Migrate(ctx); !errors.Is(err, errFlaky) {
		t.Errorf("no transaction: %v", err)
	}
	pool.failBegin.Store(false)
	// Another start holds the lock past this one's deadline.
	other, err := pool.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := other.ExecContext(ctx, `SELECT pg_advisory_lock(27416758083416689)`); err != nil {
		t.Fatal(err)
	}
	short, cancel := context.WithTimeout(ctx, 300*time.Millisecond)
	err = r.Migrate(short)
	cancel()
	discard(other)
	if err == nil {
		t.Error("the lock never taken, and no error")
	}
	for range 2 {
		if err := r.Migrate(ctx); err != nil {
			t.Fatal(err)
		}
	}
}

func TestServerVersion(t *testing.T) {
	pool := &flakyPool{DB: openPG(t, freshPostgres(t))}
	r := New(pool)
	v, err := r.ServerVersion(context.Background())
	if err != nil || v < 140000 {
		t.Errorf("version %d, %v", v, err)
	}
	pool.failQuery.Store(true)
	if _, err := r.ServerVersion(context.Background()); err == nil {
		t.Error("a failed read answered")
	}
}

// Beats, and only beats, run on a pool of their own, and on the other one
// when theirs cannot, as when a full database refuses to open it again.
func TestBeatsRunOnTheirOwnPool(t *testing.T) {
	pool, _ := migrated(t)
	beats := &flakyPool{DB: pool.DB}
	r := NewWithBeats(pool, beats)
	ctx := context.Background()
	row := model.ClusterInstanceRow{InstanceID: "x1"}
	beat := func() error {
		b, err := r.Beat(ctx, row, false, time.Minute)
		if err == nil && !b.Changed {
			t.Error("the beat changed nothing")
		}
		return err
	}

	pool.failBeats.Store(true)
	if err := beat(); err != nil {
		t.Errorf("the beat did not run on its own pool: %v", err)
	}
	pool.failBeats.Store(false)

	pool.failQuery.Store(true)
	if _, err := r.Instances(ctx, time.Minute); err == nil {
		t.Error("a read ran on the beats' pool")
	}

	beats.failBeats.Store(true)
	if err := beat(); err != nil {
		t.Errorf("the beat did not run on the other pool: %v", err)
	}

	pool.failBeats.Store(true)
	if err := beat(); err == nil {
		t.Error("a beat landed with no pool to run on")
	}
}

// A beat takes the row when it is the instance's own, at the same
// addresses, or stale; under another live instance's id it changes nothing.
func TestBeat(t *testing.T) {
	pool, r := migrated(t)
	ctx := context.Background()
	row := model.ClusterInstanceRow{InstanceID: "x1", UpstreamAddr: "x1:8080", InternalAddr: "x1:9090"}
	beat := func(row model.ClusterInstanceRow, restart bool) bool {
		t.Helper()
		changed, err := r.Beat(ctx, row, restart, time.Minute)
		if err != nil {
			t.Fatal(err)
		}
		if changed.Changed && changed.SeenAt.IsZero() {
			t.Error("a beat that landed has no time")
		}
		return changed.Changed
	}
	if !beat(row, true) {
		t.Fatal("a first beat changed nothing")
	}
	var started time.Time
	if err := pool.QueryRow(`SELECT started_at FROM cluster_instances WHERE instance_id = 'x1'`).Scan(&started); err != nil {
		t.Fatal(err)
	}
	row.Draining = true
	if !beat(row, false) {
		t.Error("its own beat changed nothing")
	}
	var again time.Time
	var draining bool
	if err := pool.QueryRow(`SELECT started_at, draining FROM cluster_instances WHERE instance_id = 'x1'`).Scan(&again, &draining); err != nil || !again.Equal(started) || !draining {
		t.Errorf("started %s then %s, draining %v, %v", started, again, draining, err)
	}
	// It answers the row it wrote: started_at stays while the row does, and
	// moves when the row was gone, as a database restart leaves it.
	first, err := r.Beat(ctx, row, false, time.Minute)
	if err != nil || !first.StartedAt.Equal(started) || !first.SeenAt.After(started) {
		t.Errorf("answered %+v, %v; started %s", first, err, started)
	}
	exec(t, pool.DB, `DELETE FROM cluster_instances`)
	if b, err := r.Beat(ctx, row, false, time.Minute); err != nil || !b.StartedAt.Equal(b.SeenAt) || !b.StartedAt.After(started) {
		t.Errorf("its row gone, answered %+v, %v", b, err)
	}
	other := model.ClusterInstanceRow{InstanceID: "x1", UpstreamAddr: "10.0.0.6:8080", InternalAddr: "x1:9090"}
	if beat(other, true) {
		t.Error("another live instance's id was taken")
	}
	exec(t, pool.DB, `UPDATE cluster_instances SET last_seen = now() - interval '1 hour'`)
	if !beat(other, true) {
		t.Error("a stale row was not taken")
	}
	pool.failBeats.Store(true)
	if _, err := r.Beat(ctx, row, false, time.Minute); err == nil {
		t.Error("a failed beat answered")
	}
}

// View reads the database's clock, the newest list in force and the
// earliest waiting one.
func TestView(t *testing.T) {
	pool, r := migrated(t)
	ctx := context.Background()
	v, err := r.View(ctx)
	if err != nil || v.Current != nil || v.Next != nil || v.Now.IsZero() {
		t.Fatalf("no lists: %+v, %v", v, err)
	}
	var dbNow time.Time
	if err := pool.QueryRow(`SELECT now()`).Scan(&dbNow); err != nil {
		t.Fatal(err)
	}
	if d := dbNow.Sub(v.Now); d < 0 || d > time.Second {
		t.Errorf("now %s is not the database's %s", v.Now, dbNow)
	}
	exec(t, pool.DB, `INSERT INTO cluster_member_lists (epoch, members, effective_at, published_at) VALUES
(1, '[{"id": "x", "upstreamAddr": "x:1", "internalAddr": "x:2"}]', now() - interval '9 seconds', now() - interval '14 seconds'),
(2, '[{"id": "a", "upstreamAddr": "a:8080", "internalAddr": "a:9090"}, {"id": "x", "upstreamAddr": "x:1", "internalAddr": "x:2"}]', now() - interval '1 second', now() - interval '6 seconds'),
(3, '[{"id": "a", "upstreamAddr": "a:8080", "internalAddr": "a:9090"}]', now() + interval '1 hour', now())`)
	if v, err = r.View(ctx); err != nil {
		t.Fatal(err)
	}
	want := []model.ClusterStoredMember{{ID: "a", UpstreamAddr: "a:8080", InternalAddr: "a:9090"}, {ID: "x", UpstreamAddr: "x:1", InternalAddr: "x:2"}}
	if v.Current.Epoch != 2 || !slices.Equal(v.Current.Members, want) || v.Next.Epoch != 3 || !slices.Equal(v.Next.Members, want[:1]) {
		t.Errorf("current %+v, next %+v", v.Current, v.Next)
	}
	if d := v.Next.EffectiveAt.Sub(v.Now); d < 59*time.Minute || d > time.Hour {
		t.Errorf("next is %s ahead", d)
	}

	// A list that cannot be read fails the read, current or next, and
	// what was read before it is still answered.
	exec(t, pool.DB, `UPDATE cluster_member_lists SET members = '{"id": "a"}' WHERE epoch = 3`)
	v, err = r.View(ctx)
	if err == nil || !strings.HasPrefix(err.Error(), "list 3: ") || !errors.Is(err, ErrList) || v.Current == nil || v.Next != nil {
		t.Errorf("a broken next: %+v, %v", v, err)
	}
	exec(t, pool.DB, `UPDATE cluster_member_lists SET members = '{"id": "a"}' WHERE epoch = 2`)
	v, err = r.View(ctx)
	if err == nil || !strings.HasPrefix(err.Error(), "list 2: ") || v.Now.IsZero() || v.Current != nil {
		t.Errorf("a broken current: %+v, %v", v, err)
	}
	pool.failQuery.Store(true)
	if _, err := r.View(ctx); err == nil {
		t.Error("a failed read answered")
	}
}

func TestDecodeMembers(t *testing.T) {
	got, err := DecodeMembers([]byte(`[{"id": "a", "upstreamAddr": "a:1", "internalAddr": "a:2"}]`))
	if err != nil || len(got) != 1 || got[0] != (model.ClusterStoredMember{ID: "a", UpstreamAddr: "a:1", InternalAddr: "a:2"}) {
		t.Errorf("%+v, %v", got, err)
	}
	if _, err := DecodeMembers([]byte(`{}`)); err == nil {
		t.Error("an object decoded")
	}
}

// The lock's session carries the timeouts that end it once the holder goes
// quiet, mid-transaction included; a session that misses the lock goes back
// to the pool untouched; and one whose try fails is closed, as it may hold
// the lock.
func TestTryLock(t *testing.T) {
	dsn := freshPostgres(t)
	ctx := context.Background()
	pool := &flakyPool{DB: openPG(t, dsn)}
	r := New(pool)
	pool.failConn.Store(true)
	if l, err := r.TryLock(ctx, 150*time.Millisecond); l != nil || !errors.Is(err, errFlaky) {
		t.Fatalf("no session: %v, %v", l, err)
	}
	pool.failConn.Store(false)
	l, err := r.TryLock(ctx, 150*time.Millisecond)
	if err != nil || l == nil {
		t.Fatalf("no lock: %v", err)
	}
	conn := l.(*lock).conn
	for _, name := range []string{"idle_session_timeout", "idle_in_transaction_session_timeout", "tcp_user_timeout"} {
		var got string
		if err := conn.QueryRowContext(ctx, `SELECT setting FROM pg_settings WHERE name = $1`, name).Scan(&got); err != nil {
			t.Fatal(err)
		}
		if got != "150" {
			t.Errorf("%s = %s", name, got)
		}
	}

	// Another pool misses the lock: its session is pooled again, with no
	// timeout set.
	other := openPG(t, dsn)
	other.SetMaxOpenConns(1)
	var pid int
	if err := other.QueryRow(`SELECT pg_backend_pid()`).Scan(&pid); err != nil {
		t.Fatal(err)
	}
	if missed, err := New(other).TryLock(ctx, 150*time.Millisecond); missed != nil || err != nil {
		t.Fatalf("two holders: %v", err)
	}
	var again int
	var idle string
	if err := other.QueryRow(`SELECT pg_backend_pid(), current_setting('idle_session_timeout')`).Scan(&again, &idle); err != nil {
		t.Fatal(err)
	}
	if again != pid || idle != "0" {
		t.Errorf("the missed try's session: pid %d then %d, idle_session_timeout %s", pid, again, idle)
	}
	l.Drop()
	waitFor(t, time.Second, "the lock let go", func() bool { return len(lockHolders(t, pool.DB)) == 0 })

	// A role that may not set the timeouts takes the lock, then fails: the
	// session is closed, and the lock with it.
	role := fmt.Sprintf("members_%d", time.Now().UnixNano())
	for _, q := range []string{
		`CREATE ROLE ` + role + ` LOGIN PASSWORD 'p'`,
		`REVOKE EXECUTE ON FUNCTION pg_catalog.set_config(text, text, boolean) FROM PUBLIC`,
	} {
		exec(t, pool.DB, q)
	}
	t.Cleanup(func() { _, _ = pool.Exec(`DROP ROLE IF EXISTS ` + role) })
	if l, err := New(openPG(t, dsn+" user="+role+" password=p")).TryLock(ctx, 150*time.Millisecond); l != nil || err == nil {
		t.Error("held without its timeouts")
	}
	waitFor(t, time.Second, "the lock let go", func() bool { return len(lockHolders(t, pool.DB)) == 0 })
}

// holdLock takes the members lock on r, or fails the test.
func holdLock(t *testing.T, r Repository) Lock {
	t.Helper()
	l, err := r.TryLock(context.Background(), time.Minute)
	if err != nil || l == nil {
		t.Fatalf("no lock: %v", err)
	}
	t.Cleanup(l.Drop)
	return l
}

func lists(t *testing.T, pool *flakyPool) []model.ClusterMemberListRow {
	t.Helper()
	rows, err := pool.Query(`SELECT epoch, members, effective_at FROM cluster_member_lists ORDER BY epoch`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []model.ClusterMemberListRow
	for rows.Next() {
		var (
			l model.ClusterMemberListRow
			b []byte
		)
		if err := rows.Scan(&l.Epoch, &b, &l.EffectiveAt); err != nil {
			t.Fatal(err)
		}
		if l.Members, err = DecodeMembers(b); err != nil {
			t.Fatal(err)
		}
		out = append(out, l)
	}
	return out
}

// Publish runs its function in a transaction on the lock's session: Newest,
// Live and Insert read and write there, a nil return commits and an error
// rolls back.
func TestPublish(t *testing.T) {
	pool, r := migrated(t)
	ctx := context.Background()
	l := holdLock(t, r)
	exec(t, pool.DB, `INSERT INTO cluster_instances (instance_id, upstream_addr, internal_addr, started_at, last_seen, draining) VALUES
('b', 'b:1', 'b:2', now(), now(), false),
('a', 'a:1', 'a:2', now(), now(), false),
('d', 'd:1', 'd:2', now(), now(), true),
('s', 's:1', 's:2', now(), now() - interval '1 hour', false)`)
	live := []model.ClusterStoredMember{{ID: "a", UpstreamAddr: "a:1", InternalAddr: "a:2"}, {ID: "b", UpstreamAddr: "b:1", InternalAddr: "b:2"}}

	// No list yet: Newest is nil, Live the live and not draining, by id.
	var epoch int64
	var effective time.Time
	err := l.Publish(ctx, func(tx PublishTx) error {
		newest, waiting, err := tx.Newest(ctx)
		if err != nil || newest != nil || waiting {
			t.Errorf("newest %s, waiting %v, %v", newest, waiting, err)
		}
		got, err := tx.Live(ctx, time.Minute)
		if err != nil || !slices.Equal(got, live) {
			t.Errorf("live %+v, %v", got, err)
		}
		epoch, effective, err = tx.Insert(ctx, got, 5*time.Second)
		return err
	})
	if err != nil || epoch != 1 {
		t.Fatalf("publish: epoch %d, %v", epoch, err)
	}
	stored := lists(t, pool)
	if len(stored) != 1 || !slices.Equal(stored[0].Members, live) || !stored[0].EffectiveAt.Equal(effective) {
		t.Errorf("stored %+v", stored)
	}
	var published time.Time
	if err := pool.QueryRow(`SELECT published_at FROM cluster_member_lists WHERE epoch = 1`).Scan(&published); err != nil || effective.Sub(published) != 5*time.Second {
		t.Errorf("in force %s after its publication, %v", effective.Sub(published), err)
	}

	// The newest waits; an error rolls the insert back.
	err = l.Publish(ctx, func(tx PublishTx) error {
		newest, waiting, err := tx.Newest(ctx)
		if err != nil || !waiting || string(newest) == "" {
			t.Errorf("newest %s, waiting %v, %v", newest, waiting, err)
		}
		if _, _, err := tx.Insert(ctx, live, 0); err != nil {
			t.Error(err)
		}
		return errFlaky
	})
	if !errors.Is(err, errFlaky) || len(lists(t, pool)) != 1 {
		t.Errorf("rolled back: %v, %d lists", err, len(lists(t, pool)))
	}

	// Each statement's failure.
	err = l.Publish(ctx, func(tx PublishTx) error {
		exec(t, pool.DB, `ALTER TABLE cluster_instances ALTER upstream_addr DROP NOT NULL`)
		exec(t, pool.DB, `INSERT INTO cluster_instances (instance_id, upstream_addr, internal_addr, started_at, last_seen) VALUES ('n', NULL, 'n:2', now(), now())`)
		if _, err := tx.Live(ctx, time.Minute); err == nil {
			t.Error("a NULL address scanned")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	exec(t, pool.DB, `DELETE FROM cluster_instances WHERE instance_id = 'n'`)
	exec(t, pool.DB, `ALTER TABLE cluster_member_lists RENAME TO cml`)
	err = l.Publish(ctx, func(tx PublishTx) error {
		if _, _, err := tx.Newest(ctx); err == nil {
			t.Error("a missing table read")
		}
		return nil
	})
	if err == nil {
		t.Error("committed an aborted transaction")
	}
	err = l.Publish(ctx, func(tx PublishTx) error {
		_, _, err := tx.Insert(ctx, live, 0)
		return err
	})
	if err == nil {
		t.Error("inserted into a missing table")
	}
	exec(t, pool.DB, `ALTER TABLE cml RENAME TO cluster_member_lists`)
	exec(t, pool.DB, `ALTER TABLE cluster_instances RENAME COLUMN upstream_addr TO up`)
	err = l.Publish(ctx, func(tx PublishTx) error {
		_, err := tx.Live(ctx, time.Minute)
		return err
	})
	if err == nil {
		t.Error("read a missing column")
	}
	exec(t, pool.DB, `ALTER TABLE cluster_instances RENAME COLUMN up TO upstream_addr`)

	// A transaction that cannot begin.
	done, cancel := context.WithCancel(ctx)
	cancel()
	if err := l.Publish(done, func(PublishTx) error { return nil }); err == nil {
		t.Error("began on an ended context")
	}
}

// Cleanup deletes the beats older than stale and the lists before the one
// in force, and nothing else; each delete refused is its error.
func TestCleanup(t *testing.T) {
	pool, r := migrated(t)
	ctx := context.Background()
	l := holdLock(t, r)
	exec(t, pool.DB, `INSERT INTO cluster_instances (instance_id, upstream_addr, internal_addr, started_at, last_seen) VALUES
('stale', 's:1', 's:2', now() - interval '1 hour', now() - interval '3 seconds'),
('quiet', 'q:1', 'q:2', now() - interval '1 hour', now() - interval '1 second')`)
	exec(t, pool.DB, `INSERT INTO cluster_member_lists (epoch, members, effective_at, published_at) VALUES
(1, '[]', now() - interval '20 seconds', now() - interval '25 seconds'),
(2, '[]', now() - interval '10 seconds', now() - interval '15 seconds'),
(3, '[]', now() - interval '1 second', now() - interval '6 seconds'),
(4, '[]', now() + interval '1 hour', now())`)
	if err := l.Cleanup(ctx, 2*time.Second); err != nil {
		t.Fatal(err)
	}
	var instances []string
	rows, err := pool.Query(`SELECT instance_id FROM cluster_instances ORDER BY instance_id`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var id string
		_ = rows.Scan(&id)
		instances = append(instances, id)
	}
	rows.Close()
	if !slices.Equal(instances, []string{"quiet"}) {
		t.Errorf("instances left %v", instances)
	}
	var epochs []int64
	for _, row := range lists(t, pool) {
		epochs = append(epochs, row.Epoch)
	}
	if !slices.Equal(epochs, []int64{3, 4}) {
		t.Errorf("lists left %v", epochs)
	}

	exec(t, pool.DB, `CREATE FUNCTION refuse() RETURNS trigger LANGUAGE plpgsql AS $$BEGIN RAISE EXCEPTION 'refused'; END$$`)
	for _, table := range []string{"cluster_instances", "cluster_member_lists"} {
		exec(t, pool.DB, `CREATE TRIGGER refuse BEFORE DELETE ON `+table+` FOR EACH STATEMENT EXECUTE FUNCTION refuse()`)
		if err := l.Cleanup(ctx, 2*time.Second); err == nil || !strings.Contains(err.Error(), "refused") {
			t.Errorf("%s: %v", table, err)
		}
		exec(t, pool.DB, `DROP TRIGGER refuse ON `+table)
	}
}

// Drop closes the session, which lets go of the lock.
func TestDrop(t *testing.T) {
	pool, r := migrated(t)
	l, err := r.TryLock(context.Background(), time.Minute)
	if err != nil || l == nil {
		t.Fatal(err)
	}
	if n := len(lockHolders(t, pool.DB)); n != 1 {
		t.Fatalf("%d holders", n)
	}
	l.Drop()
	waitFor(t, time.Second, "the lock let go", func() bool { return len(lockHolders(t, pool.DB)) == 0 })
}

// Instances lists every instance that beat within the live window, draining
// ones too, ordered by id, with the database's clock; none is an empty list.
func TestInstances(t *testing.T) {
	pool, r := migrated(t)
	ctx := context.Background()
	v, err := r.Instances(ctx, 3*time.Second)
	if err != nil || len(v.Instances) != 0 || v.Now.IsZero() {
		t.Fatalf("none: %+v, %v", v, err)
	}
	exec(t, pool.DB, `INSERT INTO cluster_instances (instance_id, upstream_addr, internal_addr, started_at, last_seen, draining) VALUES
('x2', 'x2:8080', 'x2:9090', now() - interval '1 hour', now() - interval '1 second', true),
('x1', 'x1:8080', 'x1:9090', now() - interval '2 hours', now(), false),
('x3', 'x3:8080', 'x3:9090', now() - interval '3 hours', now() - interval '1 minute', false)`)
	if v, err = r.Instances(ctx, 3*time.Second); err != nil {
		t.Fatal(err)
	}
	if len(v.Instances) != 2 {
		t.Fatalf("instances %+v", v.Instances)
	}
	x1, x2 := v.Instances[0], v.Instances[1]
	if x1.InstanceID != "x1" || x1.UpstreamAddr != "x1:8080" || x1.Draining || x2.InstanceID != "x2" || !x2.Draining {
		t.Errorf("instances %+v", v.Instances)
	}
	if d := v.Now.Sub(x1.StartedAt); d < 2*time.Hour || d > 2*time.Hour+time.Second {
		t.Errorf("x1 started %s ago", d)
	}
	if d := v.Now.Sub(x2.LastSeen); d < time.Second || d > 2*time.Second {
		t.Errorf("x2 last seen %s ago", d)
	}
	pool.failQuery.Store(true)
	if _, err := r.Instances(ctx, time.Second); err == nil {
		t.Error("a failed read answered")
	}
}
