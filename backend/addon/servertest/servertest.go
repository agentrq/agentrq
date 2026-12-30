// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Package servertest starts the whole server inside a test with add-ons on,
// so that an add-on, in this repository or another, is tested on what the
// server really answers. A test then works through what an add-on may see: the
// addon.Host the server gave it, the REST API as a signed-in person, the
// workspace's tools as an agent, the database and the log.
//
// The server is the released one (app.Load, app.New), on a fresh database and
// storage folder and the development config, whatever AGENTRQ_* variables the
// shell has. Only what paces its people is off (app.Config.InTest): a test's
// calls come all at once. GitHub and GitLab are stood in for in memory (Repos),
// and any other host reached over http.DefaultTransport fails the test.
// Host.HTTPClient has a transport of its own, and still reaches out. As on a
// real server, only root has an account and a session unless add-ons keep
// accounts and sign people in: list addontest.AccountsAddOn() and
// addontest.SignInAddOn(), or ones of yours, for others.
//
// A server takes the process's add-on registry, environment, logger and
// default transport for as long as its test runs: such tests cannot run in
// parallel. To change what an add-on is given, as for a failing file store,
// wrap its Build.
package servertest

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"github.com/mustafaturan/monoflake"
	zlog "github.com/rs/zerolog/log"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/callbacks"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/internal/app"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/data/rootaccount"
	"github.com/agentrq/agentrq/backend/internal/repository/accounts"
	"github.com/agentrq/agentrq/backend/internal/service/auth"
	"github.com/agentrq/agentrq/backend/internal/service/config"
	svclog "github.com/agentrq/agentrq/backend/internal/service/log"
)

const (
	// postgresEnv is the Postgres the tests may make databases on.
	postgresEnv = "AGENTRQ_TEST_POSTGRES_DSN"
	// superadminToken signs the superadmin in, see CallAdmin.
	superadminToken = "servertest-root"
	// logTail is how many of the server's last log lines a failed test shows.
	logTail = 20
)

// Options are what a test's server has.
type Options struct {
	// AddOns are the server's add-ons, and its only ones. Each is on, unless
	// its block in Config says otherwise.
	AddOns []addon.AddOn
	// Config is laid over the server's config: YAML, by block.
	Config map[string]string
	// Hosts are more pretend hosts the server reaches, by name, such as the
	// sign-in provider of an add-on that signs people in.
	Hosts map[string]http.Handler
	// Postgres runs the server on a new database of the Postgres that
	// AGENTRQ_TEST_POSTGRES_DSN names, and skips the test when it names none.
	// The database is SQLite otherwise.
	Postgres bool
	// deletedRefresh is app.Config.DeletedRefresh, for a test with two servers.
	deletedRefresh time.Duration
}

// Server is a running server. It serves requests itself, so that a test can
// send one Call has no words for, or put it behind an httptest.Server.
type Server struct {
	// GitHub and GitLab are the pretend hosts the server reaches in place of
	// github.com and gitlab.com.
	GitHub, GitLab *Repos

	t       testing.TB
	handler http.Handler
	hosts   map[string]addon.Host
	db      *gorm.DB
	tokens  auth.TokenService
	// accounts is the store of the add-on that keeps the accounts, if any.
	accounts addon.Accounts
	// admin is the superadmin's session, once CallAdmin has signed in.
	admin string
	// outside are the hosts of the world the server reaches, by name.
	outside map[string]http.Handler

	mu   sync.Mutex
	log  bytes.Buffer
	fail func(op string, tx *gorm.DB) error
}

// Start starts the server, and stops it when the test ends.
func Start(t testing.TB, o Options) *Server {
	t.Helper()
	s, err := tryStart(t, o)
	s.must(err)
	return s
}

