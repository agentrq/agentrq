// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package teams

import (
	"encoding/base64"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/addons/teams/teammodel"
)

// The team mode's cast: Alice and Bob in the team core, Dave outside it.
//
//   - work, Alice's, is shared, and workFork is its fork.
//   - secret, Alice's, is not shared; old was, and is archived.
//   - bobs, Bob's, is shared into the same team workspace as work.
//   - bobsAPI, Bob's, is shared into a team workspace of its own.
//   - mine, Bob's, is not shared: he clones to it.
//   - daves, Dave's, is shared with his own team, ops.
const (
	work, workFork, secret, old = int64(100), int64(101), int64(102), int64(103)
	bobs, mine, bobsAPI         = int64(200), int64(201), int64(202)
)

// teamMode is that cast on a server, with a task in each workspace.
type teamMode struct {
	*served
	// shipIt is Alice's task in work, with files, a message with one, and a
	// plan; files are the links a team reads them by.
	shipIt string
	files  []string
	// inFork, bobsDone, inSecret, inOld, inMine and davesTask are the tasks
	// of the other workspaces.
	inFork, bobsDone, inSecret, inOld, inMine, davesTask string
}

func newTeamMode(t *testing.T) *teamMode {
	t.Helper()
	m := &teamMode{served: serve(t, serving{empty: true})}
	s := m.served
	for id, name := range map[int64]string{alice: "Alice", bob: "Bob", dave: "Dave"} {
		s.AddUser(id, name)
	}
	s.exec("UPDATE users SET picture = 'a.png' WHERE id = ?", alice)
	for id, w := range map[int64]struct {
		owner int64
		name  string
	}{work: {alice, "backend"}, workFork: {alice, "backend fork"}, secret: {alice, "secret"}, old: {alice, "old"},
		bobs: {bob, "Backend "}, mine: {bob, "mine"}, bobsAPI: {bob, "api"}, daves: {dave, "backend"}} {
		s.AddWorkspace(id, w.owner, w.name)
	}
	s.exec("UPDATE workspaces SET fork_of_id = ? WHERE id = ?", work, workFork)
	s.rows(&teammodel.Team{ID: core, Name: "core", Version: 1}, &teammodel.Team{ID: ops, Name: "ops", Version: 1},
		&teammodel.TeamMember{ID: 1, TeamID: core, UserID: alice}, &teammodel.TeamMember{ID: 2, TeamID: core, UserID: bob}, &teammodel.TeamMember{ID: 3, TeamID: ops, UserID: dave},
		&teammodel.TeamWorkspace{ID: 41, TeamID: core, Name: "backend", NameKey: "backend", Version: 1},
		&teammodel.TeamWorkspace{ID: 42, TeamID: core, Name: "old", NameKey: "old", Version: 1},
		&teammodel.TeamWorkspace{ID: 43, TeamID: core, Name: "api", NameKey: "api", Version: 1},
		&teammodel.TeamWorkspace{ID: 44, TeamID: ops, Name: "backend", NameKey: "backend", Version: 1},
		&teammodel.WorkspaceShare{ID: 21, TeamID: core, WorkspaceID: work, UserID: alice, TeamWorkspaceID: 41},
		&teammodel.WorkspaceShare{ID: 22, TeamID: core, WorkspaceID: old, UserID: alice, TeamWorkspaceID: 42},
		&teammodel.WorkspaceShare{ID: 23, TeamID: core, WorkspaceID: bobs, UserID: bob, TeamWorkspaceID: 41},
		&teammodel.WorkspaceShare{ID: 24, TeamID: core, WorkspaceID: bobsAPI, UserID: bob, TeamWorkspaceID: 43},
		&teammodel.WorkspaceShare{ID: 25, TeamID: ops, WorkspaceID: daves, UserID: dave, TeamWorkspaceID: 44})

	// What the team must not read is done first, so that it would be there
	// by the time what the team reads is.
	add := func(user, ws int64, title, more string) string {
		t.Helper()
		id, _ := at(s.ok(user, "POST", "/workspaces/"+b62(ws)+"/tasks", `{"task":{"createdBy":"human","assignee":"human","title":`+quoted(title)+more+`}}`), "task", "id").(string)
		return id
	}
	complete := func(user, ws int64, id string) {
		t.Helper()
		s.ok(user, "PATCH", "/workspaces/"+b62(ws)+"/tasks/"+id+"/status", `{"status":{"value":"completed"}}`)
	}
	m.davesTask = add(dave, daves, "dave's", "")
	m.inSecret, m.inOld, m.inMine = add(alice, secret, "secret", ""), add(alice, old, "archived", ""), add(bob, mine, "bob's own", "")
	for id, w := range map[string][2]int64{m.davesTask: {dave, daves}, m.inSecret: {alice, secret}, m.inOld: {alice, old}, m.inMine: {bob, mine}} {
		complete(w[0], w[1], id)
	}
	s.exec("UPDATE workspaces SET archived_at = CURRENT_TIMESTAMP WHERE id = ?", old)
	for _, d := range []struct {
		user, ws int64
	}{{alice, work}, {alice, workFork}, {bob, bobs}} {
		done := add(d.user, d.ws, "done", "")
		complete(d.user, d.ws, done)
		if d.ws != bobs {
			s.ok(d.user, "DELETE", "/workspaces/"+b62(d.ws)+"/tasks/"+done, "")
			continue
		}
		m.bobsDone = done
		if text, refused := s.Agent(bob, bobs).Tool("task", "reply", map[string]any{"taskId": done, "text": "done"}); refused {
			t.Fatal(text)
		}
	}
	m.inFork = add(alice, workFork, "in the fork", `,"status":"ongoing"`)
	file := func(name, kind, content string) string {
		return fmt.Sprintf(`{"filename":%q,"mimeType":%q,"data":%q}`, name, kind, base64.StdEncoding.EncodeToString([]byte(content)))
	}
	m.shipIt = add(alice, work, "ship it", `,"body":"the body","attachments":[`+file("notes.txt", "text/plain", "file bytes")+`,`+
		file("page.html", "text/html", "<script>alert(document.cookie)</script>")+`,`+file("pic.svg", "image/svg+xml", `<svg onload="alert(1)"/>`)+`]`)
	s.exec(`INSERT INTO messages (id, task_id, user_id, sender, text, created_at, attachments) SELECT 41, id, user_id, 'agent', 'on it', created_at,
		'[{"id":"m1","filename":"log.txt","mimeType":"text/plain","url":"/storage/artifacts/w-1/x/m1"}]' FROM tasks WHERE title = 'ship it'`)
	s.exec("INSERT INTO task_plans (id, content, version, created_at, updated_at) SELECT id, '1. ship', 1, created_at, created_at FROM tasks WHERE title = 'ship it'")
	// A doc of Alice's Pano about the task, which her teammates never see.
	s.ok(alice, "POST", "/pano", `{"title":"private","markdown":"hers"}`)
	s.exec(`INSERT INTO pano_doc_tasks (id, created_at, user_id, doc_id, task_id, workspace_id)
		SELECT 52, d.created_at, d.user_id, d.id, t.id, t.workspace_id FROM pano_docs AS d, tasks AS t WHERE d.title = 'private' AND t.title = 'ship it'`)
	now := time.Now().UTC()
	for minutes, title := range []string{"ship it", "done", "in the fork"} {
		s.exec("UPDATE tasks SET updated_at = ? WHERE title = ?", now.Add(-time.Duration(minutes)*time.Minute), title)
	}
	for _, f := range each(s.ok(alice, "GET", "/workspaces/"+b62(work)+"/tasks/"+m.shipIt, ""), "id", "task", "attachments") {
		m.files = append(m.files, "/api/v1"+teamPath("/tasks/"+m.shipIt+"/attachments/"+f))
	}
	m.files = append(m.files, "/api/v1"+teamPath("/tasks/"+m.shipIt+"/attachments/m1"))
	if len(m.files) != 4 {
		t.Fatalf("ship it has the files %v, want four", m.files)
	}
	return m
}

