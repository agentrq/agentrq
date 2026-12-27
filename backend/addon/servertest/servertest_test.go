// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package servertest

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/mustafaturan/monoflake"
	zlog "github.com/rs/zerolog/log"
	"gorm.io/gorm"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/addon/addontest"
	"github.com/agentrq/agentrq/backend/audit"
)

const (
	alice, bob = int64(482467435371298817), int64(482467435371298818)
	api, web   = int64(1001), int64(2001)
)

// note is the probe add-on's table.
type note struct {
	ID     int64 `gorm:"primaryKey;autoIncrement:false"`
	UserID int64
	Text   string
}

func (note) TableName() string { return "addon_probe_notes" }

// probe is an add-on with a little of what add-ons have: a table, and routes
// that read and write it.
func probe() addon.AddOn {
	return addon.AddOn{
		Name: "probe", Block: "probe", Defaults: []byte("enabled: false\n"), Models: []any{&note{}},
		Build: func(h addon.Host) (addon.Parts, error) {
			user := func(c fiber.Ctx) int64 { return monoflake.IDFromBase62(h.AccountID(c)).Int64() }
			return addon.Parts{Routes: func(r fiber.Router) {
				r.Get("/probe/notes", func(c fiber.Ctx) error {
					all := []note{}
					if err := h.DB(c.Context()).Where("user_id = ?", user(c)).Find(&all).Error; err != nil {
						return c.Status(http.StatusInternalServerError).SendString(err.Error())
					}
					return c.JSON(all)
				}).Name("probe_note:list")
				r.Post("/probe/notes", func(c fiber.Ctx) error {
					h.Audit(c, "probe.note.create").Msg("note made")
					return h.DB(c.Context()).Create(&note{ID: h.NextID(), UserID: user(c), Text: string(c.Body())}).Error
				}).Name("probe_note:create")
			}}, nil
		},
	}
}

// keeping is all after the add-on that keeps the accounts, which a test with
// people needs.
func keeping(all ...addon.AddOn) []addon.AddOn {
	return append([]addon.AddOn{addontest.AccountsAddOn()}, all...)
}

// start is a server with the probe on, Alice's workspace api and Bob's web.
func start(t testing.TB, o Options) *Server {
	t.Helper()
	o.AddOns = keeping(append(o.AddOns, addontest.SignInAddOn(), probe())...)
	s := Start(t, o)
	s.AddUser(alice, "Alice")
	s.AddUser(bob, "Bob")
	s.AddWorkspace(api, alice, "api")
	s.AddWorkspace(web, bob, "web")
	return s
}

func b62(id int64) string { return monoflake.ID(id).String() }

const skillMD = "---\nname: deploy\ndescription: Deploys.\n---\n# deploy\n"

