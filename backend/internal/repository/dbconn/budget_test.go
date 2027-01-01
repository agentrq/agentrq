// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package dbconn

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/agentrq/agentrq/backend/internal/repository/budget"
)

// The slow queries take far longer than soon on each database.
const (
	slowOnSQLite   = "WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < 500000) SELECT COUNT(*) FROM n"
	slowOnPostgres = "SELECT 1 FROM pg_sleep(20)"

	soon, late = 20 * time.Millisecond, time.Minute
)

// Only a query that its own budget stopped is planned. Every other that ends
// early is an error, and reported unless its caller cancelled it: each driver
// says so in its own words, so real queries are stopped here.
func TestBudget(t *testing.T) {
	for name, open := range map[string]func(t *testing.T) (*gorm.DB, string){
		"sqlite": func(t *testing.T) (*gorm.DB, string) {
			return opened(t, sqlite.Open(filepath.Join(t.TempDir(), "budget.db"))), slowOnSQLite
		},
		"postgres": func(t *testing.T) (*gorm.DB, string) {
			server := os.Getenv("AGENTRQ_TEST_POSTGRES_DSN")
			if server == "" {
				t.Skip("AGENTRQ_TEST_POSTGRES_DSN is not set")
			}
			return opened(t, postgres.Open(server)), slowOnPostgres
		},
	} {
		t.Run(name, func(t *testing.T) {
			db, slow := open(t)
			for _, c := range []struct {
				name     string
				ctx      func(ctx context.Context) (context.Context, context.CancelFunc)
				level    string
				reported int
			}{
				{"its budget is up", func(ctx context.Context) (context.Context, context.CancelFunc) {
					return budget.With(ctx, soon)
				}, "warn", 0},
				{"its budget is up before an outer deadline", func(ctx context.Context) (context.Context, context.CancelFunc) {
					ctx, end := context.WithTimeout(ctx, late)
					ctx, cancel := budget.With(ctx, soon)
					return ctx, func() { cancel(); end() }
				}, "warn", 0},
				{"an outer deadline is up before its budget", func(ctx context.Context) (context.Context, context.CancelFunc) {
					ctx, end := context.WithTimeout(ctx, soon)
					ctx, cancel := budget.With(ctx, late)
					return ctx, func() { cancel(); end() }
				}, "error", 1},
				{"a deadline of its own is up before its budget", func(ctx context.Context) (context.Context, context.CancelFunc) {
					ctx, end := budget.With(ctx, late)
					ctx, cancel := context.WithTimeout(ctx, soon)
					return ctx, func() { cancel(); end() }
				}, "error", 1},
				{"a deadline, and no budget", func(ctx context.Context) (context.Context, context.CancelFunc) {
					return context.WithTimeout(ctx, soon)
				}, "error", 1},
				{"cancelled within its budget", func(ctx context.Context) (context.Context, context.CancelFunc) {
					ctx, end := context.WithCancel(ctx)
					time.AfterFunc(soon, end)
					ctx, cancel := budget.With(ctx, late)
					return ctx, func() { cancel(); end() }
				}, "error", 0},
			} {
				t.Run(c.name, func(t *testing.T) {
					buf, transport := captureLog(t), withSentry(t)
					ctx, cancel := c.ctx(t.Context())
					defer cancel()
					var n int64
					if err := db.WithContext(ctx).Raw(slow).Scan(&n).Error; err == nil {
						t.Fatal("the query was not stopped")
					}
					if got := buf.String(); strings.Count(got, "\n") != 1 || !strings.Contains(got, `"level":"`+c.level+`"`) {
						t.Errorf("logged %q, want one line at %s", got, c.level)
					}
					if got := len(transport.Events()); got != c.reported {
						t.Errorf("%d events reported, want %d", got, c.reported)
					}
				})
			}
		})
	}
}

func opened(t *testing.T, d gorm.Dialector) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(d, GormConfig())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if pool, err := db.DB(); err == nil {
			_ = pool.Close()
		}
	})
	return db
}

// A query that fails by itself is a fault, also when its budget is up by the
// time that is logged.
func TestBudgetHidesNoOtherFailure(t *testing.T) {
	buf, transport := captureLog(t), withSentry(t)
	ctx, cancel := budget.With(t.Context(), 0)
	defer cancel()
	Logger.Trace(ctx, time.Now(), query, errors.New("no such column: nmae"))
	if got := buf.String(); !strings.Contains(got, `"level":"error"`) || len(transport.Events()) != 1 {
		t.Errorf("%d events reported, logged %q", len(transport.Events()), got)
	}
	buf.Reset()
	Logger.LogMode(logger.Error).Trace(ctx, time.Now(), query, context.DeadlineExceeded)
	if buf.Len() != 0 || len(transport.Events()) != 1 {
		t.Errorf("with errors only, %d events reported, logged %q", len(transport.Events()), buf.String())
	}
}