// tryStart is Start that answers why a server does not start.
func tryStart(t testing.TB, o Options) (*Server, error) {
	t.Helper()
	s := &Server{t: t, hosts: map[string]addon.Host{}, GitHub: newRepos(), GitLab: newRepos()}
	s.outside = s.world()
	maps.Copy(s.outside, o.Hosts)
	s.ownEnvironment()
	s.ownRegistry(o.AddOns)
	conf := s.config(o, t.TempDir())
	s.ownProcess(conf)

	cfg, err := app.Load(conf)
	if err != nil {
		return s, err
	}
	t.Cleanup(func() { cfg.DB.Close(context.Background()) })
	s.db = cfg.DB.Conn(context.Background())
	s.watchDB()
	cfg.InTest = true
	cfg.DeletedRefresh = o.deletedRefresh
	cfg.Web = fstest.MapFS{"index.html": {Data: []byte("<html><head></head><body></body></html>")}}
	a, err := app.New(cfg)
	if err != nil {
		return s, err
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = a.Shutdown(ctx)
	})
	s.handler = a.Handler()
	s.tokens = auth.NewTokenService(auth.TokenConfig{APISecret: cfg.Auth.APIJWTSecret, MCPSecret: cfg.Auth.MCPJWTSecret})
	return s, nil
}

func (s *Server) must(err error) {
	s.t.Helper()
	if err != nil {
		s.t.Fatal(err)
	}
}

// ownEnvironment runs the test without the shell's AGENTRQ_* variables, but
// for the Postgres to test on.
func (s *Server) ownEnvironment() {
	s.t.Setenv("ENV", "development")
	for _, kv := range os.Environ() {
		name, value, _ := strings.Cut(kv, "=")
		if strings.HasPrefix(name, "AGENTRQ_") && name != postgresEnv {
			s.t.Setenv(name, value) // puts it back after the test
			s.must(os.Unsetenv(name))
		}
	}
}

// ownRegistry registers the add-ons alone, each telling s the Host it is
// built with, until the test ends.
func (s *Server) ownRegistry(all []addon.AddOn) {
	before := addon.Registered()
	register := func(all []addon.AddOn) {
		addon.Reset()
		for _, a := range all {
			addon.Register(a)
		}
	}
	s.t.Cleanup(func() { register(before) })
	own := make([]addon.AddOn, len(all))
	for i, a := range all {
		build := a.Build
		a.Build = func(h addon.Host) (addon.Parts, error) {
			s.hosts[a.Name] = h
			parts, err := build(h)
			if parts.Accounts != nil {
				s.accounts = parts.Accounts
			}
			return parts, err
		}
		own[i] = a
	}
	register(own)
}

// running is the server whose test runs. The process's logger and default
// transport are set once, for good, and ask it: work a stopped server left
// behind may still read them, and would race with a test that changed them.
var (
	running atomic.Pointer[Server]
	setUp   sync.Once
)

// ownProcess has what the process logs, and the hosts it reaches, be the
// test's until it ends. A failed test shows the end of the log.
func (s *Server) ownProcess(conf config.Service) {
	setUp.Do(func() {
		svclog.Setup(conf, false)
		zlog.Logger = zlog.Logger.Output(logger{os.Stderr})
		http.DefaultTransport = transport{http.DefaultTransport}
	})
	before := running.Swap(s)
	s.t.Cleanup(func() {
		running.Store(before)
		if s.t.Failed() {
			lines := strings.Split(strings.TrimSpace(s.rawLog()), "\n")
			s.t.Logf("the server's log ends:\n%s", strings.Join(lines[max(0, len(lines)-logTail):], "\n"))
		}
	})
}

// logger writes to the running server's log, or on to what was there.
type logger struct{ before io.Writer }