// The same test on both databases: people call an add-on's routes, an agent
// uses the workspace's tools, a statement is made to fail, and the log says
// who did what.
func TestAnAddOnOnTheServer(t *testing.T) {
	for _, onPostgres := range []bool{false, true} {
		t.Run(fmt.Sprintf("postgres=%v", onPostgres), func(t *testing.T) {
			s := start(t, Options{Postgres: onPostgres})
			if got := s.DB().Name(); (got == "postgres") != onPostgres {
				t.Fatalf("the database is %s", got)
			}

			if status, body := s.Call(alice, "POST", "/probe/notes", `"hi"`); status != http.StatusOK {
				t.Fatalf("Alice's note: %d %s", status, body)
			}
			if _, body := s.Call(alice, "GET", "/probe/notes", ""); !strings.Contains(body, `"Text":"\"hi\""`) {
				t.Errorf("Alice reads %s", body)
			}
			if _, body := s.Call(bob, "GET", "/probe/notes", ""); body != "[]" {
				t.Errorf("Bob reads %s", body)
			}
			if status, _ := s.Call(0, "GET", "/probe/notes", ""); status != http.StatusUnauthorized {
				t.Errorf("nobody reads the notes: %d", status)
			}
			if !slices.ContainsFunc(s.Log(), func(l map[string]any) bool { return l["action"] == "probe.note.create" && l["user_id"] == b62(alice) }) {
				t.Errorf("the log has no line of Alice's note: %v", s.Log())
			}

			agent := s.Agent(alice, api)
			if text, refused := agent.Tool("skills", "save", map[string]any{"uri": "skill://deploy", "content": skillMD}); refused {
				t.Fatal(text)
			}
			if text, refused := agent.Tool("skills", "load", map[string]any{"uri": "skill://deploy"}); refused || !strings.Contains(text, "# deploy") {
				t.Errorf("the agent reads %v %s", refused, text)
			}
			if text, refused := agent.Tool("skills", "save", map[string]any{"uri": "skill://Bad Name", "content": skillMD}); !refused {
				t.Errorf("a bad name was saved: %s", text)
			}

			s.FailDB(func(op string, tx *gorm.DB) error {
				if op == "query" && tx.Statement.Table == "addon_probe_notes" && strings.Contains(tx.Statement.SQL.String(), "user_id") {
					return errors.New("injected")
				}
				return nil
			})
			if status, body := s.Call(alice, "GET", "/probe/notes", ""); status != http.StatusInternalServerError || body != "injected" {
				t.Errorf("a failed read answered %d %s", status, body)
			}
			s.FailDB(nil)
			if status, _ := s.Call(alice, "GET", "/probe/notes", ""); status != http.StatusOK {
				t.Errorf("a read answered %d after the failures stopped", status)
			}
		})
	}
}

// An add-on's admin routes are the admins' alone, under a path of their own
// its middleware does not leave, and the trail names the admin.
func TestAdminRoutes(t *testing.T) {
	limits := addon.AddOn{Name: "rules", Block: "rules", Defaults: []byte("enabled: false\n"), Build: func(h addon.Host) (addon.Parts, error) {
		return addon.Parts{AdminRoutes: func(r fiber.Router) {
			r.Use(func(c fiber.Ctx) error {
				c.Set("X-Rules", "1")
				return c.Next()
			})
			r.Get("/list", func(c fiber.Ctx) error { return c.SendString(h.PersonID(c)) })
			r.Get("/by/:name", func(c fiber.Ctx) error { return c.SendString(c.Params("name")) })
			r.Put("/list", func(c fiber.Ctx) error {
				ctx, cancel := h.Request(c)
				defer cancel()
				audit.SuccessFromContext(ctx, "rules.context").Msg("saved")
				h.Audit(c, "rules.save").Msg("saved")
				h.AuditRefused(c, "rules.save", "too_many").Msg("refused")
				return c.SendStatus(http.StatusNoContent)
			})
		}}, nil
	}}
	s := start(t, Options{AddOns: []addon.AddOn{limits}})
	if status, body := s.CallAdmin("GET", "/addons/rules/list", ""); status != http.StatusOK || body != b62(1) {
		t.Errorf("the superadmin reads %d %s", status, body)
	}
	if status, body := s.CallAdmin("GET", "/addons/rules/by/example.com", ""); status != http.StatusOK || body != "example.com" {
		t.Errorf("a path that ends like a file's name: %d %s", status, body)
	}
	if status, body := s.CallAdmin("GET", "/session", ""); status != http.StatusOK || !strings.Contains(body, `"rules"`) {
		t.Errorf("the session: %d %s", status, body)
	}
	for name, as := range map[string]func(*http.Request){
		"nobody":  func(*http.Request) {},
		"a user":  func(r *http.Request) { s.SignIn(r, alice) },
		"root":    func(r *http.Request) { s.SignIn(r, addon.RootAccountID) },
		"a token": func(r *http.Request) { r.Header.Set("Authorization", "Bearer "+superadminToken) },
	} {
		if status, _ := s.send("GET", "/admin/v1/addons/rules/list", "", as); status != http.StatusUnauthorized {
			t.Errorf("%s reads the admins' list: %d", name, status)
		}
	}
	if status, _ := s.Call(alice, "GET", "/addons/rules/list", ""); status != http.StatusNotFound {
		t.Errorf("the list is in the users' API: %d", status)
	}
	w := httptest.NewRecorder()
	r := httptest.NewRequest("GET", "http://localhost/admin/v1/session", nil)
	r.Header.Set("Authorization", "Bearer "+s.admin)
	s.ServeHTTP(w, r)
	if w.Header().Get("X-Rules") != "" {
		t.Error("the add-on's middleware ran on the server's own route")
	}

	// The other tests' refusals came from this address too.
	audit.ResetRefusalLimits()
	if status, body := s.CallAdmin("PUT", "/addons/rules/list", ""); status != http.StatusNoContent {
		t.Fatalf("saving: %d %s", status, body)
	}
	lines := 0
	for _, l := range s.Log() {
		if a, _ := l["action"].(string); strings.HasPrefix(a, "rules.") {
			lines++
			if l["actor"] != audit.ActorSysSuperAdmin || l["user_id"] != b62(1) {
				t.Errorf("the trail says %v", l)
			}
		}
	}
	if lines != 3 {
		t.Errorf("%d audit lines, want 3", lines)
	}
}

