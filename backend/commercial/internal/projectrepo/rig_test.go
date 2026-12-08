// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: LicenseRef-AgentRQ-Commercial

package projectrepo

// The rig the team tests in core's repository use, over the projects' tables
// too, with core's repository and this one as one.

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/agentrq/agentrq/backend/commercial/internal/projectmodel"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
)

// Projects follow core's changes through the hooks, as in the server.
func TestMain(m *testing.M) {
	base.SetHooks(Hooks())
	os.Exit(m.Run())
}

type mockDB struct {
	db *gorm.DB
}

func (m *mockDB) Conn(context.Context) *gorm.DB { return m.db }

func (m *mockDB) Close(context.Context) {}

// testRepo is core's repository and the projects' as one.
type testRepo struct {
	coreRepo
	Repository
}

type coreRepo = base.Repository

func newTestRepo(db *gorm.DB) testRepo {
	conn := &mockDB{db: db}
	return testRepo{coreRepo: base.New(conn), Repository: New(conn)}
}

var errTeamDB = errors.New("database unavailable")

var teamT0 = time.Date(2026, 11, 13, 12, 0, 0, 0, time.UTC)

var teamTables = []any{&model.User{}, &model.Workspace{}, &model.Team{}, &model.TeamMember{}, &model.TeamInvitation{}, &model.WorkspaceShare{}, &model.TeamWorkspace{}, &model.TeamWorkspaceGitSync{}, &model.PanoDoc{}, &model.PanoDocShare{}, &model.TeamManagementActivity{}, &model.MemoryExclusion{}, &model.Skill{}, &model.SkillFile{}, &model.WorkspaceSkill{}, &model.TeamSkillChoice{}, &projectmodel.Project{}, &projectmodel.ProjectMilestone{}, &projectmodel.ProjectLink{}, &projectmodel.ProjectWorkspace{}, &model.Task{}, &projectmodel.Issue{}, &projectmodel.IssueActivity{}, &projectmodel.IssueLink{}, &projectmodel.IssueBlocker{}, &projectmodel.TeamIssueCounter{}, &model.EventTrigger{}}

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

// teamDBs is a migrated SQLite file, with the pragmas the app opens it with,
// and a database of its own on the Postgres AGENTRQ_TEST_POSTGRES_DSN names,
// when it is set.
func teamDBs(t *testing.T) map[string]*gorm.DB {
	t.Helper()
	path := filepath.Join(t.TempDir(), "agentrq.db")
	dbs := map[string]*gorm.DB{"sqlite": openTeamDB(t, sqlite.Open("file:"+path+"?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)"))}
	if dsn := os.Getenv("AGENTRQ_TEST_POSTGRES_DSN"); dsn != "" {
		admin := openTeamDB(t, postgres.Open(dsn))
		name := fmt.Sprintf("teams_repo_%d", time.Now().UnixNano())
		if err := admin.Exec("CREATE DATABASE " + name).Error; err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { admin.Exec("DROP DATABASE " + name + " WITH (FORCE)") })
		dbs["postgres"] = openTeamDB(t, postgres.Open(dsn+" dbname="+name))
	}
	for name, db := range dbs {
		if err := db.AutoMigrate(teamTables...); err != nil {
			t.Fatalf("%s: migrate: %v", name, err)
		}
	}
	return dbs
}

// actIDs numbers the activities the tests make, so none share an id.
var actIDs atomic.Int64

// act is a new activity row, made at teamT0, as the controller makes one.
func act() model.TeamManagementActivity {
	return model.TeamManagementActivity{ID: 1_000_000 + actIDs.Add(1), CreatedAt: teamT0}
}

// sharedIn is the team workspace "Shared" a new share goes into, as the
// controller makes one; its id comes from the activities' sequence, as the
// activity recording its creation takes it.
func sharedIn() model.TeamWorkspace {
	return model.TeamWorkspace{ID: 1_000_000 + actIDs.Add(1), Name: "Shared", NameKey: "shared", CreatedAt: teamT0, UpdatedAt: teamT0}
}

// testIDs is a fresh id from the activities' sequence, as the controller's
// generator gives one.
func testIDs() int64 { return 1_000_000 + actIDs.Add(1) }

// forEachTeamDB runs fn on each database, against a repository seeded with
// one team, 1 "core" at version 1, whose only member is user 10.
func forEachTeamDB(t *testing.T, fn func(t *testing.T, db *gorm.DB, r testRepo)) {
	for name, db := range teamDBs(t) {
		t.Run(name, func(t *testing.T) {
			r := newTestRepo(db)
			first := model.TeamMember{ID: 1, TeamID: 1, UserID: 10, CreatedAt: teamT0}
			a := act()
			a.ActorUserID = 10
			if err := r.CreateTeam(context.Background(), model.Team{ID: 1, Name: "core", CreatedAt: teamT0}, first, a); err != nil {
				t.Fatal(err)
			}
			fn(t, db, r)
		})
	}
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

func invitation(id int64, email string, created time.Time) model.TeamInvitation {
	return model.TeamInvitation{
		ID: id, TeamID: 1, Email: email, InvitedBy: 10,
		TokenHash: fmt.Sprintf("%064d", id), ExpiresAt: created.Add(7 * 24 * time.Hour), CreatedAt: created,
	}
}

// teamVersion is the team's version now; 0 when it is gone.
func teamVersion(db *gorm.DB, teamID int64) int64 {
	var vs []int64
	db.Model(&model.Team{}).Where("id = ?", teamID).Pluck("version", &vs)
	if len(vs) == 0 {
		return 0
	}
	return vs[0]
}

// activities is the team's activity log, oldest first, one line each:
// "action actor [target user] [target email] [target workspace] details".
func activities(db *gorm.DB, teamID int64) []string {
	var rows []model.TeamManagementActivity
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
	var vc *base.TeamVersionConflict
	return errors.As(err, &vc) && vc.Current == current
}

// dropBlobs is a team change's error, without the blobs it would purge.
func dropBlobs(_ []string, err error) error { return err }
