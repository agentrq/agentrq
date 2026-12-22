// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package teams

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mustafaturan/monoflake"
	"gorm.io/gorm"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/addon/servertest"
	"github.com/agentrq/agentrq/backend/addons/teams/teammodel"
)

// The server_*_test.go files test Teams on the released server
// (addon/servertest): what people read from its routes, what their agents'
// tools answer, what open pages are told and what Git Sync pushes. The other
// tests hold each part of Teams to its rules on stand-ins.

// The cast: Alice has the workspaces alpha, beta and gamma, and Bob has
// theirs. Both are in the team core, whose team workspace backend has alpha
// and theirs shared into it, and docs beta. Dave is in the team ops alone,
// whose team workspace infra nothing is shared into.
const (
	alice, bob, dave   = int64(482467435371298817), int64(482467435371298818), int64(482467435371298819)
	alpha, beta, gamma = int64(1001), int64(1002), int64(1003)
	theirs, daves      = int64(2001), int64(3001)
	core, ops          = int64(11), int64(12)
	backend, docs      = int64(50), int64(52)
	infra              = int64(60)
)

// owners are whose each workspace is.
var owners = map[int64]int64{alpha: alice, beta: alice, gamma: alice, theirs: bob, daves: dave}

// serving is what a test changes of the server it starts.
type serving struct {
	config map[string]string
	// host changes what Teams is built on, and parts what it is once built.
	host  func(h *addon.Host)
	parts func(p *addon.Parts)
	// after are add-ons registered after Teams.
	after []addon.AddOn
	// empty leaves the cast out.
	empty bool
}

// served is the released server with Teams on.
type served struct {
	*servertest.Server
	t  *testing.T
	db *gorm.DB
	// dir is the server's storage folder, and files Teams' own store in it.
	dir   string
	files *teamFiles
	// http listens for the pages a test opens.
	http   *httptest.Server
	agents map[int64]*servertest.Agent

	mu      sync.Mutex
	counted []string
}

// teamFiles is Teams' own file store, which fails the writes past left, once
// left is set.
type teamFiles struct {
	addon.Files
	left *int
}

func (f *teamFiles) Save(key string, data []byte) error {
	if f.left != nil {
		if *f.left == 0 {
			return errors.New("disk full")
		}
		*f.left--
	}
	return f.Files.Save(key, data)
}

// serve starts the server with Teams on, and the cast on it, on Postgres when
// the tests have one.
func serve(t *testing.T, o serving) *served {
	t.Helper()
	s := &served{t: t, dir: t.TempDir(), files: &teamFiles{}, agents: map[int64]*servertest.Agent{}}
	teams := AddOn
	teams.Build = func(h addon.Host) (addon.Parts, error) {
		s.files.Files, h.Files = h.Files, s.files
		count := h.Count
		h.Count = func(ctx context.Context, c addon.Count) {
			s.mu.Lock()
			s.counted = append(s.counted, strings.TrimSuffix(c.Action+" "+c.Outcome, " "))
			s.mu.Unlock()
			count(ctx, c)
		}
		if o.host != nil {
			o.host(&h)
		}
		p, err := AddOn.Build(h)
		if err == nil && o.parts != nil {
			o.parts(&p)
		}
		return p, err
	}
	config := map[string]string{"storage": "dir: " + s.dir + "\n"}
	for name, block := range o.config {
		config[name] = block
	}
	s.Server = servertest.Start(t, servertest.Options{AddOns: append([]addon.AddOn{teams}, o.after...), Config: config, Postgres: os.Getenv("AGENTRQ_TEST_POSTGRES_DSN") != ""})
	s.db = s.DB()
	if !o.empty {
		s.cast()
	}
	return s
}