// An add-on's hook refuses a machine in words of its own: the machine reads
// them, none is left behind, and its code is still good once it may join.
func TestAHookRefusesAMachine(t *testing.T) {
	var full atomic.Bool
	full.Store(true)
	guard := addon.AddOn{Name: "guard", Block: "guard", Defaults: []byte("enabled: false\n"),
		Build: func(addon.Host) (addon.Parts, error) { return addon.Parts{}, nil }}
	guard.Hooks.ObjectCreated = func(_ *gorm.DB, o addon.Object) error {
		if o.Type == addon.ObjectMachine && full.Load() {
			return &addon.Refusal{Status: http.StatusForbidden, Message: "no more machines here"}
		}
		return nil
	}
	s := start(t, Options{AddOns: []addon.AddOn{guard}})
	var made struct {
		Code string `json:"code"`
	}
	if _, body := s.Call(alice, "POST", "/machines/codes", ""); json.Unmarshal([]byte(body), &made) != nil || made.Code == "" {
		t.Fatalf("no code: %s", body)
	}
	enrol := func() (int, string) {
		return s.Call(0, "POST", "/machines/enroll", `{"code":"`+made.Code+`","name":"pi"}`)
	}
	machines := func() (n int64) { s.DB().Table("machines").Count(&n); return n }
	if status, body := enrol(); status != http.StatusForbidden || !strings.Contains(body, `"message":"no more machines here"`) || machines() != 0 {
		t.Errorf("refused: %d %s, %d machines", status, body, machines())
	}
	full.Store(false)
	if status, body := enrol(); status != http.StatusCreated || machines() != 1 {
		t.Errorf("with room again: %d %s, %d machines", status, body, machines())
	}
}

// An add-on is off when its block says so, and the config a test gives is
// laid over the server's.
func TestConfig(t *testing.T) {
	s := start(t, Options{Config: map[string]string{"probe": "enabled: false\n", "memory": "maxFileSize: 2048\n"}})
	if status, _ := s.Call(alice, "GET", "/probe/notes", ""); status != http.StatusNotFound {
		t.Errorf("an add-on that is off answers %d", status)
	}
	if text, refused := s.Agent(alice, api).Tool("memory", "save", map[string]any{"name": "memory.md", "content": strings.Repeat("x", 2049), "version": 0}); !refused || !strings.Contains(text, "2048") {
		t.Errorf("a memory over the limit: %v %s", refused, text)
	}
}

