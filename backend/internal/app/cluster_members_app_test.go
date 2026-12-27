// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/internal/controller/clustermembers"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	membersrepo "github.com/agentrq/agentrq/backend/internal/repository/clustermembers"
	"github.com/agentrq/agentrq/backend/internal/service/clusterauth"
	"github.com/agentrq/agentrq/backend/internal/service/config"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

// sqliteOff leaves Postgres the only database.
var sqliteOff = map[string][]byte{"sqlite": []byte(`{"enabled":false}`)}

// clusterOnPostgres is cluster mode on dsn's database.
func clusterOnPostgres(t *testing.T, dsn, addr string) func(*Config) {
	return func(cfg *Config) {
		onPostgres(t, dsn, sqliteOff)(cfg)
		db := cfg.DB
		clusterOn(t, addr)(cfg)
		cfg.DB = db
	}
}

// internalCall sends a signed call, or an unsigned one with no signer, to
// the internal listener at addr.
func internalCall(t *testing.T, signer clusterauth.Service, addr, method, path, account string, body []byte) (int, string) {
	t.Helper()
	req, _ := http.NewRequest(method, "http://"+addr+path, strings.NewReader(string(body)))
	if signer != nil {
		req.Header = signer.Sign(context.Background(), method, path, account, body)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	out, _ := io.ReadAll(res.Body)
	return res.StatusCode, string(out)
}

// In cluster mode on Postgres, an instance starts fenced, serves once a
// list in force names it, answers the list to the cluster proxy, and
// fences again when a list in force leaves it out: its owned set empties,
// and it serves no request the proxy stamped with an account.
func TestClusterMembersInTheApp(t *testing.T) {
	dsn := freshPostgres(t)
	a := newTestApp(t, clusterOnPostgres(t, dsn, freeAddr(t)))
	n := a.cluster
	if n == nil || n.members == nil {
		t.Fatal("no membership in cluster mode on Postgres")
	}
	addr := n.listener.Addr().String()
	waitMembers(t, 5*time.Second, "the internal listener", func() bool { return listening(addr) })
	signer := clusterauth.New(clusterauth.Params{Secret: testClusterSecret, From: "proxy:0"})
	account, _ := strconv.ParseInt(testClusterAccount, 10, 64)
	// stamped is the status of a public request the proxy stamped with the
	// account, as the record wrap answers it.
	stamped := func() (int, string) {
		t.Helper()
		r := httptest.NewRequest(http.MethodGet, "/api/v1/workspaces", nil)
		r.RemoteAddr = "127.0.0.1:40000"
		r.Header.Set(clusterauth.HeaderAccount, testClusterAccount)
		w := httptest.NewRecorder()
		n.record(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })).ServeHTTP(w, r)
		return w.Code, w.Body.String()
	}

	// Fenced from the start: nothing recorded, no event applied.
	if !n.accounts.Fenced() {
		t.Fatal("a new instance serves before a list names it")
	}
	n.owned.Record(account)
	if n.owned.Owns(account) {
		t.Error("a fenced instance recorded an account")
	}
	if code, body := stamped(); code != http.StatusServiceUnavailable || body != `{"error":"cluster_fenced"}` {
		t.Errorf("a stamped request while fenced = %d %s", code, body)
	}

	// Listed and in force, it serves.
	waitMembers(t, 9*time.Second, "serving", func() bool { return !n.accounts.Fenced() })
	code, body := internalCall(t, signer, addr, http.MethodGet, "/internal/v1/members", "", nil)
	var got struct {
		Now     time.Time `json:"now"`
		Current struct {
			Epoch       int64     `json:"epoch"`
			EffectiveAt time.Time `json:"effectiveAt"`
			Members     []struct {
				ID, UpstreamAddr, InternalAddr string
			} `json:"members"`
		} `json:"current"`
		Next *json.RawMessage `json:"next"`
	}
	if err := json.Unmarshal([]byte(body), &got); err != nil || code != http.StatusOK {
		t.Fatalf("members = %d %s", code, body)
	}
	if got.Current.Epoch != 1 || len(got.Current.Members) != 1 || got.Current.Members[0].ID != "agentrq-0" ||
		got.Current.Members[0].UpstreamAddr != "127.0.0.1:8080" || got.Current.Members[0].InternalAddr != addr ||
		got.Next != nil || got.Current.EffectiveAt.After(got.Now) {
		t.Errorf("members = %s", body)
	}
	if code, _ := internalCall(t, nil, addr, http.MethodGet, "/internal/v1/members", "", nil); code != http.StatusBadRequest {
		t.Errorf("unsigned members = %d", code)
	}
	other := clusterauth.New(clusterauth.Params{Secret: testClusterSecret + "-not-it", From: "proxy:0"})
	if code, _ := internalCall(t, other, addr, http.MethodGet, "/internal/v1/members", "", nil); code != http.StatusUnauthorized {
		t.Errorf("wrongly signed members = %d", code)
	}
	if code, _ := stamped(); code != http.StatusNoContent || !n.owned.Owns(account) {
		t.Fatalf("a serving instance: stamped request %d, owns %v", code, n.owned.Owns(account))
	}

	// A list in force without it: fenced within a tick.
	pool, err := openPostgres(t, dsn).DB()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(`INSERT INTO cluster_member_lists (epoch, members, effective_at, published_at)
VALUES (1000, '[{"id": "elsewhere", "upstreamAddr": "e:1", "internalAddr": "e:2"}]', now(), now())`); err != nil {
		t.Fatal(err)
	}
	waitMembers(t, 2*time.Second, "fenced", func() bool { return n.accounts.Fenced() })
	if n.owned.Owns(account) || n.owned.Len() != 0 {
		t.Error("a fenced instance still owns its account")
	}
	if code, _ := stamped(); code != http.StatusServiceUnavailable || n.owned.Owns(account) {
		t.Errorf("a stamped request once fenced = %d", code)
	}
	if got := clusterMetric(a, "agentrq_cluster_fences_total", `reason="`+clustermembers.FenceNotListed+`"`); got != 1 {
		t.Errorf("fences{not_listed} = %v", got)
	}
	// Its accounts' held state is let go of in the background.
	time.Sleep(200 * time.Millisecond)

	// Draining, as at SIGTERM, is in its row at once.
	n.drain(context.Background())
	var draining bool
	if err := pool.QueryRow(`SELECT draining FROM cluster_instances WHERE instance_id = 'agentrq-0'`).Scan(&draining); err != nil || !draining {
		t.Errorf("draining = %v, %v", draining, err)
	}
}