// file is what a link under /api/v1 serves user.
func (s *served) file(user int64, link string) *httptest.ResponseRecorder {
	s.t.Helper()
	r := httptest.NewRequest(http.MethodGet, "http://localhost"+link, nil)
	s.SignIn(r, user)
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	return w
}

// wantServed wants a link to serve user a file as kind, inline or as a
// download, one a browser never runs.
func (s *served) wantServed(user int64, link, kind, disposition string) string {
	s.t.Helper()
	w := s.file(user, link)
	h := w.Header()
	if w.Code != http.StatusOK || h.Get("Content-Type") != kind || h.Get("X-Content-Type-Options") != "nosniff" ||
		!strings.HasSuffix(h.Get("Content-Security-Policy"), "; sandbox") || !strings.HasPrefix(h.Get("Content-Disposition"), disposition+"; filename=") {
		s.t.Errorf("%s answered %d %v, want %s as %s, nosniff, sandboxed", link, w.Code, h, disposition, kind)
	}
	return w.Body.String()
}

// A team's shared work, as its members read it on the server's own reads.
func TestServer_TeamMode(t *testing.T) {
	m := newTeamMode(t)
	t.Run("tasks", m.tasks)
	t.Run("task", m.task)
	t.Run("files", m.taskFiles)
	t.Run("analytics", m.analytics)
	t.Run("a teammate's memory", m.teammateMemory)
	t.Run("pano", m.pano)
	t.Run("clone", m.clone)
}