// What a server takes from the process, it gives back.
func TestTheProcessIsGivenBack(t *testing.T) {
	const shells = "https://shell.example.com"
	t.Setenv("AGENTRQ_BASE_URL", shells)
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusTeapot) }))
	defer other.Close()
	registered := len(addon.Registered())
	var s *Server
	t.Run("a server", func(t *testing.T) {
		s = start(t, Options{})
		if os.Getenv("AGENTRQ_BASE_URL") != "" || slices.Contains(s.Host("probe").Origins, shells) {
			t.Error("the shell's variables reached the server")
		}
		if len(addon.Registered()) != 3 { // the probe, the accounts' and the sign-in
			t.Error("the server has add-ons a test did not ask for")
		}
	})
	if os.Getenv("AGENTRQ_BASE_URL") != shells || len(addon.Registered()) != registered {
		t.Error("the environment or the registry is not as it was")
	}
	if res, err := http.Get(other.URL); err != nil || res.StatusCode != http.StatusTeapot {
		t.Errorf("another host answers %v, %v", res, err)
	}
	zlog.Info().Msg("after the server")
	if slices.ContainsFunc(s.Log(), func(l map[string]any) bool { return l["message"] == "after the server" }) {
		t.Error("a stopped server still takes the log")
	}
}

// eventually waits for what a push makes true.
func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(10 * time.Second); !ok(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("never: %s", what)
		}
	}
}

