// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"bytes"
	"context"
	"io"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"github.com/agentrq/agentrq/backend/internal/controller/acpv1"
	"github.com/agentrq/agentrq/backend/internal/controller/machine"
	"github.com/agentrq/agentrq/backend/internal/controller/maintenance"
	"github.com/agentrq/agentrq/backend/internal/controller/sitetools"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	maintenancerepo "github.com/agentrq/agentrq/backend/internal/repository/maintenance"
	"github.com/agentrq/agentrq/backend/internal/service/eventbus"
	"github.com/agentrq/agentrq/backend/internal/service/memq"
	"github.com/agentrq/agentrq/daemon/wire"
)

// openedDB is a database the test opened itself.
type openedDB struct{ db *gorm.DB }

func (o openedDB) Conn(context.Context) *gorm.DB { return o.db }
func (o openedDB) Close(context.Context) {
	if pool, err := o.db.DB(); err == nil {
		_ = pool.Close()
	}
}

// The command works with no server running, and leaves the database as it
// found it.
func TestMaintenanceCommand(t *testing.T) {
	shortMaintenance(t)
	for name, use := range configDatabases(t) {
		t.Run(name, func(t *testing.T) {
			setConfigEnv(t)
			use(t)
			c := bundledConfig(t)
			run := func(args ...string) (string, error) {
				var out bytes.Buffer
				err := Maintenance(context.Background(), c, args, &out)
				return out.String(), err
			}
			if out, err := run("status"); err != nil || out != "Maintenance mode is off.\n" {
				t.Fatalf("before the first start: %q, %v", out, err)
			}
			db, err := openMigratedDatabase(c)
			if err != nil {
				t.Fatal(err)
			}
			db.Close(context.Background())
			for _, args := range [][]string{nil, {"what"}, {"on", "x"}, {"on", "--until", "soon"}, {"on", "--nope"}, {"off"}} {
				if out, err := run(args...); err == nil {
					t.Errorf("%v: %q, want it refused", args, out)
				}
			}
			if out, err := run("on", "-h"); err != nil || !strings.Contains(out, "-until") {
				t.Errorf("help: %q, %v", out, err)
			}
			out, err := run("on", "--message", "We move.", "--until", "2026-01-02T03:04:05Z")
			if err != nil || !strings.Contains(out, "is quiet") || !strings.Contains(out, "cluster_instances, cluster_node_leases, cluster_member_lists, cluster_notices") {
				t.Fatalf("on: %q, %v", out, err)
			}
			if out, err := run("status"); err != nil || !strings.Contains(out, "is quiet") || !strings.Contains(out, "2026-01-02T03:04:05Z") || !strings.Contains(out, "We move.") {
				t.Errorf("status: %q, %v", out, err)
			}
			if _, err := run("on"); err == nil {
				t.Error("switched on twice")
			}
			if out, err := run("off"); err != nil || !strings.Contains(out, "is off") {
				t.Errorf("off: %q, %v", out, err)
			}
			if out, _ := run("status"); out != "Maintenance mode is off.\n" {
				t.Errorf("after: %q", out)
			}
			ctx, cancel := context.WithCancel(context.Background())
			cancel()
			if err := Maintenance(ctx, c, []string{"on"}, &bytes.Buffer{}); err == nil {
				t.Error("a command stopped at once said it was quiet")
			}
		})
	}
}

// shortMaintenance has it settle at once, for a test.
func shortMaintenance(t *testing.T) {
	was := maintenanceTimes
	maintenanceTimes.Poll, maintenanceTimes.Settle, maintenanceTimes.GuardEvery = 20*time.Millisecond, 100*time.Millisecond, 50*time.Millisecond
	t.Cleanup(func() { maintenanceTimes = was })
}

