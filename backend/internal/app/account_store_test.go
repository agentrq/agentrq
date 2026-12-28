// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mustafaturan/monoflake"
	"gorm.io/gorm"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/addon/addontest"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/data/rootaccount"
	"github.com/agentrq/agentrq/backend/internal/repository/accounts"
	"github.com/agentrq/agentrq/backend/internal/service/auth"
	"github.com/agentrq/agentrq/backend/internal/service/config"
)

// overlaid lays blocks over the app's config.
func overlaid(t *testing.T, blocks map[string]string) func(*Config) {
	return func(cfg *Config) {
		raw := map[string][]byte{}
		for name, block := range blocks {
			raw[name] = []byte(block)
		}
		svc, err := config.Overlay(cfg.ConfigSvc, raw)
		if err != nil {
			t.Fatal(err)
		}
		cfg.ConfigSvc = svc
	}
}

// createdRec is an add-on, off, that hears of what is created.
type createdRec struct {
	mu      sync.Mutex
	objects []addon.Object
	users   []int64
}

func (r *createdRec) addOn() addon.AddOn {
	return addon.AddOn{Name: "created", Block: "created", Defaults: []byte("enabled: false\n"),
		Build: func(addon.Host) (addon.Parts, error) { return addon.Parts{}, nil },
		Hooks: addon.Hooks{
			AccountCreated: func(_ *gorm.DB, a addon.Account) error {
				r.mu.Lock()
				defer r.mu.Unlock()
				r.users = append(r.users, a.ID)
				return nil
			},
			ObjectCreated: func(_ *gorm.DB, o addon.Object) error {
				r.mu.Lock()
				defer r.mu.Unlock()
				r.objects = append(r.objects, o)
				return nil
			},
		}}
}

// took is what was created since the last call.
func (r *createdRec) took() (objects []addon.Object, users []int64) {
	r.mu.Lock()
	defer r.mu.Unlock()
	objects, users = r.objects, r.users
	r.objects, r.users = nil, nil
	return objects, users
}

// keptOn runs fn on a new server with an add-on keeping the accounts.
func keptOn(t *testing.T, fn func(t *testing.T, configure func(*Config), store addon.Accounts, others ...addon.AddOn)) {
	fn(t, overlaid(t, map[string]string{"addontest": "enabled: true\n"}), accounts.WithRoot(addontest.Accounts{}), addontest.AccountsAddOn())
}

// Signing up, being the account and deleting it, with an add-on keeping the
// accounts.
func TestAnAccountsLifeInEachStore(t *testing.T) {
	keptOn(t, func(t *testing.T, configure func(*Config), store addon.Accounts, others ...addon.AddOn) {
		rec := &createdRec{}
		p := &provider{}
		withAddOns(t, append(others, rec.addOn(), p.addOn())...)
		a := newTestApp(t, configure, p.configure)
		db := a.db.Conn(context.Background())
		if db.Migrator().HasTable(addon.AccountsTable) {
			t.Fatal("the server made a users table")
		}

		if res := p.signIn(t, a, "Ada@example.com"); !signedInTo(res) {
			t.Fatalf("signing up: %d %s", res.Code, res.Body)
		}
		ada, err := store.ByEmail(db, "Ada@example.com")
		if err != nil || ada.Name != "New" || ada.CreatedAt.IsZero() {
			t.Fatalf("the account: %+v, %v", ada, err)
		}
		objects, users := rec.took()
		if !slices.Equal(users, []int64{ada.ID}) || len(objects) != 1 || objects[0].Type != addon.ObjectWorkspace || objects[0].UserID != ada.ID {
			t.Errorf("a sign-up created %v and %v", users, objects)
		}
		if res := p.signIn(t, a, "Ada@example.com"); !signedInTo(res) {
			t.Errorf("signing in again: %d %s", res.Code, res.Body)
		}
		if objects, users := rec.took(); len(objects)+len(users) != 0 {
			t.Errorf("a second sign-in created %v and %v", users, objects)
		}
		if code, body := signedIn(t, a, ada.ID, "GET", "/api/v1/auth/user", nil); code != 200 {
			t.Errorf("GET /auth/user = %d %s", code, body)
		}

		if code, body := signedIn(t, a, ada.ID, "DELETE", "/api/v1/account", map[string]any{"confirmation": "DELETE ALL MY DATA"}); code != 204 {
			t.Fatalf("DELETE /account = %d %s", code, body)
		}
		if code, _ := signedIn(t, a, ada.ID, "GET", "/api/v1/workspaces", nil); code != 401 {
			t.Errorf("a session of the deleted account: %d, want 401", code)
		}
		var gone addon.Account
		for deadline := time.Now().Add(10 * time.Second); gone.ClearedAt == nil && time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
			if gone, err = store.Deleted(db, ada.ID); err != nil {
				t.Fatal(err)
			}
		}
		if gone.ClearedAt == nil || gone.Email != model.DeletedEmail(ada.ID) || gone.Name != "" || gone.Picture != "" {
			t.Errorf("the row kept: %+v", gone)
		}
		if res := p.signIn(t, a, "Ada@example.com"); !signedInTo(res) {
			t.Fatalf("signing up again: %d %s", res.Code, res.Body)
		}
		if again, err := store.ByEmail(db, "Ada@example.com"); err != nil || again.ID == ada.ID {
			t.Errorf("the second account: %+v, %v", again, err)
		}
	})
}