// Off, the app on Postgres keeps no live list: no table, no node.
func TestClusterMembersOffTouchesNothing(t *testing.T) {
	dsn := freshPostgres(t)
	a := newTestApp(t, onPostgres(t, dsn, sqliteOff))
	if a.cluster != nil {
		t.Fatal("cluster mode off built a node")
	}
	pool, err := openPostgres(t, dsn).DB()
	if err != nil {
		t.Fatal(err)
	}
	for _, table := range []string{"cluster_instances", "cluster_member_lists"} {
		var found sql.NullString
		if err := pool.QueryRow(`SELECT to_regclass($1)::text`, table).Scan(&found); err != nil || found.Valid {
			t.Errorf("%s: %v, %v", table, found, err)
		}
	}
}

// A start that cannot create the membership tables stops.
func TestClusterMembersTablesRefusedStopsTheStart(t *testing.T) {
	dsn := freshPostgres(t)
	admin, err := openPostgres(t, dsn).DB()
	if err != nil {
		t.Fatal(err)
	}
	role := "members_" + strconv.FormatInt(time.Now().UnixNano(), 10)
	t.Cleanup(func() {
		_, _ = admin.Exec(`DROP OWNED BY ` + role)
		_, _ = admin.Exec(`DROP ROLE IF EXISTS ` + role)
	})
	cfg := testConfig(t, func(cfg *Config) {
		// Migrated by the owner; run by a role that may not create tables.
		onPostgres(t, dsn, sqliteOff)(cfg)
		// Cluster mode's other tables exist, so only membership's are refused.
		if err := migrateClusterSchema(openPostgres(t, dsn)); err != nil {
			t.Fatal(err)
		}
		for _, q := range []string{
			`CREATE ROLE ` + role + ` LOGIN PASSWORD 'members'`,
			`GRANT ALL ON ALL TABLES IN SCHEMA public TO ` + role,
			`GRANT ALL ON ALL SEQUENCES IN SCHEMA public TO ` + role,
			`REVOKE CREATE ON SCHEMA public FROM PUBLIC`,
		} {
			if _, err := admin.Exec(q); err != nil {
				t.Fatalf("%s: %v", q, err)
			}
		}
		svc, err := config.Overlay(cfg.ConfigSvc, map[string][]byte{
			"postgres": []byte(`{"enabled":true,"dsn":` + strconv.Quote(dsn+" user="+role+" password=members") + `}`),
			"sqlite":   []byte(`{"enabled":false}`),
		})
		if err != nil {
			t.Fatal(err)
		}
		db, err := openDatabase(svc)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { db.Close(context.Background()) })
		clusterOn(t, freeAddr(t))(cfg)
		cfg.DB = db
	})
	if _, err := New(cfg); err == nil || !strings.Contains(err.Error(), "membership tables") {
		t.Fatalf("New = %v, want the tables refused", err)
	}
}

