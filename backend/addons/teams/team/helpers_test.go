// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package team

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/addons/teams/teamentity"
	"github.com/agentrq/agentrq/backend/addons/teams/teammodel"
	"github.com/agentrq/agentrq/backend/addons/teams/teamrepo"
	"github.com/agentrq/agentrq/backend/addons/teams/teamtest"
)

// The cast: Alice, Bob and Carol are in the "core" team, which Alice made.
// Every member is equal. Dave and Eve are in no team; Nobody has no account
// at all.
const (
	alice  int64 = 1
	bob    int64 = 2
	carol  int64 = 3
	dave   int64 = 4
	eve    int64 = 5
	nobody int64 = 99
)

var t0 = time.Date(2026, 11, 13, 12, 0, 0, 0, time.UTC)

var errDB = errors.New("database unavailable")

// allParts shares a workspace's tasks and memory.
var allParts = teamentity.SharedParts{Tasks: true, Memory: true}

// userRow is a server account, as the tests seed and change one.
type userRow struct {
	ID        int64
	CreatedAt time.Time
	UpdatedAt time.Time
	Name      string
	Email     string
	Picture   string
}

func (userRow) TableName() string { return "users" }

// workspaceRow is a server workspace, as the tests seed and change one.
type workspaceRow struct {
	ID                   int64
	CreatedAt            time.Time
	UpdatedAt            time.Time
	UserID               int64
	Name                 string
	Description          string
	SelfLearningLoopNote string
	ArchivedAt           *time.Time
	ForkOfID             int64
}

func (workspaceRow) TableName() string { return "workspaces" }

// panoDocRow is a server Pano doc, as the tests seed and change one.
type panoDocRow struct {
	ID        int64
	CreatedAt time.Time
	UpdatedAt time.Time
	UserID    int64
	Title     string
	Markdown  string
	ExpiresAt time.Time
}

func (panoDocRow) TableName() string { return "pano_docs" }

type sequence struct{ n atomic.Int64 }

func (s *sequence) NextID() int64 { return 1000 + s.n.Add(1) }

// sentMail is one email the mailbox sent.
type sentMail struct {
	To      string
	Subject string
	Body    string
}

// mailbox is the host's mail, recording what it sends, or failing with err.
type mailbox struct {
	mu   sync.Mutex
	err  error
	sent []sentMail
}

// mail sends as the add-on host's Mail does.
func (m *mailbox) mail(_ context.Context, to, subject, body string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.err != nil {
		return m.err
	}
	m.sent = append(m.sent, sentMail{To: to, Subject: subject, Body: body})
	return nil
}

// told is one thing the controller told the host: a count, or an event it
// emitted.
type told struct {
	count *addon.Count
	event *addon.Event
}

// events records what the controller counted and emitted, in order.
type events struct {
	mu   sync.Mutex
	seen []told
}

func (e *events) count(_ context.Context, c addon.Count) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.seen = append(e.seen, told{count: &c})
}

func (e *events) emit(_ context.Context, ev addon.Event) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.seen = append(e.seen, told{event: &ev})
	return nil
}

// actions are what was told, in order, as "name:workspace": a count by its
// action, an event by its type.
func (e *events) actions() []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	out := []string{}
	for _, s := range e.seen {
		if s.count != nil {
			out = append(out, fmt.Sprintf("%s:%d", s.count.Action, s.count.WorkspaceID))
		} else {
			out = append(out, fmt.Sprintf("%s:%d", s.event.Type, s.event.WorkspaceID))
		}
	}
	return out
}

// emitted are the events emitted of type typ.
func (e *events) emitted(typ string) []addon.Event {
	e.mu.Lock()
	defer e.mu.Unlock()
	var out []addon.Event
	for _, s := range e.seen {
		if s.event != nil && s.event.Type == typ {
			out = append(out, *s.event)
		}
	}
	return out
}

// accounts reads the users table as the add-on host's Users, UserByEmail
// and Seats do: an email matched ignoring case, and the accounts counted
// against maxUsers only when there is such a limit. The read fail names
// answers errDB.
type accounts struct {
	db       *gorm.DB
	maxUsers int
	fail     string
}