// oldUsers makes the users table an earlier release kept the accounts in,
// with an account under each address and its supervisor workspace, and
// answers their ids.
func oldUsers(t *testing.T, db *gorm.DB, emails ...string) []int64 {
	t.Helper()
	var ids []int64
	for i, email := range emails {
		id := int64(5_001 + i)
		ids = append(ids, id)
		seedOldUsers(t, db, model.User{ID: id, Email: email, CreatedAt: time.Now(), UpdatedAt: time.Now()})
		if err := db.Create(&model.Workspace{ID: id + 100, UserID: id, Name: model.SupervisorWorkspaceName}).Error; err != nil {
			t.Fatal(err)
		}
	}
	return ids
}

// A server whose accounts an add-on moved, on every database, and then runs
// without that add-on: root's account is there with all it had, the users
// table is not, nobody can sign up, and who was deleted stays signed out.
func TestRootWorksWithTheUsersTableGone(t *testing.T) {
	for name, configure := range map[string]func(t *testing.T) func(*Config){
		"sqlite":   func(*testing.T) func(*Config) { return func(*Config) {} },
		"postgres": func(t *testing.T) func(*Config) { return withPostgres(t, freshPostgres(t)) },
	} {
		t.Run(name, func(t *testing.T) { rootWithoutUsers(t, configure(t)) })
	}
}

func withPostgres(t *testing.T, dsn string) func(*Config) {
	return overlaid(t, map[string]string{"postgres": `{"enabled":true,"dsn":"` + dsn + `"}`})
}