func (s *served) cast() {
	s.t.Helper()
	s.AddUser(alice, "Alice")
	s.AddUser(bob, "Bob")
	s.AddUser(dave, "Dave")
	for id, name := range map[int64]string{alpha: "alpha", beta: "beta", gamma: "gamma", theirs: "theirs", daves: "daves"} {
		s.AddWorkspace(id, owners[id], name)
	}
	s.rows(&teammodel.Team{ID: core, Name: "core", Version: 1}, &teammodel.Team{ID: ops, Name: "ops", Version: 1},
		&teammodel.TeamMember{ID: 1, TeamID: core, UserID: alice}, &teammodel.TeamMember{ID: 2, TeamID: core, UserID: bob}, &teammodel.TeamMember{ID: 3, TeamID: ops, UserID: dave},
		&teammodel.TeamWorkspace{ID: backend, TeamID: core, Name: "backend", NameKey: "backend", Version: 1},
		&teammodel.TeamWorkspace{ID: docs, TeamID: core, Name: "docs", NameKey: "docs", Version: 1},
		&teammodel.TeamWorkspace{ID: infra, TeamID: ops, Name: "infra", NameKey: "infra", Version: 1},
		&teammodel.WorkspaceShare{ID: 1, TeamID: core, WorkspaceID: alpha, UserID: alice, TeamWorkspaceID: backend},
		&teammodel.WorkspaceShare{ID: 2, TeamID: core, WorkspaceID: theirs, UserID: bob, TeamWorkspaceID: backend},
		&teammodel.WorkspaceShare{ID: 3, TeamID: core, WorkspaceID: beta, UserID: alice, TeamWorkspaceID: docs})
}

// rows writes rows of Teams' tables.
func (s *served) rows(rows ...any) {
	s.t.Helper()
	for _, row := range rows {
		if err := s.db.Create(row).Error; err != nil {
			s.t.Fatal(err)
		}
	}
}

// exec changes the database as no route does.
func (s *served) exec(sql string, args ...any) {
	s.t.Helper()
	if err := s.db.Exec(sql, args...).Error; err != nil {
		s.t.Fatal(err)
	}
}

func b62(id int64) string { return monoflake.ID(id).String() }