// The command waits for a write still open, naming its table, and says so
// when somebody ends maintenance meanwhile.
func TestTheCommandWaits(t *testing.T) {
	shortMaintenance(t)
	setConfigEnv(t)
	dsn := freshPostgres(t)
	guarded := openedDB{openPostgres(t, dsn)}
	if err := guarded.db.AutoMigrate(&model.ServerMaintenance{}, &model.ServerMaintenanceInstance{}, &busyItem{}); err != nil {
		t.Fatal(err)
	}
	open := openPostgres(t, dsn).Begin()
	if err := open.Create(&busyItem{ID: 1}).Error; err != nil {
		t.Fatal(err)
	}
	defer open.Rollback()
	said := make(chan string, 8)
	done := make(chan error, 1)
	go func() {
		done <- command(guarded, "on", tellOf(said))
	}()
	for line := range said {
		if strings.Contains(line, "still open") {
			if !strings.Contains(line, "addon_busy_items") {
				t.Errorf("it names another table: %q", line)
			}
			break
		}
	}
	if err := command(guarded, "off", io.Discard); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err == nil || !strings.Contains(err.Error(), "off meanwhile") {
		t.Errorf("got %v", err)
	}
}

// command runs one on a database of the test's own.
func command(db openedDB, what string, out io.Writer) error {
	p := maintenanceTimes
	p.Repository, p.Release = maintenancerepo.New(db), "v1"
	return maintenance.Command(context.Background(), p, what, "", nil, out)
}

type tellOf chan string

func (c tellOf) Write(b []byte) (int, error) { c <- string(b); return len(b), nil }

func TestTheCommandWithNoDatabase(t *testing.T) {
	setConfigEnv(t)
	t.Setenv("AGENTRQ_SQLITE_DSN", t.TempDir())
	c := bundledConfig(t)
	if err := Maintenance(t.Context(), c, []string{"status"}, io.Discard); err == nil {
		t.Error("a folder passed for a database")
	}
	t.Setenv("AGENTRQ_SQLITE_ENABLED", "false")
	if err := Maintenance(t.Context(), bundledConfig(t), []string{"status"}, io.Discard); err == nil {
		t.Error("no database at all went unsaid")
	}
	gone, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	db := openedDB{gone}
	db.Close(t.Context())
	for _, what := range []string{"status", "on", "off", "other"} {
		if err := command(db, what, io.Discard); err == nil {
			t.Errorf("%s with the database gone", what)
		}
	}
	if _, err := newMaintenance(t.Context(), db, c, &lateLinks{}); err == nil {
		t.Error("a server started, not knowing whether it is in maintenance")
	}
}

// closedConn counts how often it was closed.
type closedConn struct{ atomic.Int64 }

func (c *closedConn) Send(wire.Frame) error { return nil }
func (c *closedConn) Close() error          { c.Add(1); return nil }

// As maintenance begins, a machine's socket is closed, and a Slack request
// still worked on keeps it from being quiet.
func TestWhatThisServerClosesAndWaitsFor(t *testing.T) {
	machines, conn := machine.NewRegistry("a"), &closedConn{}
	machines.Add(7, conn)
	var slack sync.WaitGroup
	mail := &busyMail{}
	var l lateLinks
	l.set(maintenanceLinks{machines: machines, terminals: machine.NewRelay(machines), browsers: sitetools.NewHub("a", nil),
		acp: acpv1.NewHub(), bus: eventbus.New(), mail: mail, slack: &slack})
	if l.close(); conn.Load() != 1 || len(machines.Machines()) != 0 {
		t.Errorf("closed %d times", conn.Load())
	}
	slack.Add(1)
	if l.idle() {
		t.Error("idle with a Slack request under way")
	}
	slack.Done()
	if !l.idle() {
		t.Error("not idle with nothing left")
	}
	if mail.busy = true; l.idle() {
		t.Error("idle with an email to send")
	}
}

type busyMail struct {
	memq.Service
	busy bool
}

func (m *busyMail) Idle() bool { return !m.busy }