func rootWithoutUsers(t *testing.T, configure func(*Config)) {
	t.Setenv("AGENTRQ_AUTH_ROOT_LOGIN_ENABLED", "true")
	t.Setenv("AGENTRQ_AUTH_ROOT_ACCESS_TOKEN", "let-root-in")
	p := &provider{}
	withAddOns(t, addontest.AccountsAddOn(), p.addOn())
	cfg := testConfig(t, configure, p.configure)
	cfg.InTest = true // or a start replaces the logger the test reads
	log := captureLog(t)
	during := func(enabled bool, fn func(a *App)) {
		t.Helper()
		cfg := cfg
		overlaid(t, map[string]string{"addontest": fmt.Sprintf("enabled: %v\n", enabled)})(&cfg)
		a, err := New(cfg)
		if err != nil {
			t.Fatal(err)
		}
		defer func() {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			if err := a.Shutdown(ctx); err != nil {
				t.Error(err)
			}
		}()
		fn(a)
	}
	rootIn := func(a *App) {
		t.Helper()
		if rec := asRequest(a, http.MethodPost, "/api/v1/auth/root/login", `{"rootToken":"let-root-in"}`, nil); rec.Code != http.StatusOK {
			t.Fatalf("root sign-in = %d %s", rec.Code, rec.Body)
		}
	}
	workspaces := func(a *App) []string {
		t.Helper()
		code, body := signedIn(t, a, rootaccount.ID, http.MethodGet, "/api/v1/workspaces", nil)
		var list struct{ Workspaces []struct{ Name string } }
		if err := json.Unmarshal([]byte(body), &list); code != 200 || err != nil {
			t.Fatalf("root's workspaces: %d %s", code, body)
		}
		var names []string
		for _, w := range list.Workspaces {
			names = append(names, w.Name)
		}
		slices.Sort(names)
		return names
	}
	want := []string{"mine", model.SupervisorWorkspaceName}

	var ada, bob, carl int64
	during(false, func(a *App) {
		rootIn(a)
		if code, body := signedIn(t, a, rootaccount.ID, http.MethodPost, "/api/v1/workspaces", map[string]any{"workspace": map[string]any{"name": "mine"}}); code != 201 {
			t.Fatalf("create a workspace: %d %s", code, body)
		}
		// The people of an earlier release, Carl deleted there on his row
		// alone, as one before account_deletions left it.
		db := a.db.Conn(context.Background())
		ids := oldUsers(t, db, "ada@example.com", "bob@example.com", "carl@example.com")
		ada, bob, carl = ids[0], ids[1], ids[2]
		if err := db.Model(&model.User{}).Where("id = ?", carl).UpdateColumns(map[string]any{
			"email": model.DeletedEmail(carl), "deleted_at": time.Now()}).Error; err != nil {
			t.Fatal(err)
		}
	})
	during(true, func(a *App) {
		db := a.db.Conn(context.Background())
		if db.Migrator().HasTable(addon.AccountsTable) {
			t.Fatal("the add-on left the users table")
		}
		rootIn(a)
		if got := workspaces(a); !slices.Equal(got, want) {
			t.Errorf("root's workspaces after the move: %v, want %v", got, want)
		}
		if res := p.signIn(t, a, "ada@example.com"); !signedInTo(res) {
			t.Errorf("Ada after the move: %d %s", res.Code, res.Body)
		}
		if n, err := (addontest.Accounts{}).Count(db); err != nil || n != 2 {
			t.Errorf("%d accounts moved, %v", n, err)
		}
		if code, body := signedIn(t, a, bob, "DELETE", "/api/v1/account", map[string]any{"confirmation": "DELETE ALL MY DATA"}); code != 204 {
			t.Fatalf("Bob's DELETE /account = %d %s", code, body)
		}
	})
	const onlyRoot = "accounts other than root are kept and not used"
	if strings.Contains(log.String(), onlyRoot) {
		t.Error("warned with everybody able to sign in")
	}
	for range 2 { // and the start after it makes no users table either
		log.Reset()
		during(false, func(a *App) {
			// Ada alone: Bob and Carl are deleted.
			if got := log.String(); !strings.Contains(got, onlyRoot) || !strings.Contains(got, `"accounts":1`) || !strings.Contains(got, "first make one start") {
				t.Errorf("a start with only root said nothing of it:\n%s", got)
			}
			if a.db.Conn(context.Background()).Migrator().HasTable(addon.AccountsTable) {
				t.Fatal("the users table is back")
			}
			rootIn(a)
			rootIn(a)
			if got := workspaces(a); !slices.Equal(got, want) {
				t.Errorf("root's workspaces with the add-on off: %v, want %v", got, want)
			}
			if code, body := signedIn(t, a, rootaccount.ID, http.MethodDelete, "/api/v1/account", map[string]any{"confirmation": "DELETE ALL MY DATA"}); code < 400 {
				t.Errorf("root deleted its account: %d %s", code, body)
			}
			for _, email := range []string{"ada@example.com", "new@example.com"} {
				if res := p.signIn(t, a, email); res.Code != http.StatusForbidden || signedInTo(res) || !strings.Contains(res.Body.String(), "account") {
					t.Errorf("%s signing in: %d %s, want 403", email, res.Code, res.Body)
				}
			}
			for who, id := range map[string]int64{"Bob": bob, "Carl": carl} {
				if code, _ := signedIn(t, a, id, "GET", "/api/v1/workspaces", nil); code != 401 {
					t.Errorf("%s, deleted before: %d, want 401", who, code)
				}
			}
		})
	}
	// Its license over, an add-on that also signs people in is on and not
	// built. No line of the start says to turn it off.
	lapsed := addontest.AccountsAddOn()
	lapsed.SignsIn = true
	lapsed.Build = func(addon.Host) (addon.Parts, error) { return addon.Parts{}, addon.ErrNotLicensed }
	withAddOns(t, lapsed)
	log.Reset()
	during(true, func(a *App) {
		rootIn(a)
		if got := log.String(); !strings.Contains(got, "turning it off brings nobody back") || !strings.Contains(got, "first make one start") {
			t.Errorf("a start with the license over:\n%s", got)
		}
	})
	withAddOns(t, addontest.AccountsAddOn(), p.addOn())
	// Turned on again, everybody is as they were.
	during(true, func(a *App) {
		if res := p.signIn(t, a, "ada@example.com"); !signedInTo(res) {
			t.Errorf("Ada with the add-on on again: %d %s", res.Code, res.Body)
		}
		if again, err := (addontest.Accounts{}).ByEmail(a.db.Conn(context.Background()), "ada@example.com"); err != nil || again.ID != ada {
			t.Errorf("Ada's account: %+v, %v, want id %d", again, err, ada)
		}
	})
}