func quoted(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

// at is the value in v, a decoded answer, under each key or index in turn;
// nil when there is none.
func at(v any, path ...any) any {
	for _, p := range path {
		switch p := p.(type) {
		case string:
			m, _ := v.(map[string]any)
			v = m[p]
		case int:
			l, _ := v.([]any)
			if p >= len(l) {
				return nil
			}
			v = l[p]
		}
	}
	return v
}

// each is field of every item of the list at path in v.
func each(v any, field string, path ...any) []string {
	out := []string{}
	list, _ := at(v, path...).([]any)
	for _, it := range list {
		out = append(out, fmt.Sprint(at(it, field)))
	}
	return out
}

// ok is what the server answers user, which must be a success.
func (s *served) ok(user int64, method, path, body string) any {
	s.t.Helper()
	status, raw := s.Call(user, method, path, body)
	if status/100 != 2 {
		s.t.Fatalf("%s %s answered %d %s", method, path, status, raw)
	}
	var v any
	if raw != "" {
		if err := json.Unmarshal([]byte(raw), &v); err != nil {
			s.t.Fatalf("%s %s answered %s", method, path, raw)
		}
	}
	return v
}

// refuses wants user's request refused with status, for a reason holding
// want.
func (s *served) refuses(user int64, method, path, body string, status int, want string) {
	s.t.Helper()
	got, raw := s.Call(user, method, path, body)
	var v any
	_ = json.Unmarshal([]byte(raw), &v)
	if message, _ := at(v, "error", "message").(string); got != status || !strings.Contains(message, want) {
		s.t.Errorf("%s %s answered %d %s, want %d %q", method, path, got, raw, status, want)
	}
}

// tool is what the skills tool answers the agent of workspace ws.
func (s *served) tool(ws int64, action string, payload map[string]any) (text string, refused bool) {
	s.t.Helper()
	if s.agents[ws] == nil {
		s.agents[ws] = s.Agent(owners[ws], ws)
	}
	return s.agents[ws].Tool("skills", action, payload)
}

// save has the agent of ws save a file of a skill, on version when it is not
// 0, which must go through.
func (s *served) save(ws int64, uri, content string, version int64) string {
	s.t.Helper()
	text, refused := s.tool(ws, "save", saving(uri, content, version))
	if refused {
		s.t.Fatalf("saving %s: %s", uri, text)
	}
	return text
}

func saving(uri, content string, version int64) map[string]any {
	p := map[string]any{"uri": uri, "content": content}
	if version != 0 {
		p["version"] = version
	}
	return p
}

// keep has the agent of ws save a file of a skill of its account's own.
func (s *served) keep(ws int64, uri, content string) {
	s.t.Helper()
	p := saving(uri, content, 0)
	p["team"] = false
	if text, refused := s.tool(ws, "save", p); refused {
		s.t.Fatalf("keeping %s: %s", uri, text)
	}
}

// refusesTool wants the skills tool to refuse the agent of ws, in words that
// hold want.
func (s *served) refusesTool(ws int64, action string, payload map[string]any, want string) {
	s.t.Helper()
	if text, refused := s.tool(ws, action, payload); !refused || !strings.Contains(text, want) {
		s.t.Errorf("%s %v answered %v %q, want a refusal of %q", action, payload["uri"], refused, text, want)
	}
}

// md is the SKILL.md of a skill.
func md(name, description string) string {
	return "---\nname: " + name + "\ndescription: " + description + "\n---\n# " + name + "\n"
}

// teamPath is a route of the team core's, and skillsPath of the skills of one
// of its team workspaces.
func teamPath(more string) string { return "/teams/" + b62(core) + more }

func skillsPath(teamWorkspace int64, more string) string {
	return teamPath("/team-workspaces/" + b62(teamWorkspace) + "/skills" + more)
}

// teamSkill is a team skill of backend's, as the team's page lists it; nil
// when there is none.
func (s *served) teamSkill(name string) any {
	s.t.Helper()
	list, _ := at(s.ok(alice, "GET", skillsPath(backend, ""), ""), "skills").([]any)
	for _, k := range list {
		if at(k, "name") == name {
			return k
		}
	}
	return nil
}

func (s *served) teamSkillID(name string) string {
	s.t.Helper()
	id, _ := at(s.teamSkill(name), "id").(string)
	if id == "" {
		s.t.Fatalf("backend has no skill %s", name)
	}
	return id
}

// ownSkills are the account's own skills, by name, each with the workspaces
// it is on in.
func (s *served) ownSkills(user int64) map[string][]string {
	s.t.Helper()
	out := map[string][]string{}
	list, _ := at(s.ok(user, "GET", "/skills", ""), "skills").([]any)
	for _, k := range list {
		on := []string{}
		ids, _ := at(k, "workspaceIds").([]any)
		for _, id := range ids {
			on = append(on, id.(string))
		}
		slices.Sort(on)
		out[at(k, "name").(string)] = on
	}
	return out
}

// blobs are the files kept of the team skills, and of accounts' own.
func (s *served) blobs() (team, own []string) {
	s.t.Helper()
	_ = filepath.WalkDir(s.dir, func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			switch rel, _ := filepath.Rel(s.dir, p); strings.Split(rel, string(filepath.Separator))[0] {
			case "addon-files":
				team = append(team, p)
			case "skills":
				own = append(own, p)
			}
		}
		return nil
	})
	return team, own
}

func (s *served) wantBlobs(when string, team, own int) {
	s.t.Helper()
	if t, o := s.blobs(); len(t) != team || len(o) != own {
		s.t.Errorf("%s the team skills keep %d files and accounts %d, want %d and %d:\n%v\n%v", when, len(t), len(o), team, own, t, o)
	}
}

// wantCounted wants Teams to have counted actions alone since the last, in
// this order.
func (s *served) wantCounted(actions ...string) {
	s.t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	if !slices.Equal(s.counted, actions) {
		s.t.Errorf("Teams counted %v, want %v", s.counted, actions)
	}
	s.counted = nil
}

// page is an account's open page: what the server told it since the last
// wait.
type page struct {
	t      *testing.T
	mu     sync.Mutex
	events []told
}

// told is one event a page is told.
type told struct {
	Type    string `json:"type"`
	TeamID  string `json:"teamId"`
	Payload any    `json:"payload"`
}

