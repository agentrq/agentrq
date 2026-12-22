// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package teamapi

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"github.com/gofiber/fiber/v3"
	"github.com/mustafaturan/monoflake"
	"github.com/rs/zerolog"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/agentrq/agentrq/backend/addon"
	teamctrl "github.com/agentrq/agentrq/backend/addons/teams/team"
	"github.com/agentrq/agentrq/backend/addons/teams/teamrepo"
	"github.com/agentrq/agentrq/backend/addons/teams/teamtest"
	"github.com/agentrq/agentrq/backend/audit"
)

// openDB opens d, migrated as the server migrates its tables and Teams'.
func openDB(t *testing.T, d gorm.Dialector) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(d, &gorm.Config{TranslateError: true, Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if sqlDB, err := db.DB(); err == nil {
			_ = sqlDB.Close()
		}
	})
	return db
}

// migrated is db with the server's tables and Teams'.
func migrated(t *testing.T, db *gorm.DB) *gorm.DB {
	t.Helper()
	if err := teamtest.Migrate(db); err != nil {
		t.Fatal(err)
	}
	return db
}

// sqliteDB is a SQLite file opened as the app opens it, migrated.
func sqliteDB(t *testing.T) *gorm.DB {
	t.Helper()
	path := filepath.Join(t.TempDir(), "a.db")
	return migrated(t, openDB(t, sqlite.Open("file:"+path+"?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)")))
}

// databases is sqliteDB, and a database of its own on the Postgres
// AGENTRQ_TEST_POSTGRES_DSN names, when it is set, each migrated.
func databases(t *testing.T) map[string]*gorm.DB {
	t.Helper()
	dbs := map[string]*gorm.DB{"sqlite": sqliteDB(t)}
	if dsn := os.Getenv("AGENTRQ_TEST_POSTGRES_DSN"); dsn != "" {
		admin := openDB(t, postgres.Open(dsn))
		name := fmt.Sprintf("team_api_%d", time.Now().UnixNano())
		if err := admin.Exec("CREATE DATABASE " + name).Error; err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { admin.Exec("DROP DATABASE " + name + " WITH (FORCE)") })
		dbs["postgres"] = migrated(t, openDB(t, postgres.Open(dsn+" dbname="+name)))
	}
	return dbs
}

// The server's own rows these tests seed, as the server stores them.
type (
	userRow struct {
		ID      int64
		Name    string
		Email   string
		Picture string
	}
	workspaceRow struct {
		ID                   int64
		UserID               int64
		Name                 string
		Description          string
		SelfLearningLoopNote string
		ForkOfID             int64
		ArchivedAt           *time.Time
		CreatedAt            time.Time
		UpdatedAt            time.Time
	}
	taskRow struct {
		ID          int64
		UserID      int64
		WorkspaceID int64
		CreatedBy   string
		Assignee    string
		Status      string
		Title       string
		Body        string
		// Attachments is the task's files' JSON; nil stores none.
		Attachments *string
		CreatedAt   time.Time
		UpdatedAt   time.Time
	}
	memoryRow struct {
		ID          int64
		UserID      int64
		WorkspaceID int64
		Name        string
		Content     string
		CreatedAt   time.Time
		UpdatedAt   time.Time
	}
	panoDocRow struct {
		ID        int64
		UserID    int64
		Title     string
		Markdown  string
		TTLDays   int
		CreatedAt time.Time
		UpdatedAt time.Time
		ExpiresAt time.Time
	}
)

func (userRow) TableName() string      { return "users" }
func (workspaceRow) TableName() string { return "workspaces" }
func (taskRow) TableName() string      { return "tasks" }
func (memoryRow) TableName() string    { return "memories" }
func (panoDocRow) TableName() string   { return "pano_docs" }

// seed stores rows, each in turn.
func seed(t *testing.T, db *gorm.DB, rows ...any) {
	t.Helper()
	for _, row := range rows {
		if err := db.Create(row).Error; err != nil {
			t.Fatalf("seed %T: %v", row, err)
		}
	}
}

// lockUser holds the account's row until the transaction ends, as the
// host's LockUser does.
func lockUser(tx *gorm.DB, userID int64) error {
	res := tx.Exec("UPDATE users SET id = id WHERE id = ?", userID)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return addon.ErrNotFound
	}
	return nil
}

// teamStore is the Teams store over db, with no other add-on's hooks to run.
func teamStore(db *gorm.DB) *teamrepo.Repo {
	return teamrepo.New(func(ctx context.Context) *gorm.DB { return db.WithContext(ctx) }, teamrepo.Deps{
		LockUser:          lockUser,
		TeamDeleting:      func(*gorm.DB, int64) error { return nil },
		MemberLeaving:     func(*gorm.DB, int64, int64, int64, time.Time) error { return nil },
		WorkspaceUnshared: func(*gorm.DB, int64, int64, int64, time.Time) error { return nil },
		PanoDocUnshared:   func(*gorm.DB, int64, int64) error { return nil },
	})
}

// accounts reads the accounts in db as the host does, with no seat limit.
type accounts struct{ db *gorm.DB }

func (a accounts) Users(ctx context.Context, ids []int64) (map[int64]addon.User, error) {
	var rows []userRow
	if err := a.db.WithContext(ctx).Where("id IN ?", ids).Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make(map[int64]addon.User, len(rows))
	for _, u := range rows {
		out[u.ID] = addon.User{ID: u.ID, Name: u.Name, Email: u.Email, Picture: u.Picture}
	}
	return out, nil
}