// A skill imports from the pretend hosts, listed or whole, and Git Sync
// pushes to them, to a branch it makes and then moves, as the account
// connected.
func TestThePretendHosts(t *testing.T) {
	folder := ".agentrq/skills/" + b62(alice) + "/deploy/"
	for _, host := range []struct {
		provider, repo, url, tree string
		connect                   func(s *Server)
		repos                     func(s *Server) *Repos
	}{
		{"github", "acme/notes", "https://github.com/acme/notes", "/tree/", func(s *Server) { s.ConnectGitHub(alice, "acme") }, func(s *Server) *Repos { return s.GitHub }},
		{"gitlab", "grp/sub/notes", "https://gitlab.com/grp/sub/notes", "/-/tree/", func(s *Server) { s.ConnectGitLab(alice) }, func(s *Server) *Repos { return s.GitLab }},
	} {
		t.Run(host.provider, func(t *testing.T) {
			var mu sync.Mutex
			var heard []addon.Object
			hears := addon.AddOn{Name: "hears", Block: "hears", Defaults: []byte("enabled: false\n"),
				Build: func(addon.Host) (addon.Parts, error) { return addon.Parts{}, nil }}
			hears.Hooks.ObjectCreated = func(_ *gorm.DB, o addon.Object) error {
				mu.Lock()
				defer mu.Unlock()
				heard = append(heard, o)
				return nil
			}
			// made is what was created since the last call.
			made := func() []addon.Object {
				mu.Lock()
				defer mu.Unlock()
				got := heard
				heard = nil
				return got
			}
			s := start(t, Options{AddOns: []addon.AddOn{hears}})
			repos := host.repos(s)
			repos.Commit(host.repo, "main", map[string]string{"README.md": "hi"})
			repos.Commit(host.repo, "main", map[string]string{"skills/review/SKILL.md": strings.ReplaceAll(skillMD, "deploy", "review")})
			importSkills := func(url, more string) (int, string) {
				return s.Call(alice, "POST", "/skills/import", `{"url":"`+url+`"`+more+`}`)
			}
			if status, body := importSkills(host.url, `,"list":true`); status != http.StatusOK || !strings.Contains(body, "review") {
				t.Errorf("listing: %d %s", status, body)
			}
			if status, body := importSkills(host.url, ""); status != http.StatusOK || !strings.Contains(body, `"name":"review"`) {
				t.Errorf("importing: %d %s", status, body)
			}
			if got := made(); len(got) != 1 || got[0].Type != addon.ObjectSkill || got[0].UserID != alice {
				t.Errorf("the import was heard as %+v", got)
			}

			host.connect(s)
			if status, body := importSkills(host.url, `,"overwrite":true`); status != http.StatusOK || !strings.Contains(body, `"name":"review"`) {
				t.Errorf("importing once connected: %d %s", status, body)
			}
			if got := made(); len(got) != 0 {
				t.Errorf("importing over a skill was heard as %+v", got)
			}
			if got := s.Host("probe").GitRepositories(context.Background(), alice); len(got) != 1 || got[0].Repo != host.repo {
				t.Errorf("Alice may push to %v", got)
			}
			agent := s.Agent(alice, api)
			for _, file := range [][2]string{{"skill://deploy", skillMD}, {"skill://deploy/notes.md", "one"}} {
				if text, refused := agent.Tool("skills", "save", map[string]any{"uri": file[0], "content": file[1]}); refused {
					t.Fatal(text)
				}
			}
			if status, body := s.Call(alice, "PUT", "/workspaces/"+b62(api)+"/git-sync", `{"provider":"`+host.provider+`","repo":"`+host.repo+`"}`); status != http.StatusOK {
				t.Fatalf("turning Git Sync on: %d %s", status, body)
			}
			eventually(t, "the first push", func() bool { return repos.Files(host.repo, "agentrq")[folder+"notes.md"] == "one" })
			if got := repos.Files(host.repo, "agentrq"); got[folder+"SKILL.md"] != skillMD || got["README.md"] != "hi" || repos.Commits(host.repo, "agentrq") != 3 {
				t.Errorf("after the first push the branch has %d commits, and holds %v", repos.Commits(host.repo, "agentrq"), got)
			}
			if text, refused := agent.Tool("skills", "delete", map[string]any{"uri": "skill://deploy/notes.md"}); refused {
				t.Fatal(text)
			}
			eventually(t, "the push of a delete", func() bool { return repos.Files(host.repo, "agentrq")[folder+"notes.md"] == "" })
			if repos.Files(host.repo, "main")[folder+"SKILL.md"] != "" || repos.Commits(host.repo, "main") != 2 {
				t.Error("a push reached the default branch")
			}

			for _, missing := range []string{host.url + "-none", host.url + host.tree + "none"} {
				if status, body := importSkills(missing, ""); status/100 == 2 {
					t.Errorf("importing %s: %d %s", missing, status, body)
				}
			}
			repos.Down(true)
			if status, body := importSkills(host.url, ""); status != http.StatusBadGateway {
				t.Errorf("importing from a host that is down: %d %s", status, body)
			}
			if repos.Files("no/repo", "main") != nil || repos.Files(host.repo, "none") != nil || repos.Commits("no/repo", "main") != 0 {
				t.Error("a branch that is not there has files or commits")
			}
		})
	}
}

// recorder is a test that notes how it failed, in place of failing.
type recorder struct {
	testing.TB
	said    []string
	failed  bool
	cleanup []func()
}

func (r *recorder) Helper()                 {}
func (r *recorder) Failed() bool            { return r.failed }
func (r *recorder) Cleanup(f func())        { r.cleanup = append(r.cleanup, f) }
func (r *recorder) Logf(f string, a ...any) { r.said = append(r.said, fmt.Sprintf(f, a...)) }
func (r *recorder) Errorf(f string, a ...any) {
	r.failed = true
	r.Logf(f, a...)
}
func (r *recorder) Fatal(a ...any)            { r.Errorf("%s", fmt.Sprint(a...)); runtime.Goexit() }
func (r *recorder) Fatalf(f string, a ...any) { r.Errorf(f, a...); runtime.Goexit() }
func (r *recorder) Skip(a ...any)             { r.Logf("skipped: %s", fmt.Sprint(a...)); runtime.Goexit() }

// failing runs f as a test of its own, and answers what it said.
func failing(t *testing.T, f func(r *recorder)) string {
	t.Helper()
	r := &recorder{TB: t}
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer func() {
			for _, c := range slices.Backward(r.cleanup) {
				c()
			}
		}()
		f(r)
	}()
	<-done
	return strings.Join(r.said, "\n")
}