// On a new server an add-on keeps the accounts of, root's account is made by
// nobody, and yet it has its supervisor workspace, once.
func TestRootsWorkspaceWithNoRow(t *testing.T) {
	t.Setenv("AGENTRQ_AUTH_ROOT_LOGIN_ENABLED", "true")
	t.Setenv("AGENTRQ_AUTH_ROOT_ACCESS_TOKEN", "let-root-in")
	rec := &createdRec{}
	withAddOns(t, addontest.AccountsAddOn(), rec.addOn())
	a := newTestApp(t, overlaid(t, map[string]string{"addontest": "enabled: true\n"}))
	for range 2 {
		if rec := asRequest(a, http.MethodPost, "/api/v1/auth/root/login", `{"rootToken":"let-root-in"}`, nil); rec.Code != http.StatusOK {
			t.Fatalf("root sign-in = %d %s", rec.Code, rec.Body)
		}
	}
	var made []model.Workspace
	if err := a.db.Conn(context.Background()).Find(&made).Error; err != nil || len(made) != 1 || made[0].UserID != rootaccount.ID || made[0].Name != model.SupervisorWorkspaceName {
		t.Errorf("root's workspaces: %+v, %v", made, err)
	}
	if objects, users := rec.took(); len(users) != 0 || len(objects) != 1 || objects[0].UserID != rootaccount.ID {
		t.Errorf("root's sign-in was heard as %v and %v, want its workspace alone", users, objects)
	}
}

// An add-on that keeps the accounts beside the server's own table, or beside
// another add-on that does, stops the start: accounts would be lost.
func TestAStartWithTwoAccountStoresStops(t *testing.T) {
	keeps := func(name string) addon.AddOn {
		return addon.AddOn{Name: name, Block: name, Defaults: []byte("enabled: false\n"),
			Build: func(addon.Host) (addon.Parts, error) { return addon.Parts{Accounts: addontest.Accounts{}}, nil }}
	}
	withAddOns(t, keeps("one"), keeps("two"))
	old := testConfig(t, overlaid(t, map[string]string{"one": "enabled: true\n"}))
	db, err := openMigratedDatabase(old.ConfigSvc)
	if err != nil {
		t.Fatal(err)
	}
	seedOldUsers(t, db.Conn(context.Background()), model.User{ID: 5, Email: "a@example.com"})
	db.Close(context.Background())
	if _, err := New(old); !errors.Is(err, accounts.ErrNotMoved) {
		t.Errorf("beside the users table: %v, want ErrNotMoved", err)
	}
	both := overlaid(t, map[string]string{"one": "enabled: true\n", "two": "enabled: true\n"})
	if _, err := New(testConfig(t, both)); err == nil || !strings.Contains(err.Error(), "add-on two: one keeps the accounts already") {
		t.Errorf("two add-ons: %v", err)
	}
}

