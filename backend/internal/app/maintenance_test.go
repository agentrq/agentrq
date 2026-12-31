// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"gorm.io/gorm"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/internal/controller/maintenance"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/data/writepass"
	maintenancerepo "github.com/agentrq/agentrq/backend/internal/repository/maintenance"
	"github.com/agentrq/agentrq/backend/internal/service/config"
)

const maintenanceRoot = "root-token-of-this-test"

// busyItem is an add-on's row.
type busyItem struct {
	ID int64 `gorm:"primaryKey;autoIncrement:false"`
}

func (busyItem) TableName() string { return "addon_busy_items" }

// quietFor is how long a test watches the tables. AGENTRQ_TEST_QUIET_FOR, such
// as 3m, has it watch for longer than a test run should.
func quietFor(t *testing.T) time.Duration {
	if s := os.Getenv("AGENTRQ_TEST_QUIET_FOR"); s != "" {
		d, err := time.ParseDuration(s)
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	return 3 * time.Second
}

// content is every row of every table, by table.
func content(t *testing.T, db *gorm.DB) map[string]string {
	t.Helper()
	tables, err := db.Migrator().GetTables()
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, name := range tables {
		if strings.HasPrefix(name, "sqlite_") {
			continue
		}
		rows := []map[string]any{}
		if err := db.Table(name).Find(&rows).Error; err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		lines := make([]string, len(rows))
		for i, row := range rows {
			lines[i] = fmt.Sprint(row) // its keys are sorted
		}
		slices.Sort(lines)
		out[name] = strings.Join(lines, "\n")
	}
	return out
}

func changedTables(before, after map[string]string) (names []string) {
	for name, rows := range after {
		if before[name] != rows {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	return names
}

// person is somebody signed in to a.
type person struct {
	t      *testing.T
	a      *App
	header http.Header
}

func (p person) call(method, path string, body any) (int, http.Header, string) {
	b, _ := json.Marshal(body)
	r := httptest.NewRequest(method, "http://localhost"+path, bytes.NewReader(b))
	r.Header = p.header.Clone()
	w := httptest.NewRecorder()
	p.a.Handler().ServeHTTP(w, r)
	return w.Code, w.Result().Header, w.Body.String()
}

func signIn(t *testing.T, a *App, path string) person {
	t.Helper()
	p := person{t, a, http.Header{"Content-Type": {"application/json"}, "Accept": {"application/json, text/event-stream"}}}
	code, header, body := p.call(http.MethodPost, path, map[string]string{"rootToken": maintenanceRoot})
	if code != http.StatusOK {
		t.Fatalf("%s: %d %s", path, code, body)
	}
	for _, c := range (&http.Response{Header: header}).Cookies() {
		p.header.Add("Cookie", c.Name+"="+c.Value)
	}
	return p
}

func unthrottled(cfg *Config) {
	cfg.Auth.RootLoginEnabled, cfg.Auth.RootAccessToken = true, maintenanceRoot
	cfg.Ddos.Enabled, cfg.Ratelimit.Enabled = false, false
}

// turnedOn is an add-on's switch, as an admin sets it.
func turnedOn(t *testing.T, block string) func(*Config) {
	return func(cfg *Config) {
		svc, err := config.Overlay(cfg.ConfigSvc, map[string][]byte{block: []byte("enabled: true\n")})
		if err != nil {
			t.Fatal(err)
		}
		cfg.ConfigSvc = svc
	}
}

func (p person) status() (s struct {
	Phase   string
	Quiet   bool
	Servers []struct{ Drained bool }
}) {
	p.t.Helper()
	code, _, body := p.call(http.MethodGet, "/admin/v1/maintenance", nil)
	if err := json.Unmarshal([]byte(body), &s); err != nil || code != http.StatusOK {
		p.t.Fatalf("status: %d %s", code, body)
	}
	return s
}

func (p person) shut() {
	p.t.Helper()
	if code, _, body := p.call(http.MethodPost, "/admin/v1/maintenance/start", map[string]string{"message": "We move."}); code != http.StatusOK {
		p.t.Fatalf("start: %d %s", code, body)
	}
	inTime(p.t, "it is quiet", func() bool { return p.status().Quiet })
}

func inTime(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(30 * time.Second); !ok(); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("never: %s", what)
		}
	}
}

// Whole servers under the traffic of people, agents, jobs and an add-on:
// while maintenance lasts no row of any table changes, but by an admin.
func TestMaintenanceKeepsEveryTableAsItIs(t *testing.T) {
	shortMaintenance(t)
	for _, tc := range []struct {
		name    string
		servers int
		on      func(t *testing.T) []func(*Config)
	}{
		{"sqlite", 1, func(*testing.T) []func(*Config) { return []func(*Config){unthrottled} }},
		{"postgres", 1, func(t *testing.T) []func(*Config) {
			return []func(*Config){onPostgres(t, freshPostgres(t), sqliteOff), unthrottled}
		}},
		{"two servers on one postgres", 2, func(t *testing.T) []func(*Config) {
			return []func(*Config){onPostgres(t, freshPostgres(t), sqliteOff), unthrottled}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// The add-on writes on its own all the time, and pauses for nothing.
			var ctxOfAddOn atomic.Pointer[context.Context]
			withAddOns(t, addon.AddOn{Name: "busy", Block: "busy", Defaults: []byte("enabled: false\n"), Models: []any{&busyItem{}}, Sealed: &addon.Sealed{},
				Build: func(addon.Host) (addon.Parts, error) {
					return addon.Parts{Start: func(ctx context.Context) error { ctxOfAddOn.Store(&ctx); return nil }}, nil
				}})
			configure := append(tc.on(t), turnedOn(t, "busy"))
			var servers []*App
			var db *gorm.DB
			for i := range tc.servers {
				a := newTestApp(t, append(slices.Clone(configure), func(cfg *Config) {
					cfg.Idgen.Node = uint16(i + 1)
					if cfg.DB == nil {
						own, err := openMigratedDatabase(cfg.ConfigSvc)
						if err != nil {
							t.Fatal(err)
						}
						t.Cleanup(func() { own.Close(context.Background()) })
						cfg.DB = own
					}
					db = cfg.DB.Conn(context.Background())
				})...)
				servers = append(servers, a)
			}
			admin := signIn(t, servers[0], "/auth/admin/login")
			me := signIn(t, servers[0], "/api/v1/auth/root/login")
			_, _, body := me.call(http.MethodPost, "/api/v1/workspaces", map[string]any{"workspace": map[string]string{"name": "w"}})
			var ws struct{ Workspace struct{ ID string } }
			if err := json.Unmarshal([]byte(body), &ws); err != nil || ws.Workspace.ID == "" {
				t.Fatalf("a workspace: %s", body)
			}

			stop := make(chan struct{})
			var wg sync.WaitGroup
			var saved, refused, odd, jobs atomic.Int64
			for i := range 6 {
				p := signIn(t, servers[i%len(servers)], "/api/v1/auth/root/login")
				wg.Go(func() {
					for n := 0; ; n++ {
						select {
						case <-stop:
							return
						case <-time.After(5 * time.Millisecond):
						}
						code, header, body := 0, http.Header(nil), ""
						switch n % 3 {
						case 0:
							code, header, body = p.call(http.MethodPost, "/api/v1/workspaces/"+ws.Workspace.ID+"/tasks",
								map[string]any{"task": map[string]string{"title": "t", "body": "b", "createdBy": "human", "assignee": "agent", "status": "notstarted"}})
						case 1:
							code, header, body = p.call(http.MethodPost, "/api/v1/auth/root/login", map[string]string{"rootToken": maintenanceRoot})
						default:
							code, header, body = p.call(http.MethodPost, "/mcp/workspace", map[string]any{"jsonrpc": "2.0", "id": n, "method": "initialize"})
						}
						switch {
						case code/100 == 2:
							saved.Add(1)
						case code == http.StatusServiceUnavailable && header.Get("Retry-After") != "" && strings.Contains(body, `"reason":"maintenance"`):
							refused.Add(1)
						case code != http.StatusUnauthorized && code != http.StatusTooManyRequests && code != http.StatusBadRequest:
							odd.Add(1)
							t.Errorf("%d %s", code, body)
						}
					}
				})
			}
			// A job that asks for nothing, as an add-on from before it does.
			wg.Go(func() {
				ctx, cancel := context.WithCancel(*ctxOfAddOn.Load())
				go func() { <-stop; cancel() }()
				for id := int64(1); ctx.Err() == nil; id++ {
					if err := db.WithContext(ctx).Create(&busyItem{ID: id}).Error; err == nil {
						jobs.Add(1)
					} else if ctx.Err() == nil {
						t.Errorf("a job's write failed, where it had to wait: %v", err)
					}
					time.Sleep(time.Millisecond)
				}
			})
			inTime(t, "traffic", func() bool { return saved.Load() > 20 && jobs.Load() > 20 })

			admin.shut()
			if n := len(admin.status().Servers); n != tc.servers {
				t.Errorf("%d servers answered", n)
			}
			before, asked := content(t, db), refused.Load()
			if len(before) < 60 {
				t.Fatalf("only %d tables", len(before))
			}
			// What passes the server is refused by the database itself.
			request, _ := writepass.WithRequest(t.Context())
			if err := db.WithContext(context.Background()).Session(&gorm.Session{}).WithContext(request).
				Model(&model.Workspace{}).Where("1 = 1").UpdateColumn("name", "x").Error; !errors.Is(err, entity.ErrMaintenance) {
				t.Errorf("a request's write: %v", err)
			}
			time.Sleep(quietFor(t))
			if changed := changedTables(before, content(t, db)); len(changed) != 0 {
				t.Errorf("changed in maintenance: %v", changed)
			}
			if refused.Load() == asked {
				t.Error("nobody asked meanwhile")
			}
			if code, _, body := admin.call(http.MethodPut, "/admin/v1/maintenance", map[string]string{"message": "Longer."}); code != http.StatusOK {
				t.Errorf("an admin's change: %d %s", code, body)
			}
			if changed := changedTables(before, content(t, db)); !slices.Equal(changed, []string{"_server_maintenance"}) {
				t.Errorf("an admin's change wrote %v", changed)
			}

			was, had := saved.Load(), jobs.Load()
			if code, _, body := admin.call(http.MethodPost, "/admin/v1/maintenance/end", nil); code != http.StatusOK {
				t.Fatalf("end: %d %s", code, body)
			}
			inTime(t, "everything goes on", func() bool { return saved.Load() > was+20 && jobs.Load() > had+20 })
			close(stop)
			wg.Wait()
		})
	}
}

// A server that starts in maintenance is in it from the first moment, with
// what its start would write left for the end; so is a cluster's first, on
// the database a server alone was switched off on. A server of another
// release does not start.
func TestAServerStartsInMaintenance(t *testing.T) {
	shortMaintenance(t)
	dsn := freshPostgres(t)
	var guarded *gorm.DB
	var svc config.Service
	alone := newTestApp(t, onPostgres(t, dsn, sqliteOff), unthrottled, func(cfg *Config) { guarded, svc = cfg.DB.Conn(context.Background()), cfg.ConfigSvc })
	signIn(t, alone, "/auth/admin/login").shut()

	started, stopped := make(chan struct{}, 1), make(chan struct{}, 1)
	withAddOns(t, addon.AddOn{Name: "late", Block: "late", Defaults: []byte("enabled: false\n"), Sealed: &addon.Sealed{},
		Build: func(h addon.Host) (addon.Parts, error) {
			// As one that follows an account's new id: again, and for nothing.
			if err := h.DB(context.Background()).Exec("UPDATE workspaces SET user_id = 1 WHERE user_id = 987654").Error; err != nil {
				return addon.Parts{}, err
			}
			return addon.Parts{
				// First turned on now: its action has no id yet.
				WorkspaceTools: []addon.Tool{probeTool("late")},
				Start:          func(context.Context) error { started <- struct{}{}; return nil },
				Stop:           func(context.Context) error { stopped <- struct{}{}; return nil },
			}, nil
		}})
	db := openPostgres(t, dsn)
	before := content(t, db)
	a := newTestApp(t, clusterOnPostgres(t, dsn, freeAddr(t)), unthrottled, turnedOn(t, "late"))
	inTime(t, "the cluster keeps itself alive", func() bool { return !a.cluster.accounts.Fenced() })
	if changed := changedTables(before, content(t, db)); slices.ContainsFunc(changed, func(name string) bool {
		return !slices.Contains(maintenancerepo.Open, name) && name != "telemetry_addon_actions"
	}) {
		t.Errorf("a start wrote %v", changed)
	}
	if !a.maintenance.Now().Active() || len(started) != 0 {
		t.Errorf("in maintenance: %v, the add-on started: %v", a.maintenance.Now().Active(), len(started) != 0)
	}

	other := guarded.WithContext(writepass.WithAdmin(t.Context())).Model(&model.ServerMaintenance{}).Where("id = 1")
	var release string
	if err := errors.Join(other.Session(&gorm.Session{}).Pluck("release", &release).Error, other.Session(&gorm.Session{}).UpdateColumn("release", "v0.0.1").Error); err != nil {
		t.Fatal(err)
	}
	if _, err := openMigratedDatabase(svc); err == nil || !strings.Contains(err.Error(), "agentrq maintenance off") {
		t.Errorf("another release: %v", err)
	}
	if code, _, body := signIn(t, a, "/auth/admin/login").call(http.MethodPost, "/admin/v1/maintenance/end", nil); code != http.StatusOK {
		t.Fatalf("end: %d %s", code, body)
	}
	select {
	case <-started:
	case <-time.After(10 * time.Second):
		t.Fatal("the add-on never started")
	}
	inTime(t, "the first server goes on", func() bool { return !alone.maintenance.Now().Active() })
	if code, _, body := signIn(t, alone, "/api/v1/auth/root/login").call(http.MethodGet, "/api/v1/workspaces", nil); code != http.StatusOK {
		t.Errorf("after: %d %s", code, body)
	}
}

// A server stopped in maintenance stops at once, with an add-on it never
// started left alone.
func TestAServerStopsInMaintenance(t *testing.T) {
	shortMaintenance(t)
	stops := 0
	built := []builtAddOn{{name: "none"}, {name: "a", parts: addon.Parts{Stop: func(context.Context) error { stops++; return nil }}}}
	built[1].parts.Start = func(context.Context) error { return errors.New("no") }
	a := newTestApp(t, unthrottled)
	ctx := writepass.WithRounds(context.Background(), a.maintenance)
	admin := signIn(t, a, "/auth/admin/login")
	admin.shut()

	left := make(chan struct{}, 1)
	if err := afterMaintenance(ctx, a.maintenance, func() error { left <- struct{}{}; return errors.New("no") })(); err != nil {
		t.Errorf("a step left for later: %v", err)
	}
	started := make(chan struct{})
	complete := maintenance.UntilStarted(a.maintenance, started)
	later := startAddOnsLater(ctx, a.maintenance, built, started)
	short, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancel()
	if err := later[1].parts.Stop(short); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("stopped before it is known whether it started: %v", err)
	}
	if err := a.maintenance.End(t.Context()); err != nil {
		t.Fatal(err)
	}
	complete.Wait(t.Context())
	if complete.Now().Active() {
		t.Error("it lasts though the add-ons had their turn")
	}
	<-left
	if err := later[1].parts.Stop(t.Context()); err != nil || stops != 0 {
		t.Errorf("an add-on that did not start was stopped: %v, %d", err, stops)
	}
	admin.shut()
	later = startAddOnsLater(ctx, a.maintenance, built, make(chan struct{}))
	began := time.Now()
	a.maintenance.Stop()
	if err := later[1].parts.Stop(t.Context()); err != nil || stops != 0 || time.Since(began) > time.Second {
		t.Errorf("%v, %d stops, after %s", err, stops, time.Since(began))
	}
	if afterMaintenance(t.Context(), a.maintenance, nil) != nil {
		t.Error("a step where there is none")
	}
	var none lateLinks
	none.close()
	none.flush()
	if !none.idle() {
		t.Error("a server not built yet has work left")
	}
}