// What a test gets wrong, or the server does that no test may, is said.
func TestFailures(t *testing.T) {
	t.Setenv(postgresEnv, "") // none of these may need one
	for name, c := range map[string]struct {
		run  func(r *recorder)
		want string
	}{
		"an add-on that is not there": {func(r *recorder) { start(r, Options{}).Host("none") }, `the server built no add-on "none"`},
		"config that is not YAML":     {func(r *recorder) { start(r, Options{Config: map[string]string{"memory": "a: [\n"}}) }, "memory: "},
		"Postgres that is not there":  {func(r *recorder) { start(r, Options{Postgres: true}) }, "skipped: " + postgresEnv + " is not set"},
		"an agent of no workspace":    {func(r *recorder) { start(r, Options{}).Agent(alice, 5) }, "the agent's initialize answered 4"},
		"a host down as an account connects": {func(r *recorder) {
			s := start(r, Options{})
			s.GitHub.Down(true)
			s.ConnectGitHub(alice, "acme")
		}, "connecting " + fmt.Sprint(alice)},
		"the end of the log": {func(r *recorder) { start(r, Options{}); r.Errorf("wrong") }, "the server's log ends:\n{"},
	} {
		t.Run(name, func(t *testing.T) {
			if got := failing(t, c.run); !strings.Contains(got, c.want) {
				t.Errorf("it said %q, want %q", got, c.want)
			}
		})
	}
}

// The pretend hosts refuse what the real ones do, and say what the kit has no
// answer for.
func TestTheHostsRefusals(t *testing.T) {
	got := failing(t, func(r *recorder) {
		s := start(r, Options{})
		s.GitHub.Commit("acme/notes", "main", map[string]string{"a": "1"})
		s.ConnectGitHub(alice, "acme")
		ours := s.GitHub.token(grant{account: "acme", repo: "notes", write: true})
		s.GitLab.Commit("grp/notes", "main", map[string]string{"a": "1"})
		theirs, commits := s.GitLab.token(grant{write: true}), "https://gitlab.com/api/v4/projects/grp%2Fnotes/repository/commits"
		for _, c := range []struct {
			method, url, token, body string
			want                     int
		}{
			{"POST", "https://api.github.com/app/installations/7/access_tokens", "", "", 404},
			{"POST", "https://api.github.com/app/installations/1/access_tokens", "", `{"repositories":["secret"]}`, 422},
			{"GET", "https://api.github.com/repos/acme/notes/commits/none", "", "", 404},
			{"GET", "https://api.github.com/repos/acme/none/commits/main", "", "", 404},
			{"GET", "https://api.github.com/repos/acme/notes/git/trees/none", "", "", 404},
			{"GET", "https://api.github.com/repos/acme/notes/git/blobs/none", "", "", 404},
			{"GET", "https://gitlab.com/api/v4/projects/a%2Fb/repository/blobs/none/raw", "", "", 404},
			{"POST", "https://api.github.com/repos/acme/notes/git/trees", "", "{}", 403},
			{"POST", "https://api.github.com/repos/acme/notes/git/commits", "", "{}", 403},
			{"POST", "https://api.github.com/repos/acme/notes/git/refs", "", "{}", 403},
			{"POST", "https://gitlab.com/api/v4/projects/a%2Fb/repository/commits", "", "{}", 403},
			// Two pushes at once: the second makes a branch that is there by
			// then, or moves one from where it no longer is.
			{"POST", "https://api.github.com/repos/acme/notes/git/refs", ours, `{"ref":"refs/heads/main","sha":"x"}`, 422},
			{"PATCH", "https://api.github.com/repos/acme/notes/git/refs/heads/main", ours, `{"sha":"x"}`, 422},
			{"POST", commits, theirs, `{"branch":"new","start_branch":"main","actions":[{"action":"create","file_path":"b"}]}`, 201},
			{"POST", commits, theirs, `{"branch":"new","start_branch":"main","actions":[{"action":"create","file_path":"c"}]}`, 400},
			{"POST", commits, theirs, `{"branch":"new","actions":[{"action":"create","file_path":"b"}]}`, 400},
			{"POST", commits, theirs, `{"branch":"new","actions":[{"action":"update","file_path":"c"}]}`, 400},
			{"POST", commits, theirs, `{"branch":"new","actions":[{"action":"delete","file_path":"c"}]}`, 400},
			{"GET", "https://api.github.com/zen", "", "", 501},
		} {
			req, _ := http.NewRequest(c.method, c.url, strings.NewReader(c.body))
			req.Header.Set("Authorization", "Bearer "+c.token)
			res, err := http.DefaultClient.Do(req)
			if err != nil || res.StatusCode != c.want {
				t.Errorf("%s %s answered %v, %v, want %d", c.method, c.url, res, err, c.want)
			}
		}
		if n := s.GitLab.Commits("grp/notes", "new"); n != 2 {
			t.Errorf("the refused pushes left the branch with %d commits, want 2", n)
		}
		if _, err := http.Get("https://example.com/x"); err == nil {
			t.Error("the server reached example.com")
		}
	})
	for _, want := range []string{"servertest has no answer for GET https://api.github.com/zen", "the server called GET https://example.com/x, which no test may"} {
		if !strings.Contains(got, want) {
			t.Errorf("it said %q, want %q", got, want)
		}
	}
}