func (m *teamMode) tasks(t *testing.T) {
	listed := func(query string) []string {
		return each(m.ok(bob, "GET", teamPath("/tasks"+query), ""), "id", "tasks")
	}
	all := []string{m.shipIt, m.bobsDone, m.inFork}
	if got := listed(""); !slices.Equal(got, all) {
		t.Errorf("Bob lists %v, want %v: newest activity first, nothing from secret, old or mine", got, all)
	}
	first := at(m.ok(bob, "GET", teamPath("/tasks"), ""), "tasks", 0)
	if at(first, "owner", "name") != "Alice" || at(first, "sharedName") != "backend" || at(first, "title") != "ship it" || at(first, "group") != nil {
		t.Errorf("the first task reads %v", first)
	}
	if got := fileLinks(first); !slices.Equal(got, m.files) {
		t.Errorf("the listed task links its files to %v, want the team's %v", got, m.files)
	}
	for query, want := range map[string][]string{
		"?status=completed":                    {m.bobsDone},
		"?status=ongoing,notstarted":           {m.shipIt, m.inFork},
		"?member=" + b62(bob):                  {m.bobsDone},
		"?workspace=%20BACKEND":                all,
		"?workspace=api":                       {},
		"?workspace=frontend":                  {},
		"?group=frontend":                      all,
		"?limit=1&offset=1":                    {m.bobsDone},
		"?limit=0&offset=-4":                   all,
		"?member=" + b62(dave):                 {},
		"?member=" + b62(alice) + "&limit=100": {m.shipIt, m.inFork},
	} {
		if got := listed(query); !slices.Equal(got, want) {
			t.Errorf("%s lists %v, want %v", query, got, want)
		}
	}
	m.refuses(bob, "GET", teamPath("/tasks?member=!"), "", http.StatusBadRequest, "")
	m.refuses(dave, "GET", teamPath("/tasks"), "", http.StatusNotFound, "")
}

func (m *teamMode) task(t *testing.T) {
	path := func(id string) string { return teamPath("/tasks/" + id) }
	got := m.ok(bob, "GET", path(m.shipIt), "")
	if at(got, "task", "title") != "ship it" || at(got, "plan", "content") != "1. ship" || at(got, "owner", "name") != "Alice" ||
		at(got, "workspace", "id") != b62(work) || at(got, "workspace", "sharedName") != "backend" || at(got, "task", "messages", 0) == nil || at(got, "task", "messages", 1) != nil {
		t.Errorf("Bob reads Alice's task as %v", got)
	}
	if links := fileLinks(at(got, "task")); !slices.Equal(links, m.files) {
		t.Errorf("the task links its files to %v, want the team's %v", links, m.files)
	}
	if at(got, "panoDocs", 0) != nil {
		t.Errorf("a teammate sees the owner's Pano docs %v", at(got, "panoDocs"))
	}
	if own := m.ok(alice, "GET", "/workspaces/"+b62(work)+"/tasks/"+m.shipIt, ""); at(own, "panoDocs", 0) == nil {
		t.Errorf("the owner reads no Pano doc of hers: %v", own)
	}
	// A task in the fork follows its parent's share.
	if got := m.ok(alice, "GET", path(m.inFork), ""); at(got, "plan") != nil {
		t.Errorf("a task with no plan reads %v", got)
	}
	m.ok(alice, "GET", path(m.bobsDone), "")
	for what, id := range map[string]string{"of an unshared workspace": m.inSecret, "of an archived workspace": m.inOld, "of Bob's unshared workspace": m.inMine,
		"shared with another team": m.davesTask, "that does not exist": b62(999)} {
		t.Run("a task "+what, func(*testing.T) { m.refuses(alice, "GET", path(id), "", http.StatusNotFound, "") })
	}
	m.refuses(dave, "GET", path(m.shipIt), "", http.StatusNotFound, "")
	m.refuses(bob, "GET", path("!"), "", http.StatusBadRequest, "")
}