// Whatever makes a top-level object, a person, an agent, a supervisor or a
// machine, the hook of an add-on that is off hears of it once. Skill imports
// are in addon/servertest, and sign-ups above.
func TestEveryWayToMakeAnObjectIsHeardOf(t *testing.T) {
	rec := &createdRec{}
	withAddOns(t, rec.addOn())
	a := newTestApp(t, func(cfg *Config) { cfg.Hooks.AllowUserHooks, cfg.InTest = true, true }, keepingAccounts(t), signingIn(t))
	db := a.db.Conn(context.Background())
	const user = int64(6_001)
	if err := testAccounts().Create(db, addon.Account{ID: user, Email: "ada@example.com", Name: "Ada"}); err != nil {
		t.Fatal(err)
	}
	b62 := func(id int64) string { return monoflake.ID(id).String() }
	heard := func(way string, want addon.ObjectType) string {
		t.Helper()
		objects, _ := rec.took()
		if len(objects) != 1 || objects[0].Type != want || objects[0].UserID != user || objects[0].ID == 0 {
			t.Fatalf("%s was heard as %+v, want one %s", way, objects, want)
		}
		return b62(objects[0].ID)
	}
	post := func(want addon.ObjectType, path string, body any) (string, string) {
		t.Helper()
		code, res := signedIn(t, a, user, http.MethodPost, "/api/v1"+path, body)
		if code >= 300 {
			t.Fatalf("POST %s = %d %s", path, code, res)
		}
		return heard("POST "+path, want), res
	}

	ws, _ := post(addon.ObjectWorkspace, "/workspaces", map[string]any{"workspace": map[string]any{"name": "site"}})
	post(addon.ObjectWorkspace, "/workspaces/"+ws+"/forks", map[string]any{"name": "site-fork"})
	event, _ := post(addon.ObjectEvent, "/events", map[string]any{"name": "ci_failed"})
	post(addon.ObjectWorkflow, "/workflows", map[string]any{"name": "ship", "startEventId": event})
	post(addon.ObjectPano, "/pano", map[string]any{"title": "Plan", "markdown": "# Plan"})

	wasm, err := fixtureHook()
	if err != nil {
		t.Fatal(err)
	}
	var zipped bytes.Buffer
	z := gzip.NewWriter(&zipped)
	if _, err := z.Write(wasm); err != nil || z.Close() != nil {
		t.Fatal("zip the hook", err)
	}
	upload := asRequest(a, http.MethodPost, "/api/v1/hooks", zipped.String(), func(r *http.Request) {
		cookie("at", newTestToken(t, auth.NewTokenService(auth.TokenConfig{APISecret: "acp-test-secret", MCPSecret: "acp-test-secret"}), b62(user)))(r)
		r.Header.Set("Content-Type", "application/wasm")
		r.Header.Set("Content-Encoding", "gzip")
	})
	if upload.Code >= 300 {
		t.Fatalf("POST /hooks = %d %s", upload.Code, upload.Body)
	}
	hook := heard("POST /hooks", addon.ObjectHook)
	post(addon.ObjectHookRegistration, "/hooks/registrations", map[string]any{"name": "ci", "enabled": true, "hookId": hook,
		"inputs": map[string]string{"secret": "s", "mode": "echo"}, "routes": map[string]string{"ci.failed": event}})

	code, res := signedIn(t, a, user, http.MethodPost, "/api/v1/machines/codes", map[string]any{})
	var enrolment struct{ Code string }
	if err := json.Unmarshal([]byte(res), &enrolment); code >= 300 || err != nil {
		t.Fatalf("an enrolment code: %d %s", code, res)
	}
	if rec := asRequest(a, http.MethodPost, "/api/v1/machines/enroll", `{"code":"`+enrolment.Code+`","name":"pi"}`, nil); rec.Code >= 300 {
		t.Fatalf("enrolling: %d %s", rec.Code, rec.Body)
	}
	heard("enrolling a machine", addon.ObjectMachine)

	agent := connectPinAgent(t, a, user, monoflake.IDFromBase62(ws).Int64(), "claude-code")
	rec.took()
	for _, tc := range []struct {
		tool, action string
		payload      map[string]any
		want         addon.ObjectType
	}{
		{"skills", "save", map[string]any{"uri": "skill://ship/SKILL.md", "content": "---\nname: ship\ndescription: Ships.\n---\nsteps"}, addon.ObjectSkill},
		{"pano", "save", map[string]any{"title": "From an agent", "markdown": "hi"}, addon.ObjectPano},
	} {
		if text, refused := agent.tool(tc.tool, tc.action, tc.payload); refused {
			t.Fatalf("%s %s: %s", tc.tool, tc.action, text)
		}
		heard("an agent's "+tc.tool+" "+tc.action, tc.want)
	}
	if text, refused := agent.tool("skills", "save", map[string]any{"uri": "skill://ship/more.md", "content": "more"}); refused {
		t.Fatal(text)
	}
	if objects, _ := rec.took(); len(objects) != 0 {
		t.Errorf("a file of a skill already there was heard as %+v", objects)
	}

	supervisor := map[string]any{"name": model.SupervisorWorkspaceName}
	sup, _ := post(addon.ObjectWorkspace, "/workspaces", map[string]any{"workspace": supervisor})
	token, err := auth.NewTokenService(auth.TokenConfig{APISecret: "acp-test-secret", MCPSecret: "acp-test-secret"}).CreateSupervisorLaunchToken(b62(user), "", sup, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		tool, action string
		payload      map[string]any
		want         addon.ObjectType
	}{
		{"workspace", "create", map[string]any{"name": "from-supervisor", "description": "d"}, addon.ObjectWorkspace},
		{"workspace", "fork", map[string]any{"workspaceId": ws, "name": "another-fork"}, addon.ObjectWorkspace},
		{"events", "create", map[string]any{"name": "deployed", "payloadGuidelines": "the version"}, addon.ObjectEvent},
		{"workflows", "create", map[string]any{"name": "release", "description": "d", "startEventId": event}, addon.ObjectWorkflow},
	} {
		body, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": map[string]any{
			"name": tc.tool, "arguments": map[string]any{"action": tc.action, "payload": tc.payload}}})
		if _, _, res := staticMCPPost(a, "http://localhost/mcp", token, "", string(body)); strings.Contains(res, `"isError":true`) || !strings.Contains(res, `"result"`) {
			t.Fatalf("supervisor %s %s = %s", tc.tool, tc.action, res)
		}
		heard("the supervisor's "+tc.tool+" "+tc.action, tc.want)
	}
}

