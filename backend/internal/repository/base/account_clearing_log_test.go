// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/rs/zerolog"
	zlog "github.com/rs/zerolog/log"
	"gorm.io/gorm"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/dbconn"
)

// errorsLogged are the lines logged at error level, from now on.
func errorsLogged(t *testing.T) func() []string {
	t.Helper()
	var buf bytes.Buffer
	old := zlog.Logger
	zlog.Logger = zerolog.New(&buf)
	t.Cleanup(func() { zlog.Logger = old })
	return func() (out []string) {
		for _, line := range strings.Split(buf.String(), "\n") {
			if strings.Contains(line, `"level":"error"`) {
				out = append(out, line)
			}
		}
		buf.Reset()
		return out
	}
}

// A clash with another write is tried again and is no error; giving up is.
func TestClearingAgainIsNoError(t *testing.T) {
	forEachKept(t, func(t *testing.T, db *gorm.DB, _ Repository) {
		ctx := context.Background()
		seedTwo(t, db)
		r := keptByAddOn(t, db.Session(&gorm.Session{Logger: dbconn.Logger}))
		var clashes int
		var with error
		if err := db.Callback().Delete().After("gorm:delete").Register("test:clash", func(tx *gorm.DB) {
			if !tx.DryRun && clashes > 0 {
				clashes--
				_ = tx.AddError(with)
			}
		}); err != nil {
			t.Fatal(err)
		}
		logged := errorsLogged(t)
		serialization := &pgconn.PgError{Code: "40001", Message: "could not serialize access due to concurrent update"}

		for _, c := range []struct {
			name    string
			clashes int
			with    error
			fails   bool
			errors  int
		}{
			{"once", 1, serialization, false, 0},
			{"until the last attempt", clearAttempts - 1, serialization, false, 0},
			{"every attempt", clearAttempts, serialization, true, 1},
			{"a deadlock", 1, &pgconn.PgError{Code: "40P01"}, false, 0},
			// Tried again too, and still an error: it is no clash.
			{"a broken reference", 1, gorm.ErrForeignKeyViolated, false, 1},
			{"another fault", 1, errors.New("broken"), true, 1},
		} {
			clashes, with = c.clashes, c.with
			_, err := r.EmptyAccount(ctx, delUser, dbT0, due)
			if (err != nil) != c.fails {
				t.Errorf("%s: %v", c.name, err)
			}
			if got := logged(); len(got) != c.errors {
				t.Errorf("%s: %d errors logged, want %d: %q", c.name, len(got), c.errors, got)
			}
		}

		// What runs after the commit is not tried again, so its clash is one.
		clashes = 0
		_, err := r.EmptyAccount(ctx, delUser, dbT0, func(tx *gorm.DB) error {
			addon.AfterCommit(tx, func(ctx context.Context) {
				clashes, with = 1, serialization
				_ = db.Session(&gorm.Session{Logger: dbconn.Logger}).WithContext(ctx).Where("1 = 0").Delete(&model.Task{})
			})
			return nil
		})
		if got := logged(); err != nil || len(got) != 1 {
			t.Errorf("after the commit: %v, errors logged: %q", err, got)
		}
	})
}

// The same with a write Postgres really refuses: one made after the clearing
// took its snapshot.
func TestClearingBesideAWriteIsNoError(t *testing.T) {
	forEachKept(t, func(t *testing.T, db *gorm.DB, _ Repository) {
		if db.Dialector.Name() != "postgres" {
			t.Skip("SQLite has one writer at a time, which the other waits for")
		}
		seedTwo(t, db)
		r := keptByAddOn(t, db.Session(&gorm.Session{Logger: dbconn.Logger}))
		logged := errorsLogged(t)
		asked := 0
		_, err := r.EmptyAccount(context.Background(), delUser, dbT0, func(*gorm.DB) error {
			if asked++; asked > 1 {
				return nil
			}
			return db.Model(&model.Workspace{}).Where("user_id = ?", delUser).UpdateColumn("name", gorm.Expr("name")).Error
		})
		if err != nil || asked != 2 {
			t.Fatalf("asked %d times: %v", asked, err)
		}
		if got := logged(); len(got) != 0 {
			t.Errorf("errors logged: %q", got)
		}
	})
}