// A file a browser would run is served as one it cannot, on the team's route
// and the owner's alike, and a plain one is sandboxed too.
func (m *teamMode) taskFiles(t *testing.T) {
	if got := m.wantServed(bob, m.files[0], "text/plain", "inline"); got != "file bytes" {
		t.Errorf("Bob reads notes.txt as %q", got)
	}
	if got := m.file(bob, m.files[0]).Header().Get("Content-Disposition"); !strings.Contains(got, "notes.txt") {
		t.Errorf("notes.txt is served as %s", got)
	}
	own := func(link string) string {
		return strings.Replace(link, teamPath("/"), "/workspaces/"+b62(work)+"/", 1)
	}
	m.wantServed(alice, own(m.files[0]), "text/plain", "inline")
	for _, link := range m.files[1:3] {
		m.wantServed(bob, link, "application/octet-stream", "attachment")
		m.wantServed(alice, own(link), "application/octet-stream", "attachment")
	}
	for _, c := range []struct {
		what   string
		user   int64
		link   string
		status int
	}{
		{"Dave, outside", dave, m.files[0], http.StatusNotFound},
		{"by way of an unshared task", bob, strings.Replace(m.files[0], m.shipIt, m.inSecret, 1), http.StatusNotFound},
		{"a file that is not there", bob, "/api/v1" + teamPath("/tasks/"+m.shipIt+"/attachments/nope"), http.StatusNotFound},
		{"a team id that is not one", bob, strings.Replace(m.files[0], b62(core), "!", 1), http.StatusBadRequest},
	} {
		if w := m.file(c.user, c.link); w.Code != c.status {
			t.Errorf("%s: %s answered %d, want %d", c.what, c.link, w.Code, c.status)
		}
	}
}

// A team's analytics sum what its members read: the shared workspaces and a
// shared one's fork, never an unshared, archived or outside workspace.
func (m *teamMode) analytics(t *testing.T) {
	read := func(user int64, query string) any { return m.ok(user, "GET", teamPath("/analytics"+query), "") }
	var got any
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		if got = read(bob, "?range=7d"); at(got, "summary", "tasksCompleted") == float64(3) && at(got, "summary", "messages") == float64(1) {
			break
		}
	}
	if at(got, "summary", "tasksCompleted") != float64(3) || at(got, "summary", "messages") != float64(1) || at(got, "heatmap") == nil {
		t.Errorf("the team did %v: want 3 completions, in work, its fork and bobs, and 1 message, with a heatmap", got)
	}
	if got := read(bob, "?workspace=api"); at(got, "summary", "tasksCompleted") != float64(0) {
		t.Errorf("a team workspace with nothing done did %v", got)
	}
	now := time.Now()
	window := fmt.Sprintf("?range=custom&from=%d&to=%d&workspace=%%20BACKEND", now.Add(-2*time.Hour).Unix(), now.Add(time.Minute).Unix())
	if got := read(alice, window); at(got, "summary", "tasksCompleted") != float64(3) {
		t.Errorf("one team workspace over a window did %v", got)
	}
	m.refuses(dave, "GET", teamPath("/analytics"), "", http.StatusNotFound, "")
}

