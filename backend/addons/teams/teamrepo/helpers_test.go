// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package teamrepo

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/addons/teams/teammodel"
	"github.com/agentrq/agentrq/backend/addons/teams/teamtest"
)

// The store's tests run on the server's own schema and Teams' (addontest),
// and seed the server's rows through row types of their own, by table name,
// as the store reads them: Workspace and PanoDoc are the store's, the rest
// are below.

var errTeamDB = errors.New("database unavailable")

var teamT0 = time.Date(2026, 11, 13, 12, 0, 0, 0, time.UTC)

// userRow is a server account, as the tests seed one.
type userRow struct {
	ID        int64
	CreatedAt time.Time
	UpdatedAt time.Time
	Name      string
	Email     string
	Picture   string
}

func (userRow) TableName() string { return "users" }

// ownSkillRow is a server account skill, as the tests seed one.
type ownSkillRow struct {
	ID              int64
	CreatedAt       time.Time
	UpdatedAt       time.Time
	UserID          int64
	WorkspaceID     int64
	TeamWorkspaceID int64
	Name            string
	Description     string
	SourceType      string
	LinkedSkillID   int64
	Disabled        bool
	FileCount       int
	TotalBytes      int
}

func (ownSkillRow) TableName() string { return "skills" }

// workspaceSkillRow is a server account skill on in a workspace.
type workspaceSkillRow struct {
	ID          int64
	CreatedAt   time.Time
	UserID      int64
	SkillID     int64
	WorkspaceID int64
}

func (workspaceSkillRow) TableName() string { return "workspace_skills" }

// taskRow is a server task, as the tests seed one.
type taskRow struct {
	ID          int64
	CreatedAt   time.Time
	UpdatedAt   time.Time
	UserID      int64
	WorkspaceID int64
	Title       string
	Status      string
}

func (taskRow) TableName() string { return "tasks" }

// gitSyncRow is a server workspace's Git Sync, as the tests seed one.
type gitSyncRow struct {
	ID          int64
	CreatedAt   time.Time
	UpdatedAt   time.Time
	UserID      int64
	WorkspaceID int64
	Provider    string
	Repo        string
	Branch      string
	LastError   string
}

func (gitSyncRow) TableName() string { return "workspace_git_syncs" }

// memoryWriteRow is a server memory of a workspace, as the tests seed one.
type memoryWriteRow struct {
	ID          int64
	CreatedAt   time.Time
	UpdatedAt   time.Time
	UserID      int64
	WorkspaceID int64
	Name        string
	Content     string
}

func (memoryWriteRow) TableName() string { return "memories" }

func openTeamDB(t *testing.T, d gorm.Dialector) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(d, &gorm.Config{TranslateError: true, Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	t.Cleanup(func() {
		if sqlDB, err := db.DB(); err == nil {
			_ = sqlDB.Close()
		}
	})
	return db
}

// teamDBs is a SQLite file with the server's tables and Teams', opened with
// the pragmas the app opens it with, and a database of its own on the
// Postgres AGENTRQ_TEST_POSTGRES_DSN names, when it is set, migrated alike.
func teamDBs(t *testing.T) map[string]*gorm.DB {
	t.Helper()
	path := filepath.Join(t.TempDir(), "agentrq.db")
	if err := os.WriteFile(path, migratedSQLite(t), 0o600); err != nil {
		t.Fatal(err)
	}
	dbs := map[string]*gorm.DB{"sqlite": openTeamDB(t, sqlite.Open("file:"+path+"?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)"))}
	if dsn := os.Getenv("AGENTRQ_TEST_POSTGRES_DSN"); dsn != "" {
		admin := openTeamDB(t, postgres.Open(dsn))
		name := fmt.Sprintf("teams_repo_%d", time.Now().UnixNano())
		if err := admin.Exec("CREATE DATABASE " + name).Error; err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { admin.Exec("DROP DATABASE " + name + " WITH (FORCE)") })
		db := openTeamDB(t, postgres.Open(dsn+" dbname="+name))
		if err := teamtest.Migrate(db); err != nil {
			t.Fatalf("postgres: migrate: %v", err)
		}
		dbs["postgres"] = db
	}
	return dbs
}