// open opens a page of user's, which the test's end closes.
func (s *served) open(user int64) *page {
	s.t.Helper()
	if s.http == nil {
		s.http = httptest.NewServer(s.Server)
		s.t.Cleanup(s.http.Close)
	}
	ctx, closePage := context.WithCancel(context.Background())
	r, _ := http.NewRequestWithContext(ctx, http.MethodGet, s.http.URL+"/api/v1/events/stream", nil)
	r.Host = "localhost"
	s.SignIn(r, user)
	res, err := s.http.Client().Do(r)
	if err != nil || res.StatusCode != http.StatusOK {
		s.t.Fatalf("opening a page: %v, %v", res, err)
	}
	p, closed := &page{t: s.t}, make(chan struct{})
	go func() {
		defer close(closed)
		lines := bufio.NewScanner(res.Body)
		lines.Buffer(nil, 1<<20)
		for lines.Scan() {
			var e told
			if data, ok := strings.CutPrefix(lines.Text(), "data: "); ok && json.Unmarshal([]byte(data), &e) == nil {
				p.mu.Lock()
				p.events = append(p.events, e)
				p.mu.Unlock()
			}
		}
	}()
	s.t.Cleanup(func() {
		closePage()
		_ = res.Body.Close()
		<-closed
	})
	return p
}

// wait waits for the page to have been told of want alone, each a
// "type@team" by the team's name, in any order, and answers them.
func (p *page) wait(want ...string) []told {
	p.t.Helper()
	slices.Sort(want)
	teams := map[string]string{"": "", b62(core): "core", b62(ops): "ops"}
	var got []string
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(2 * time.Millisecond) {
		p.mu.Lock()
		events := slices.Clone(p.events)
		got = nil
		for _, e := range events {
			got = append(got, e.Type+"@"+teams[e.TeamID])
		}
		slices.Sort(got)
		if len(got) >= len(want) {
			p.events = nil
			p.mu.Unlock()
			if !slices.Equal(got, want) {
				p.t.Errorf("the page was told of %v, want %v", got, want)
			}
			return events
		}
		p.mu.Unlock()
	}
	p.t.Fatalf("the page was told of %v alone, want %v", got, want)
	return nil
}

// quiet is the config of a server with nothing to push to, so that no push
// reads the tables a test makes fail.
var quiet = map[string]string{"githubApp": "enabled: false\n", "gitlabApp": "enabled: false\n"}

// skillTables are the tables team skills live in, and are copied to and from.
var skillTables = regexp.MustCompile(`addon_teams_\w+|\b(workspace_)?skills\b|\bskill_files\b`)

const errInjected = "injected failure"

// aside are Git Sync's reads of where to push, once a change is made: one
// that fails is logged, and fails nothing else.
var aside = regexp.MustCompile(`addon_teams_workspace_git_syncs|SELECT DISTINCT .addon_teams_workspace_shares`)

// failEach makes op time after time, the first statement it makes on the
// skills' tables failing, then the second, until it makes none that fails.
// Each time, op must be refused and leave no file behind; it answers whether
// it went through, and what was said. An op that reads back what it did is
// done with the first refusal that comes after.
func (s *served) failEach(what string, readsBack bool, op func() (bool, string)) {
	s.t.Helper()
	teamBefore, ownBefore := s.blobs()
	for n := 0; ; n++ {
		var mu sync.Mutex
		seen, failed := 0, ""
		s.FailDB(func(kind string, tx *gorm.DB) error {
			on := tx.Statement.Table + " " + tx.Statement.SQL.String()
			if !skillTables.MatchString(on) || aside.MatchString(on) {
				return nil
			}
			mu.Lock()
			defer mu.Unlock()
			if seen++; seen != n+1 {
				return nil
			}
			failed = kind + " " + on
			return errors.New(errInjected)
		})
		went, said := op()
		s.FailDB(nil)
		mu.Lock()
		last := failed
		mu.Unlock()
		if last == "" {
			if !went {
				s.t.Errorf("%s with nothing failing: %s", what, said)
			}
			if n == 0 {
				s.t.Errorf("%s makes no statement to fail", what)
			}
			return
		}
		if went {
			s.t.Errorf("%s went through though statement %d failed: %s", what, n+1, last)
		}
		team, own := s.blobs()
		if left := len(team) != len(teamBefore) || len(own) != len(ownBefore); left && readsBack {
			return
		} else if left {
			s.t.Errorf("%s left files behind when statement %d failed, %s: %v %v", what, n+1, last, team, own)
		}
	}
}