func (m *teamMode) clone(t *testing.T) {
	path := teamPath("/tasks/" + m.shipIt + "/clone")
	into := func(ws int64, more string) string { return `{"workspaceId":"` + b62(ws) + `"` + more + `}` }
	id, _ := at(m.ok(bob, "POST", path, into(mine, `,"assignee":"agent","status":"ongoing"`)), "task", "id").(string)
	clone := at(m.ok(bob, "GET", "/workspaces/"+b62(mine)+"/tasks/"+id, ""), "task")
	body := "the body\n\n---\nCloned from [core / Alice / backend](/teams/" + b62(core) + "/workspaces/" + b62(work) + "/tasks/" + m.shipIt + ")"
	if at(clone, "status") != "notstarted" || at(clone, "title") != "ship it" || at(clone, "body") != body || at(clone, "assignee") != "agent" {
		t.Errorf("the clone is %v: want it not started, whatever status was sent", clone)
	}
	names, kinds := each(clone, "filename", "attachments"), strings.Join(each(clone, "mimeType", "attachments"), " ")
	if !slices.Equal(names, []string{"notes.txt", "page.html", "pic.svg"}) || strings.Contains(kinds, "html") || strings.Contains(kinds, "svg") {
		t.Errorf("the clone's files are %v, %s: want all three, none typed as one a browser runs", names, kinds)
	}
	if got := at(m.ok(bob, "POST", teamPath("/tasks/"+m.bobsDone+"/clone"), into(mine, "")), "task"); at(got, "status") != "notstarted" || at(got, "assignee") != "human" {
		t.Errorf("a clone with no assignee is %v, want it a human's, not started", got)
	}
	m.refuses(bob, "POST", path, into(work, ""), http.StatusNotFound, "")
	m.refuses(bob, "POST", path, into(mine, `,"assignee":"robot"`), http.StatusUnprocessableEntity, `a clone is for a human or an agent, not "robot"`)
	m.refuses(bob, "POST", teamPath("/tasks/"+m.inSecret+"/clone"), into(mine, ""), http.StatusNotFound, "")
	m.refuses(dave, "POST", path, into(daves, ""), http.StatusNotFound, "")
	m.refuses(bob, "POST", path, `{"workspaceId":"!"}`, http.StatusBadRequest, "")
	m.refuses(bob, "POST", path, `{`, http.StatusBadRequest, "")
}

// A member reads a teammate's memories, read-only, from their own shared
// workspace, whether or not its agent's index includes that teammate.
func (m *teamMode) teammateMemory(t *testing.T) {
	for _, n := range []struct {
		id, user, ws int64
		name, text   string
	}{{31, alice, work, "memory.md", "alice's notes"}, {32, alice, secret, "memory.md", "secret notes"}, {33, bob, bobs, "memory.md", "bob's notes"},
		// Under the fork itself, which reads its parent's: its owner never
		// sees it.
		{34, alice, workFork, "stale.md", "stale"}} {
		m.exec("INSERT INTO memories (id, user_id, workspace_id, name, content, version, created_at, updated_at) VALUES (?, ?, ?, ?, ?, 1, CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)", n.id, n.user, n.ws, n.name, n.text)
	}
	path := func(ws int64, of string) string {
		return "/workspaces/" + b62(ws) + "/teammate-memories/" + of + "/memories"
	}
	m.ok(alice, "PUT", "/workspaces/"+b62(work)+"/teammate-memories/"+b62(bob), `{"included":false}`)
	if got := each(m.ok(alice, "GET", path(work, b62(bobs)), ""), "name", "memories"); !slices.Equal(got, []string{"memory.md"}) {
		t.Errorf("Alice lists Bob's memories as %v", got)
	}
	if got := m.ok(alice, "GET", path(work, b62(bobs))+"/memory.md", ""); at(got, "memory", "content") != "bob's notes" {
		t.Errorf("Alice reads Bob's memory.md as %v", got)
	}
	if got := each(m.ok(bob, "GET", path(bobs, b62(work)), ""), "name", "memories"); !slices.Equal(got, []string{"memory.md"}) {
		t.Errorf("Bob lists Alice's memories as %v", got)
	}
	if got := m.ok(bob, "GET", path(bobs, b62(work))+"/memory.md", ""); at(got, "memory", "content") != "alice's notes" {
		t.Errorf("Bob reads Alice's memory.md as %v", got)
	}
	for what, c := range map[string]struct {
		user, from, of int64
	}{"her own": {alice, work, work}, "one not shared": {alice, work, secret}, "from someone else's": {bob, work, bobs},
		"of another team workspace": {bob, bobsAPI, work}, "of no workspace": {alice, work, 999}} {
		t.Run(what, func(*testing.T) {
			m.refuses(c.user, "GET", path(c.from, b62(c.of)), "", http.StatusNotFound, "")
			m.refuses(c.user, "GET", path(c.from, b62(c.of))+"/memory.md", "", http.StatusNotFound, "")
		})
	}
	m.refuses(alice, "GET", path(work, b62(bobs))+"/missing.md", "", http.StatusNotFound, "")
	m.refuses(alice, "GET", path(work, "!"), "", http.StatusBadRequest, "")
	m.ok(alice, "PUT", "/workspaces/"+b62(work)+"/teammate-memories/"+b62(bob), `{"included":true}`)
}