// invalidPool is a Postgres database without a pool.
type invalidPool struct{}

func (invalidPool) Conn(context.Context) *gorm.DB {
	return &gorm.DB{Config: &gorm.Config{Dialector: postgres.New(postgres.Config{DSN: "host=nowhere"})}}
}

func (invalidPool) Close(context.Context) {}

// Joining fails on a database with no pool, or whose tables cannot be made.
func TestClusterMembersJoinFailures(t *testing.T) {
	n := &clusterNode{metrics: newClusterMetrics(nil), instanceID: "a"}
	if err := joinClusterMembers(context.Background(), n, invalidPool{}, invalidPool{}, ClusterConfig{}); err == nil || !strings.Contains(err.Error(), "membership pool") {
		t.Errorf("no pool: %v", err)
	}
	if err := joinClusterMembers(context.Background(), n, gormConn{openPostgresNamed(t)}, invalidPool{}, ClusterConfig{}); err == nil || !strings.Contains(err.Error(), "membership pool") {
		t.Errorf("no pool for the beats: %v", err)
	}
	// A database no one answers on.
	unreachable, err := sql.Open("pgx", "host=127.0.0.1 port=1 user=x dbname=x sslmode=disable connect_timeout=1")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { unreachable.Close() })
	if err := n.joinMembers(context.Background(), membersrepo.New(unreachable), "a:1", "a:2", clustermembers.Timings{}); err == nil || n.members != nil {
		t.Errorf("no database: %v", err)
	}
	// Without membership a node drains nothing.
	n.drain(context.Background())
}

// The membership tables are made under the lock migrations take, so a
// start never migrates and creates them at once.
func TestClusterMembersTablesUseTheMigrationLock(t *testing.T) {
	if membersrepo.MigrationLockKey != migrationLockKey {
		t.Errorf("the members tables lock %d, migrations %d", membersrepo.MigrationLockKey, migrationLockKey)
	}
}

// The accounts whose id was reset, as the database records them, are named
// to the cluster proxy from the start, before any list is in force.
func TestClusterMembersNamesTheMovedAccounts(t *testing.T) {
	dsn := freshPostgres(t)
	db := openPostgres(t, dsn)
	if err := db.AutoMigrate(&model.AccountIDReset{}); err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&model.AccountIDReset{OldID: formerRoot, NewID: 1, ResetAt: time.Now()}).Error; err != nil {
		t.Fatal(err)
	}
	a := newTestApp(t, clusterOnPostgres(t, dsn, freeAddr(t)))
	addr := a.cluster.listener.Addr().String()
	waitMembers(t, 5*time.Second, "the internal listener", func() bool { return listening(addr) })
	signer := clusterauth.New(clusterauth.Params{Secret: testClusterSecret, From: "proxy:0"})
	want := `"formerAccounts":[{"former":"` + strconv.FormatInt(formerRoot, 10) + `","account":"1"}]`
	if code, body := internalCall(t, signer, addr, http.MethodGet, "/internal/v1/members", "", nil); code != http.StatusOK || !strings.Contains(body, want) {
		t.Errorf("members = %d %s", code, body)
	}
}