// UserByEmail finds the account by its email, ignoring case.
func (a accounts) UserByEmail(ctx context.Context, email string) (addon.User, error) {
	var rows []userRow
	if err := a.db.WithContext(ctx).Where("LOWER(email) = LOWER(?)", email).Limit(1).Find(&rows).Error; err != nil {
		return addon.User{}, err
	}
	if len(rows) == 0 {
		return addon.User{}, addon.ErrNotFound
	}
	u := rows[0]
	return addon.User{ID: u.ID, Name: u.Name, Email: u.Email, Picture: u.Picture}, nil
}

func (accounts) Seats(context.Context) (addon.Seats, error) { return addon.Seats{}, nil }

// keepNothing keeps no team skills: these routes' tests share none.
type keepNothing struct{}

func (keepNothing) KeepTeamSkills(_ context.Context, sel teamrepo.SkillsLeaving) (teamctrl.Keep, []string, error) {
	return teamrepo.KeepStep(sel, teamrepo.SkillCopies{}, addon.AccountSkills{}), nil, nil
}
func (keepNothing) PurgeSkillBlobs([]string)     {}
func (keepNothing) PurgeTeamSkillBlobs([]string) {}

type teamIDSequence struct{ n int64 }

func (s *teamIDSequence) NextID() int64 { s.n++; return 5000 + s.n }

// withHost is p with the functions addon.Host gives the routes, as a host
// gives them: the signed-in user from the request's locals, a request's
// context carrying its audit client, the audit lines the server writes, and
// a file sent with its type and name. That the server sandboxes the file is
// its own to test.
func withHost(p Params) Params {
	userID := func(c fiber.Ctx) string {
		id, _ := c.Locals("user_id").(string)
		return id
	}
	withUser := func(c fiber.Ctx, e *zerolog.Event) *zerolog.Event {
		if id := userID(c); id != "" {
			e = e.Str("user_id", id)
		}
		return e
	}
	p.UserID = userID
	p.Request = func(c fiber.Ctx) (context.Context, context.CancelFunc) {
		client := audit.Client{Actor: audit.ActorUser, RequestSource: audit.RequestSourceAPI, UserID: userID(c), IP: c.IP()}
		return context.WithCancel(audit.ContextWithClient(context.Background(), client))
	}
	p.Audit = func(c fiber.Ctx, a audit.Action) *zerolog.Event {
		return withUser(c, audit.Success(a, audit.ActorUser, audit.RequestSourceAPI))
	}
	p.AuditRefused = func(c fiber.Ctx, a audit.Action, reason string) *zerolog.Event {
		return withUser(c, audit.ClientFailure(c.IP(), a, audit.ActorUser, audit.RequestSourceAPI, reason))
	}
	p.SendFile = func(c fiber.Ctx, f addon.File) error {
		c.Set(fiber.HeaderContentType, f.MimeType)
		c.Set(fiber.HeaderContentDisposition, `inline; filename="`+f.Filename+`"`)
		return c.Send(f.Data)
	}
	return p
}

var (
	aliceID = monoflake.ID(1).String()
	bobID   = monoflake.ID(2).String()
	daveID  = monoflake.ID(3).String()
	wsID    = monoflake.ID(100).String()
)

// teamServer is the REST routes over the real controller and a SQLite
// database, signed in as the account the X-Test-User header names. Accounts
// 1 (Alice), 2 (Bob) and 3 (Dave) exist; Alice owns workspace 100.
func teamServer(t *testing.T, maxInvites int) (*fiber.App, *gorm.DB) {
	t.Helper()
	db := sqliteDB(t)
	seed(t, db,
		&userRow{ID: 1, Name: "Alice", Email: "alice@example.com"},
		&userRow{ID: 2, Name: "Bob", Email: "bob@example.com"},
		&userRow{ID: 3, Name: "Dave", Email: "dave@example.com"},
		&workspaceRow{ID: 100, UserID: 1, Name: "backend"},
	)
	return teamApp(teams(db, teamctrl.Params{MaxInvitesPerDay: maxInvites})), db
}

// teams is the team controller over db, with p's caps.
func teams(db *gorm.DB, p teamctrl.Params) teamctrl.Controller {
	p.Repository, p.Accounts, p.IDGen, p.Skills, p.BaseURL = teamStore(db), accounts{db}, &teamIDSequence{}, keepNothing{}, "https://rq"
	return teamctrl.New(p)
}

func teamApp(ctrl teamctrl.Controller) *fiber.App {
	app := fiber.New()
	app.Use(func(c fiber.Ctx) error {
		c.Locals("user_id", c.Get("X-Test-User"))
		return c.Next()
	})
	Routes(withHost(Params{Teams: ctrl}))(app.Group("/api/v1"))
	return app
}

// call sends a request as user and returns the status and the decoded body.
func call(t *testing.T, app *fiber.App, user, method, path, body string) (int, map[string]any) {
	t.Helper()
	var rd io.Reader
	if body != "" {
		rd = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, "/api/v1"+path, rd)
	req.Header.Set("X-Test-User", user)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := app.Test(req, fiber.TestConfig{Timeout: 0, FailOnTimeout: false})
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	out := map[string]any{}
	_ = json.Unmarshal(raw, &out)
	return resp.StatusCode, out
}

func expectStatus(t *testing.T, what string, got, want int, body map[string]any) {
	t.Helper()
	if got != want {
		t.Errorf("%s answered %d (%v), want %d", what, got, body, want)
	}
}

func errorMessage(body map[string]any) string {
	e, _ := body["error"].(map[string]any)
	s, _ := e["message"].(string)
	return s
}

// idsOf is the ids of the objects under key in body, by field.
func idsOf(body map[string]any, key, field string) []string {
	items, _ := body[key].([]any)
	out := []string{}
	for _, it := range items {
		o, _ := it.(map[string]any)
		s, _ := o[field].(string)
		out = append(out, s)
	}
	return out
}

func sameList(got []string, want ...string) bool {
	return strings.Join(got, ",") == strings.Join(want, ",")
}