// A start that cannot tell where the accounts are, or record root's or the
// deleted ones, stops: it would take the accounts for gone.
func TestAStartThatCannotFindTheAccountsStops(t *testing.T) {
	cfg := testConfig(t)
	db, err := openMigratedDatabase(cfg.ConfigSvc)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	defer db.Close(ctx)
	conn, boom := db.Conn(ctx), errors.New("boom")
	if err := errors.Join(conn.AutoMigrate(&model.User{}), conn.Create(&model.User{ID: rootaccount.ID, Email: rootaccount.Email}).Error); err != nil {
		t.Fatal(err)
	}
	var failing string
	if err := conn.Callback().Create().Before("gorm:create").Register("test:record", func(tx *gorm.DB) {
		if failing == "record" && tx.Statement.Table == "root_accounts" {
			_ = tx.AddError(boom)
		}
	}); err != nil {
		t.Fatal(err)
	}
	for _, on := range []func(string, func(*gorm.DB)) error{conn.Callback().Row().Before("gorm:row").Register, conn.Callback().Query().Before("gorm:query").Register} {
		if err := on("test:find", func(tx *gorm.DB) {
			if failing == "find" && slices.Contains(tx.Statement.Vars, any(addon.AccountsTable)) && strings.HasPrefix(tx.Statement.SQL.String(), "SELECT count(*) FROM sqlite_master WHERE type = 'table' AND name = ?") {
				_ = tx.AddError(boom)
			}
		}); err != nil {
			t.Fatal(err)
		}
	}
	if err := conn.Callback().Raw().Before("gorm:raw").Register("test:deletions", func(tx *gorm.DB) {
		if failing == "deletions" && strings.HasPrefix(tx.Statement.SQL.String(), "INSERT INTO account_deletions") {
			_ = tx.AddError(boom)
		}
	}); err != nil {
		t.Fatal(err)
	}
	for _, failing = range []string{"find", "record", "deletions"} {
		if err := migrateSchema(conn); !errors.Is(err, boom) {
			t.Errorf("migrating, with no %s: %v", failing, err)
		}
	}
	// And where an add-on would keep them, before it does.
	withAddOns(t, addon.AddOn{Name: "one", Block: "one", Defaults: []byte("enabled: false\n"),
		Build: func(addon.Host) (addon.Parts, error) { return addon.Parts{Accounts: addontest.Accounts{}}, nil }})
	overlaid(t, map[string]string{"one": "enabled: true\n"})(&cfg)
	failing = "find"
	cfg.DB = db
	if _, err := New(cfg); !errors.Is(err, boom) || !strings.HasPrefix(err.Error(), "accounts: ") {
		t.Errorf("starting: %v", err)
	}
}