// With an add-on keeping the accounts, a test's people are in its store, and
// what an add-on is given answers from there, on either database.
func TestAnAddOnKeepsTheAccounts(t *testing.T) {
	for name, postgres := range map[string]bool{"sqlite": false, "postgres": true} {
		t.Run(name, func(t *testing.T) {
			s := start(t, Options{Postgres: postgres})
			if s.DB().Migrator().HasTable(addon.AccountsTable) {
				t.Fatal("the users table is there")
			}
			if status, body := s.Call(alice, "GET", "/auth/user", ""); status != http.StatusOK {
				t.Errorf("Alice is answered %d %s", status, body)
			}
			s.AddUser(addon.RootAccountID, "Root")
			ctx, h := context.Background(), s.Host("probe")
			people, err := h.Users(ctx, []int64{addon.RootAccountID, alice, 5})
			if err != nil || len(people) != 2 {
				t.Errorf("Users: %+v, %v, want root and Alice", people, err)
			}
			if a, err := h.UserByEmail(ctx, "BOB@example.com"); err != nil || a.ID != bob {
				t.Errorf("UserByEmail: %+v, %v", a, err)
			}
			if err := h.DB(ctx).Transaction(func(tx *gorm.DB) error {
				return errors.Join(h.LockAccounts(tx), h.LockUser(tx, alice), h.LockUser(tx, addon.RootAccountID))
			}); err != nil {
				t.Errorf("locking: %v", err)
			}
			if err := h.DB(ctx).Transaction(func(tx *gorm.DB) error { return h.LockUser(tx, 5) }); !errors.Is(err, addon.ErrNotFound) {
				t.Errorf("locking nobody: %v", err)
			}
			if status, body := s.Call(alice, "DELETE", "/account", `{"confirmation":"DELETE ALL MY DATA"}`); status != http.StatusNoContent {
				t.Fatalf("deleting Alice: %d %s", status, body)
			}
			if people, err := h.Users(ctx, []int64{alice}); err != nil || len(people) != 0 {
				t.Errorf("a deleted account is read as %+v, %v", people, err)
			}
			if _, err := h.UserByEmail(ctx, "alice@example.com"); !errors.Is(err, addon.ErrNotFound) {
				t.Errorf("a deleted account's address: %v", err)
			}
		})
	}
}