// Alice shares one doc of her Pano with the team; Bob reads it, and its files
// on the team's route, until she unshares it; nobody else ever does, and her
// other docs stay hers.
func (m *teamMode) pano(t *testing.T) {
	b64 := func(text string) string { return base64.StdEncoding.EncodeToString([]byte(text)) }
	doc := func(user int64, title, markdown, files string) string {
		id, _ := at(m.ok(user, "POST", "/pano", `{"title":`+quoted(title)+`,"markdown":`+quoted(markdown)+files+`}`), "doc", "id").(string)
		return id
	}
	version := func(user int64, team int64) int {
		v, _ := at(m.ok(user, "GET", "/teams/"+b62(team), ""), "version").(float64)
		return int(v)
	}
	plan := doc(alice, "Plan", "# Plan\n\n![chart](chart.png)", `,"files":[{"filename":"chart.png","mimeType":"image/png","data":"`+b64("png bytes")+`"}]`)
	m.ok(alice, "POST", "/pano/"+plan+"/attachments", `{"files":[{"filename":"page.html","mimeType":"text/html","data":"`+b64("<script>alert(1)</script>")+`"}]}`)
	m.ok(alice, "POST", "/pano/"+plan+"/comments", `{"body":"alice's private note"}`)
	hers := doc(alice, "Mine", "![secret](secret.png)", `,"files":[{"filename":"secret.png","mimeType":"image/png","data":"`+b64("secret bytes")+`"}]`)
	secretFile, _ := at(m.ok(alice, "GET", "/pano/"+hers, ""), "doc", "files", 0, "id").(string)
	if secretFile == "" {
		t.Fatal("Alice's own doc has no file")
	}
	davesDoc := doc(dave, "Dave's", "dave", "")
	m.ok(dave, "PUT", "/pano/"+davesDoc+"/shares/"+b62(ops), fmt.Sprintf(`{"version":%d}`, version(dave, ops)))

	list, shares := teamPath("/pano"), "/pano/"+plan+"/shares"
	if got := m.ok(bob, "GET", list, ""); at(got, "docs", 0) != nil {
		t.Errorf("before any share, the team's Pano is %v", got)
	}
	if got := m.ok(alice, "GET", shares, ""); at(got, "shares", 0) != nil {
		t.Errorf("Plan is shared before it was: %v", got)
	}
	v := version(alice, core)
	if got := m.ok(alice, "PUT", shares+"/"+b62(core), fmt.Sprintf(`{"version":%d}`, v)); at(got, "teamName") != "core" || at(got, "docId") != plan || at(got, "version") != float64(v+1) {
		t.Errorf("Alice sharing Plan answered %v", got)
	}
	m.refuses(bob, "PUT", shares+"/"+b62(core), fmt.Sprintf(`{"version":%d}`, v+1), http.StatusNotFound, "")
	m.refuses(alice, "PUT", shares+"/"+b62(core), `{"version":0}`, http.StatusBadRequest, "")
	if got := each(m.ok(alice, "GET", shares, ""), "teamName", "shares"); !slices.Equal(got, []string{"core"}) {
		t.Errorf("Plan is shared with %v", got)
	}
	m.refuses(bob, "GET", shares, "", http.StatusNotFound, "")
	m.refuses(alice, "GET", "/pano/"+davesDoc+"/shares", "", http.StatusNotFound, "")

	if d := at(m.ok(bob, "GET", list, ""), "docs", 0); at(d, "id") != plan || at(d, "title") != "Plan" || at(d, "ownerName") != "Alice" || at(d, "ownerId") != b62(alice) || at(d, "markdown") != nil {
		t.Errorf("the team's Pano lists %v", d)
	}
	d := at(m.ok(bob, "GET", list+"/"+plan, ""), "doc")
	if at(d, "markdown") != "# Plan\n\n![chart](chart.png)" || at(d, "ownerId") != b62(alice) || at(d, "ownerName") != "Alice" || at(d, "ownerPicture") != "a.png" || at(d, "tasks") != nil || at(d, "comments") != nil {
		t.Errorf("Bob reads Plan as %v", d)
	}
	files, attached := each(d, "url", "files"), each(d, "url", "attachments")
	if len(files) != 1 || len(attached) != 1 || !strings.HasPrefix(files[0], "/api/v1"+list+"/"+plan+"/files/") || !strings.HasPrefix(attached[0], "/api/v1"+list+"/"+plan+"/files/") {
		t.Fatalf("Plan's files are linked by %v and %v, not the team's route", files, attached)
	}
	if w := m.file(bob, files[0]); w.Code != http.StatusOK || w.Body.String() != "png bytes" || w.Header().Get("Content-Type") != "image/png" || !strings.HasPrefix(w.Header().Get("Content-Disposition"), "inline") {
		t.Errorf("Bob reads the chart as %d %v %q", w.Code, w.Header(), w.Body)
	}
	m.wantServed(bob, attached[0], "application/octet-stream", "attachment")

	opsPano := "/teams/" + b62(ops) + "/pano"
	for _, c := range []struct {
		what   string
		user   int64
		path   string
		status int
	}{
		{"Dave, outside, listing the team's Pano", dave, list, http.StatusNotFound},
		{"Dave, outside, reading Plan", dave, list + "/" + plan, http.StatusNotFound},
		{"Dave, outside, reading its chart", dave, strings.TrimPrefix(files[0], "/api/v1"), http.StatusNotFound},
		{"Bob reading Alice's unshared doc", bob, list + "/" + hers, http.StatusNotFound},
		{"Bob reading a file by way of the unshared doc", bob, strings.Replace(strings.TrimPrefix(files[0], "/api/v1"), plan, hers, 1), http.StatusNotFound},
		{"a file of Plan that is not there", bob, list + "/" + plan + "/files/" + b62(424242), http.StatusNotFound},
		{"Bob reading an unshared doc's file by way of Plan", bob, list + "/" + plan + "/files/" + secretFile, http.StatusNotFound},
		{"Bob reading Dave's doc by way of his team", bob, list + "/" + davesDoc, http.StatusNotFound},
		{"Bob reading Dave's doc by way of Dave's team", bob, opsPano + "/" + davesDoc, http.StatusNotFound},
		{"Bob listing Dave's team's Pano", bob, opsPano, http.StatusNotFound},
		{"Dave reading Plan by way of his own team", dave, opsPano + "/" + plan, http.StatusNotFound},
		{"Alice reading Plan by way of Dave's team", alice, opsPano + "/" + plan, http.StatusNotFound},
		{"a doc id that is not one", bob, list + "/!", http.StatusBadRequest},
		{"a file id that is not one", bob, list + "/" + plan + "/files/!", http.StatusBadRequest},
	} {
		if status, body := m.Call(c.user, "GET", c.path, ""); status != c.status {
			t.Errorf("%s answered %d %s, want %d", c.what, status, body, c.status)
		}
	}
	if got := each(m.ok(bob, "GET", list, ""), "id", "docs"); !slices.Equal(got, []string{plan}) {
		t.Errorf("Bob's team Pano lists %v, want Plan alone", got)
	}
	if got := each(m.ok(dave, "GET", opsPano, ""), "id", "docs"); !slices.Equal(got, []string{davesDoc}) {
		t.Errorf("Dave's team Pano lists %v, want his own doc alone", got)
	}

	m.refuses(alice, "DELETE", shares+"/"+b62(core), "", http.StatusBadRequest, "")
	if got := m.ok(alice, "DELETE", shares+"/"+b62(core)+"?version="+strconv.Itoa(v+1), ""); at(got, "version") != float64(v+2) {
		t.Errorf("Alice unsharing Plan answered %v", got)
	}
	m.refuses(bob, "GET", list+"/"+plan, "", http.StatusNotFound, "")
	if w := m.file(bob, files[0]); w.Code != http.StatusNotFound {
		t.Errorf("Bob reading the chart after the unshare answered %d", w.Code)
	}
	if got := each(m.ok(alice, "GET", teamPath("/activities"), ""), "action", "activities"); len(got) < 2 || got[0] != "pano.unshared" || got[1] != "pano.shared" {
		t.Errorf("the team's activity is %v, want the share and the unshare", got)
	}
}