// migrated is a SQLite database file with the server's tables and Teams',
// made once: migrating them all for every test would take most of the
// package's time.
var migrated struct {
	once sync.Once
	data []byte
	err  error
}

// migratedSQLite is a copy of migrated's file.
func migratedSQLite(t *testing.T) []byte {
	t.Helper()
	migrated.once.Do(func() {
		dir, err := os.MkdirTemp("", "teamrepo-migrated-")
		if err != nil {
			migrated.err = err
			return
		}
		defer func() { _ = os.RemoveAll(dir) }()
		path := filepath.Join(dir, "agentrq.db")
		db, err := gorm.Open(sqlite.Open("file:"+path), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
		if err != nil {
			migrated.err = err
			return
		}
		migrated.err = teamtest.Migrate(db)
		if sqlDB, err := db.DB(); err == nil {
			_ = sqlDB.Close()
		}
		if migrated.err == nil {
			migrated.data, migrated.err = os.ReadFile(path)
		}
	})
	if migrated.err != nil {
		t.Fatal(migrated.err)
	}
	return migrated.data
}

// lockUser holds the account's row until the transaction ends, as the
// server's host does.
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

// noTeamHooks are the team hooks of a server whose only add-on is Teams,
// which has none of them: they run nothing.
var noTeamHooks = Deps{
	LockUser:          lockUser,
	TeamDeleting:      func(*gorm.DB, int64) error { return nil },
	MemberLeaving:     func(*gorm.DB, int64, int64, int64, time.Time) error { return nil },
	WorkspaceUnshared: func(*gorm.DB, int64, int64, int64, time.Time) error { return nil },
	PanoDocUnshared:   func(*gorm.DB, int64, int64) error { return nil },
}

// storeOver is the team rows' store over db, given deps.
func storeOver(db *gorm.DB, deps Deps) *Repo {
	return New(func(ctx context.Context) *gorm.DB { return db.WithContext(ctx) }, deps)
}

// actIDs numbers the activities the tests make, so none share an id.
var actIDs atomic.Int64

// act is a new activity row, made at teamT0, as the controller makes one.
func act() teammodel.TeamManagementActivity {
	return teammodel.TeamManagementActivity{ID: 1_000_000 + actIDs.Add(1), CreatedAt: teamT0}
}

// sharedIn is the team workspace "Shared" a new share goes into, as the
// controller makes one; its id comes from the activities' sequence, as the
// activity recording its creation takes it.
func sharedIn() teammodel.TeamWorkspace {
	return teammodel.TeamWorkspace{ID: 1_000_000 + actIDs.Add(1), Name: "Shared", NameKey: "shared", CreatedAt: teamT0, UpdatedAt: teamT0}
}

// testIDs is a fresh id from the activities' sequence, as the controller's
// generator gives one.
func testIDs() int64 { return 1_000_000 + actIDs.Add(1) }

// forEachTeamDB runs fn on each database, against a store seeded with one
// team, 1 "core" at version 1, whose only member is user 10.
func forEachTeamDB(t *testing.T, fn func(t *testing.T, db *gorm.DB, r *Repo)) {
	for name, db := range teamDBs(t) {
		t.Run(name, func(t *testing.T) {
			r := storeOver(db, noTeamHooks)
			first := teammodel.TeamMember{ID: 1, TeamID: 1, UserID: 10, CreatedAt: teamT0}
			a := act()
			a.ActorUserID = 10
			if err := r.CreateTeam(context.Background(), teammodel.Team{ID: 1, Name: "core", CreatedAt: teamT0}, first, 0, a); err != nil {
				t.Fatal(err)
			}
			fn(t, db, r)
		})
	}
}

// keepNothing is the step of a change ending the shares sel names that
// keeps no team skill: it refuses the change when anyone was using one.
func keepNothing(sel SkillsLeaving) func(tx *gorm.DB, at time.Time) error {
	return KeepStep(sel, SkillCopies{}, addon.AccountSkills{})
}

// The store's changes that end shares, keeping no team skill.

func deleteTeam(ctx context.Context, r *Repo, teamID, callerID, version int64, a teammodel.TeamManagementActivity) ([]string, error) {
	return r.DeleteTeam(ctx, teamID, callerID, version, a, keepNothing(SkillsLeaving{TeamID: teamID}))
}

func removeTeamMember(ctx context.Context, r *Repo, teamID, callerID, userID, version int64, a teammodel.TeamManagementActivity, deletedID int64) (int64, bool, []string, error) {
	return r.RemoveTeamMember(ctx, teamID, callerID, userID, version, a, deletedID, keepNothing(SkillsLeaving{TeamID: teamID, UserID: userID}))
}

func deleteWorkspaceShare(ctx context.Context, r *Repo, workspaceID, teamID, userID, version int64, a teammodel.TeamManagementActivity) (int64, error) {
	return r.DeleteWorkspaceShare(ctx, workspaceID, teamID, userID, version, a, keepNothing(SkillsLeaving{TeamID: teamID, WorkspaceID: workspaceID}))
}

// failTeamStatement makes the statement of kind on table fail with
// errTeamDB, after letting the first `skip` of them through.
func failTeamStatement(t *testing.T, db *gorm.DB, kind, table string, skip int) {
	t.Helper()
	var seen atomic.Int64
	fail := func(tx *gorm.DB) {
		if tx.Statement.Table == table && seen.Add(1) > int64(skip) {
			_ = tx.AddError(errTeamDB)
		}
	}
	name := fmt.Sprintf("test:team-fail-%s-%s", kind, table)
	var err error
	switch kind {
	case "create":
		err = db.Callback().Create().Before("gorm:create").Register(name, fail)
	case "update":
		err = db.Callback().Update().Before("gorm:update").Register(name, fail)
	case "delete":
		err = db.Callback().Delete().Before("gorm:delete").Register(name, fail)
	case "query":
		err = db.Callback().Query().Before("gorm:query").Register(name, fail)
	case "row":
		err = db.Callback().Row().Before("gorm:row").Register(name, fail)
	case "raw":
		// Exec has no table: every one after skip fails.
		err = db.Callback().Raw().Before("gorm:raw").Register(name, func(tx *gorm.DB) {
			if seen.Add(1) > int64(skip) {
				_ = tx.AddError(errTeamDB)
			}
		})
	}
	if err != nil {
		t.Fatalf("register: %v", err)
	}
}

func invitation(id int64, email string, created time.Time) teammodel.TeamInvitation {
	return teammodel.TeamInvitation{
		ID: id, TeamID: 1, Email: email, InvitedBy: 10,
		TokenHash: fmt.Sprintf("%064d", id), ExpiresAt: created.Add(7 * 24 * time.Hour), CreatedAt: created,
	}
}

// teamVersion is the team's version now; 0 when it is gone.
func teamVersion(db *gorm.DB, teamID int64) int64 {
	var vs []int64
	db.Model(&teammodel.Team{}).Where("id = ?", teamID).Pluck("version", &vs)
	if len(vs) == 0 {
		return 0
	}
	return vs[0]
}

// activities is the team's activity log, oldest first, one line each:
// "action actor [target user] [target email] [target workspace] details".
func activities(db *gorm.DB, teamID int64) []string {
	var rows []teammodel.TeamManagementActivity
	db.Where("team_id = ?", teamID).Order("created_at ASC, id ASC").Find(&rows)
	out := []string{}
	for _, a := range rows {
		line := fmt.Sprintf("%s %d", a.Action, a.ActorUserID)
		if a.TargetUserID != nil {
			line += fmt.Sprintf(" user:%d", *a.TargetUserID)
		}
		if a.TargetEmail != nil {
			line += " email:" + *a.TargetEmail
		}
		if a.TargetWorkspaceID != nil {
			line += fmt.Sprintf(" ws:%d", *a.TargetWorkspaceID)
		}
		out = append(out, line+" "+a.Details)
	}
	return out
}

// lastActivity is the newest line of activities.
func lastActivity(db *gorm.DB, teamID int64) string {
	all := activities(db, teamID)
	if len(all) == 0 {
		return ""
	}
	return all[len(all)-1]
}

// isConflict reports whether err is a version conflict at current.
func isConflict(err error, current int64) bool {
	var vc *TeamVersionConflict
	return errors.As(err, &vc) && vc.Current == current
}

// exclusions lists every memory exclusion as owner>excluded, ordered.
func exclusions(db *gorm.DB) string {
	var rows []teammodel.MemoryExclusion
	db.Order("user_id, excluded_user_id").Find(&rows)
	out := []string{}
	for _, e := range rows {
		out = append(out, fmt.Sprintf("%d>%d", e.UserID, e.ExcludedUserID))
	}
	return fmt.Sprint(out)
}

func countTeamRows(db *gorm.DB, m any, where string, args ...any) int64 {
	var n int64
	db.Model(m).Where(where, args...).Count(&n)
	return n
}

// dropBlobs is a team change's error, without the blobs it would purge.
func dropBlobs(_ []string, err error) error { return err }

// seedTeamWorkspaces gives user 10 (Alice) a shared workspace 100 "backend"
// with a fork 101, an archived fork 102, an unshared workspace 103 and an
// archived shared one 104; user 11 (Bob), in the team, a shared workspace
// 200 "docs".
func seedTeamWorkspaces(t *testing.T, db *gorm.DB) {
	t.Helper()
	archived := teamT0
	db.Create(&userRow{ID: 10, Email: "alice@x.io", Name: "Alice", Picture: "a.png"})
	db.Create(&userRow{ID: 11, Email: "bob@x.io", Name: "Bob"})
	for _, w := range []Workspace{
		{ID: 100, UserID: 10, Name: "backend"},
		{ID: 101, UserID: 10, Name: "backend-fork", ForkOfID: 100},
		{ID: 102, UserID: 10, Name: "old-fork", ForkOfID: 100, ArchivedAt: &archived},
		{ID: 103, UserID: 10, Name: "private"},
		{ID: 104, UserID: 10, Name: "archived", ArchivedAt: &archived},
		{ID: 200, UserID: 11, Name: "docs"},
	} {
		if err := db.Create(&w).Error; err != nil {
			t.Fatal(err)
		}
	}
	db.Create(&teammodel.TeamMember{ID: 2, TeamID: 1, UserID: 11})
	for _, tw := range []teammodel.TeamWorkspace{
		{ID: 50, TeamID: 1, Name: "backend", NameKey: "backend"},
		{ID: 51, TeamID: 1, Name: "archived", NameKey: "archived"},
		{ID: 52, TeamID: 1, Name: "docs", NameKey: "docs"},
		{ID: 53, TeamID: 1, Name: "gone", NameKey: "gone"},
	} {
		if err := db.Create(&tw).Error; err != nil {
			t.Fatal(err)
		}
	}
	for _, s := range []teammodel.WorkspaceShare{
		{ID: 1, TeamID: 1, WorkspaceID: 100, UserID: 10, TeamWorkspaceID: 50},
		{ID: 2, TeamID: 1, WorkspaceID: 104, UserID: 10, TeamWorkspaceID: 51},
		{ID: 3, TeamID: 1, WorkspaceID: 200, UserID: 11, TeamWorkspaceID: 52},
		// A share of a workspace since deleted.
		{ID: 4, TeamID: 1, WorkspaceID: 999, UserID: 11, TeamWorkspaceID: 53},
	} {
		if err := db.Create(&s).Error; err != nil {
			t.Fatal(err)
		}
	}
}