func (a *accounts) Users(ctx context.Context, ids []int64) (map[int64]addon.User, error) {
	if a.fail == "Users" {
		return nil, errDB
	}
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

func (a *accounts) UserByEmail(ctx context.Context, email string) (addon.User, error) {
	if a.fail == "UserByEmail" {
		return addon.User{}, errDB
	}
	var rows []userRow
	if err := a.db.WithContext(ctx).Where("LOWER(email) = ?", strings.ToLower(email)).Limit(1).Find(&rows).Error; err != nil {
		return addon.User{}, err
	}
	if len(rows) == 0 {
		return addon.User{}, addon.ErrNotFound
	}
	u := rows[0]
	return addon.User{ID: u.ID, Name: u.Name, Email: u.Email, Picture: u.Picture}, nil
}

func (a *accounts) Seats(ctx context.Context) (addon.Seats, error) {
	if a.fail == "Seats" {
		return addon.Seats{}, errDB
	}
	s := addon.Seats{Max: a.maxUsers}
	if s.Max <= 0 {
		return s, nil
	}
	err := a.db.WithContext(ctx).Model(&userRow{}).Count(&s.Taken).Error
	return s, err
}

func openDB(t *testing.T, d gorm.Dialector) *gorm.DB {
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

// databases is a SQLite file opened as the app opens it, and a database of
// its own on the Postgres AGENTRQ_TEST_POSTGRES_DSN names, when it is set.
func databases(t *testing.T) map[string]*gorm.DB {
	t.Helper()
	path := filepath.Join(t.TempDir(), "agentrq.db")
	if err := os.WriteFile(path, migratedSQLite(t), 0o600); err != nil {
		t.Fatal(err)
	}
	dbs := map[string]*gorm.DB{"sqlite": openDB(t, sqlite.Open("file:"+path+"?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)"))}
	if dsn := os.Getenv("AGENTRQ_TEST_POSTGRES_DSN"); dsn != "" {
		admin := openDB(t, postgres.Open(dsn))
		name := fmt.Sprintf("teams_ctrl_%d", time.Now().UnixNano())
		if err := admin.Exec("CREATE DATABASE " + name).Error; err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { admin.Exec("DROP DATABASE " + name + " WITH (FORCE)") })
		dbs["postgres"] = openDB(t, postgres.Open(dsn+" dbname="+name))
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
		dir, err := os.MkdirTemp("", "teams-migrated-")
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
// server's host does, so that two requests counting one account's
// invitations across teams run one after the other.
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

// store is the team rows' store over db, as Teams builds it on a host with
// no other add-on: the team hooks run nothing.
func store(db *gorm.DB) *teamrepo.Repo {
	return teamrepo.New(func(ctx context.Context) *gorm.DB { return db.WithContext(ctx) }, teamrepo.Deps{
		LockUser:          lockUser,
		TeamDeleting:      func(*gorm.DB, int64) error { return nil },
		MemberLeaving:     func(*gorm.DB, int64, int64, int64, time.Time) error { return nil },
		WorkspaceUnshared: func(*gorm.DB, int64, int64, int64, time.Time) error { return nil },
		PanoDocUnshared:   func(*gorm.DB, int64, int64) error { return nil },
	})
}

// fixture is the cast's database, the controller over it, and a clock tests
// move.
type fixture struct {
	t        *testing.T
	ctx      context.Context
	db       *gorm.DB
	repo     *teamrepo.Repo
	c        Controller
	now      time.Time
	mail     *mailbox
	events   *events
	accounts *accounts
	team     int64
	ids      *sequence
	keeper   *keeper
}

// keeper plans what plans says, in turn, and nothing once they run out;
// it records what it was asked and what it purged.
type keeper struct {
	plans  []func() (teamrepo.SkillCopies, []string, error)
	asked  []teamrepo.SkillsLeaving
	purged [][]string
}

func (k *keeper) KeepTeamSkills(_ context.Context, sel teamrepo.SkillsLeaving) (Keep, []string, error) {
	k.asked = append(k.asked, sel)
	if len(k.plans) == 0 {
		return teamrepo.KeepStep(sel, teamrepo.SkillCopies{}, addon.AccountSkills{}), nil, nil
	}
	plan := k.plans[0]
	k.plans = k.plans[1:]
	copies, written, err := plan()
	return teamrepo.KeepStep(sel, copies, addon.AccountSkills{}), written, err
}

func (k *keeper) PurgeSkillBlobs(ids []string)     { k.purged = append(k.purged, ids) }
func (k *keeper) PurgeTeamSkillBlobs(ids []string) { k.purged = append(k.purged, ids) }

// setup is what a test sets besides the fixture's own.
type setup struct {
	*Params
	mail     *mailbox
	maxUsers int
}

type option func(*setup)

func withMailer(m *mailbox) option { return func(s *setup) { s.mail = m } }
func withCap(n int) option         { return func(s *setup) { s.MaxInvitesPerDay = n } }
func withUserCap(n int) option     { return func(s *setup) { s.MaxInvitesPerUserPerDay = n } }
func withTeamCap(n int) option     { return func(s *setup) { s.MaxTeamsPerUser = n } }

// withMaxUsers is a license allowing n accounts.
func withMaxUsers(n int) option { return func(s *setup) { s.maxUsers = n } }

// each runs fn once per database, on a fresh cast.
func each(t *testing.T, fn func(f *fixture), opts ...option) {
	t.Helper()
	for name, db := range databases(t) {
		t.Run(name, func(t *testing.T) {
			fn(newFixture(t, db, opts...))
		})
	}
}

func newFixture(t *testing.T, db *gorm.DB, opts ...option) *fixture {
	t.Helper()
	if db.Name() != "sqlite" { // a SQLite file is a migrated one's copy
		if err := teamtest.Migrate(db); err != nil {
			t.Fatal(err)
		}
	}
	for _, u := range []userRow{
		{ID: alice, Name: "Alice", Email: "alice@example.com", Picture: "https://img/alice"},
		{ID: bob, Name: "Bob", Email: "bob@example.com"},
		{ID: carol, Name: "Carol", Email: "Carol@Example.com"},
		{ID: dave, Name: "Dave", Email: "dave@example.com"},
		{ID: eve, Name: "Eve", Email: "eve@example.com"},
	} {
		if err := db.Create(&u).Error; err != nil {
			t.Fatal(err)
		}
	}
	f := &fixture{t: t, ctx: context.Background(), db: db, repo: store(db), now: t0, events: &events{}, ids: &sequence{}, keeper: &keeper{}}
	p := Params{
		Repository: f.repo, IDGen: f.ids, Skills: f.keeper,
		Count: f.events.count, Emit: f.events.emit, BaseURL: "https://agentrq.example/",
		MaxInvitesPerDay: 10, Now: func() time.Time { return f.now },
	}
	s := setup{Params: &p}
	for _, o := range opts {
		o(&s)
	}
	f.accounts = &accounts{db: db, maxUsers: s.maxUsers}
	p.Accounts = f.accounts
	if s.mail != nil {
		p.Mail, f.mail = s.mail.mail, s.mail
	}
	f.c = New(p)
	f.team = must(f.c.CreateTeam(f.ctx, alice, "  core  ")).ID
	f.join(bob, "bob@example.com")
	f.join(carol, "carol@example.com")
	return f
}

func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}

// join invites the account and accepts as it, through the link, or the inbox
// when the invitation was emailed.
func (f *fixture) join(userID int64, email string) {
	f.t.Helper()
	rs, err := f.c.CreateInvitation(f.ctx, f.ch(alice), email)
	if err != nil {
		f.t.Fatalf("invite %s: %v", email, err)
	}
	accept := func() (teamentity.Team, error) { return f.c.AcceptInvitation(f.ctx, userID, token(rs.Link)) }
	if rs.EmailSent { // emailed: accepted from the inbox
		accept = func() (teamentity.Team, error) { return f.c.AcceptInvitationByID(f.ctx, userID, rs.Invitation.ID) }
	}
	if _, err := accept(); err != nil {
		f.t.Fatalf("accept as %d: %v", userID, err)
	}
}

// version is the team's version in the database now; 0 when it is gone.
func (f *fixture) version(teamID int64) int64 {
	var t teammodel.Team
	f.db.Where("id = ?", teamID).Limit(1).Find(&t)
	return t.Version
}

// ch is a change to the cast's team by userID, from its version now.
func (f *fixture) ch(userID int64) teamentity.TeamChange { return f.chOf(userID, f.team) }

// chOf is a change to teamID by userID, from its version now.
func (f *fixture) chOf(userID, teamID int64) teamentity.TeamChange {
	return teamentity.TeamChange{UserID: userID, TeamID: teamID, Version: f.version(teamID)}
}

// stale is ch from the version before the one now.
func (f *fixture) stale(userID int64) teamentity.TeamChange {
	c := f.ch(userID)
	c.Version--
	return c
}

// activities are the team's activities, newest first, as "action actor
// target", the target its user, email or workspace.
func (f *fixture) activities(teamID int64) []string {
	f.t.Helper()
	var rows []teammodel.TeamManagementActivity
	f.db.Where("team_id = ?", teamID).Order("created_at DESC, id DESC").Find(&rows)
	out := []string{}
	for _, r := range rows {
		s := fmt.Sprintf("%s %d", r.Action, r.ActorUserID)
		switch {
		case r.TargetUserID != nil:
			s += fmt.Sprintf(" %d", *r.TargetUserID)
		case r.TargetEmail != nil:
			s += " " + *r.TargetEmail
		case r.TargetWorkspaceID != nil:
			s += fmt.Sprintf(" ws%d", *r.TargetWorkspaceID)
		}
		out = append(out, s)
	}
	return out
}

func token(link string) string {
	_, tok, _ := strings.Cut(link, "#")
	return tok
}

// kind is err's TeamError kind, or -1 when it is not one.
func kind(err error) teamentity.TeamErrorKind {
	var te *teamentity.TeamError
	if errors.As(err, &te) {
		return te.Kind
	}
	return -1
}

func expectKind(t *testing.T, what string, err error, want teamentity.TeamErrorKind) {
	t.Helper()
	if kind(err) != want {
		t.Errorf("%s returned %v, want a team error of kind %d", what, err, want)
	}
}

func expectNotFound(t *testing.T, what string, err error) {
	t.Helper()
	if !errors.Is(err, addon.ErrNotFound) {
		t.Errorf("%s returned %v, want not found", what, err)
	}
}

func expectOK(t *testing.T, what string, err error) {
	t.Helper()
	if err != nil {
		t.Errorf("%s returned %v, want success", what, err)
	}
}

// expectConflict is err a version conflict that names the version now.
func expectConflict(t *testing.T, what string, err error, now int64) {
	t.Helper()
	var ve *teamentity.TeamVersionError
	if !errors.As(err, &ve) || ve.Version != now {
		t.Errorf("%s returned %v, want a version conflict at %d", what, err, now)
	}
}

func errOf[T any](_ T, err error) error { return err }