func (l logger) Write(p []byte) (int, error) {
	s := running.Load()
	if s == nil {
		return l.before.Write(p)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.log.Write(p)
}

// watchDB has every statement ask FailDB's function first. It is set before
// the server starts: its own work would race with a callback added later.
func (s *Server) watchDB() {
	ask := func(op string) func(*gorm.DB) {
		return func(tx *gorm.DB) {
			s.mu.Lock()
			fail := s.fail
			s.mu.Unlock()
			if fail != nil && !tx.DryRun { // a subquery's is made for the text of it alone
				if op == "query" || op == "row" {
					callbacks.BuildQuerySQL(tx) // as gorm does next, unless it is there
				}
				if err := fail(op, tx); err != nil {
					_ = tx.AddError(err)
				}
			}
		}
	}
	const name = "servertest:fail"
	on := s.db.Callback()
	for _, err := range []error{
		on.Create().Before("gorm:create").Register(name, ask("create")),
		on.Query().Before("gorm:query").Register(name, ask("query")),
		on.Update().Before("gorm:update").Register(name, ask("update")),
		on.Delete().Before("gorm:delete").Register(name, ask("delete")),
		on.Row().Before("gorm:row").Register(name, ask("row")),
		on.Raw().Before("gorm:raw").Register(name, ask("raw")),
	} {
		s.must(err)
	}
}

// FailDB asks when, before each statement on the server's database, for the
// error it fails with; nil lets it run. op is gorm's word for it: create,
// query, update, delete, row (Scan and Rows) or raw (Exec). tx.Statement.Table
// is its table, and tx.Statement.SQL the statement of a read or of a raw one.
// Statements ask at once, from the server's own work and the test's too. A nil
// when stops the failures.
func (s *Server) FailDB(when func(op string, tx *gorm.DB) error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.fail = when
}

// config is the development config with the test's own folder, database and
// pretend hosts, then the add-ons on, then what the test asks for.
func (s *Server) config(o Options, dir string) config.Service {
	_, file, _, _ := runtime.Caller(0)
	cfg, err := config.NewFS(os.DirFS(filepath.Join(filepath.Dir(file), "..", "..", "cmd", "server")))
	s.must(err)
	overlay := func(blocks map[string]any) {
		raw := make(map[string][]byte, len(blocks))
		for name, block := range blocks {
			if text, ok := block.(string); ok {
				raw[name] = []byte(text)
				continue
			}
			raw[name], _ = json.Marshal(block) // JSON is YAML
		}
		cfg, err = config.Overlay(cfg, raw)
		s.must(err)
	}

	own := map[string]any{
		"auth":    map[string]any{"apiJwtSecret": "servertest-api", "mcpJwtSecret": "servertest-mcp", "secretsEncryptionKey": "servertest-secrets-key-32-bytes!", "rootAccessToken": superadminToken},
		"storage": map[string]any{"dir": dir},
		// A test's calls come at once, all from one address.
		"ddos":      map[string]any{"enabled": false},
		"ratelimit": map[string]any{"enabled": false},
		"githubApp": githubApp(),
		"gitlabApp": gitlabApp(),
		// The database is thrown away: nothing waits for the disk.
		"sqlite": map[string]any{"dsn": "file:" + filepath.Join(dir, "agentrq.db") +
			"?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_pragma=synchronous(OFF)&_txlock=immediate"},
	}
	if o.Postgres {
		own["postgres"] = map[string]any{"enabled": true, "dsn": s.newPostgres()}
	}
	for _, a := range o.AddOns {
		own[a.Block] = map[string]any{"enabled": true}
	}
	overlay(own)
	asked := make(map[string]any, len(o.Config))
	for name, text := range o.Config {
		asked[name] = text
	}
	overlay(asked)
	return cfg
}

// newPostgres makes a database on the Postgres to test on, dropped after the
// test, and answers its DSN.
func (s *Server) newPostgres() string {
	dsn := os.Getenv(postgresEnv)
	if dsn == "" {
		s.t.Skip(postgresEnv + " is not set")
	}
	admin, err := gorm.Open(postgres.Open(dsn), &gorm.Config{})
	s.must(err)
	name := fmt.Sprintf("servertest_%d", time.Now().UnixNano())
	s.must(admin.Exec("CREATE DATABASE " + name).Error)
	s.t.Cleanup(func() {
		admin.Exec("DROP DATABASE " + name + " WITH (FORCE)")
		if db, err := admin.DB(); err == nil {
			_ = db.Close()
		}
	})
	return dsn + " dbname=" + name
}

// Host is what the server gave the add-on it knows by name.
func (s *Server) Host(name string) addon.Host {
	s.t.Helper()
	h, ok := s.hosts[name]
	if !ok {
		s.t.Fatalf("the server built no add-on %q: it is not in Options.AddOns, or is off", name)
	}
	return h
}

// DB is the server's database.
func (s *Server) DB() *gorm.DB { return s.db }

// AddUser makes an account, its address name@example.com, wherever the server
// keeps them. It is a row and no sign-up: no hook runs. addon.RootAccountID
// makes root's, with root's own address. Only an add-on keeps any other: a
// test that needs one has addontest.AccountsAddOn, or its own, in its
// Options.
func (s *Server) AddUser(id int64, name string) {
	s.t.Helper()
	store, err := accounts.Choose(s.db, s.accounts)
	s.must(err)
	now, email := time.Now(), strings.ToLower(name)+"@example.com"
	if id == addon.RootAccountID {
		email = rootaccount.Email
	}
	s.must(store.Create(s.db, addon.Account{ID: id, Name: name, Email: email, CreatedAt: now, UpdatedAt: now}))
}

// AddWorkspace makes a workspace of the account's.
func (s *Server) AddWorkspace(id, userID int64, name string) {
	s.t.Helper()
	s.must(s.db.Create(&model.Workspace{ID: id, UserID: userID, Name: name}).Error)
}

// SignIn makes r a request of the account's, as its browser sends it.
func (s *Server) SignIn(r *http.Request, userID int64) {
	s.t.Helper()
	// Root's session names it, as its sign-in's does: no add-on is asked.
	email := ""
	if userID == addon.RootAccountID {
		email = rootaccount.Email
	}
	id := monoflake.ID(userID).String()
	token, err := s.tokens.CreateToken(id, id, email, "", "")
	s.must(err)
	r.AddCookie(&http.Cookie{Name: "at", Value: token})
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) { s.handler.ServeHTTP(w, r) }

// Call sends a request to the REST API as the account, or as nobody when
// userID is 0, and answers its status and body. path is the one under
// /api/v1; body, when there is one, is JSON.
func (s *Server) Call(userID int64, method, path, body string) (int, string) {
	s.t.Helper()
	return s.send(method, "/api/v1"+path, body, func(r *http.Request) {
		if userID != 0 {
			s.SignIn(r, userID)
		}
	})
}

// CallAdmin sends a request to the admin pages' API as the superadmin, and
// answers its status and body. path is the one under /admin/v1, such as an
// add-on's /addons/<name>/...; body, when there is one, is JSON.
func (s *Server) CallAdmin(method, path, body string) (int, string) {
	s.t.Helper()
	if s.admin == "" {
		var in struct{ Token string }
		status, got := s.send(http.MethodPost, "/auth/admin/login", `{"rootToken":"`+superadminToken+`"}`, func(*http.Request) {})
		if _ = json.Unmarshal([]byte(got), &in); in.Token == "" {
			s.t.Fatalf("the superadmin's sign-in: %d %s", status, got)
		}
		s.admin = in.Token
	}
	return s.send(method, "/admin/v1"+path, body, func(r *http.Request) { r.Header.Set("Authorization", "Bearer "+s.admin) })
}

func (s *Server) send(method, path, body string, as func(*http.Request)) (int, string) {
	r := httptest.NewRequest(method, "http://localhost"+path, strings.NewReader(body))
	if body != "" {
		r.Header.Set("Content-Type", "application/json")
	}
	as(r)
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	return w.Code, w.Body.String()
}

// Log is every line the server has logged, its audit lines among them.
func (s *Server) Log() []map[string]any {
	s.t.Helper()
	var out []map[string]any
	for _, line := range strings.Split(s.rawLog(), "\n") {
		var fields map[string]any
		if json.Unmarshal([]byte(line), &fields) == nil {
			out = append(out, fields)
		}
	}
	return out
}

func (s *Server) rawLog() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.log.String()
}
