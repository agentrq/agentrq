// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package teamapi

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/mustafaturan/monoflake"
	"gorm.io/gorm"

	"github.com/agentrq/agentrq/backend/addon"
	teamctrl "github.com/agentrq/agentrq/backend/addons/teams/team"
	"github.com/agentrq/agentrq/backend/addons/teams/teammodel"
	"github.com/agentrq/agentrq/backend/addons/teams/teamview"
)

// hostView is the host's reads of a workspace's tasks, memory and Pano, and
// its task creation, as team mode takes them: each read made as the owner
// and answered with the REST API's body, as far as team mode reads it. The
// tasks are the database's, which the team store reads too; the rest is
// held here. What the server itself answers for each is its own to test.
type hostView struct {
	db  *gorm.DB
	ids *teamIDSequence
	// messages are a task's messages, as JSON, by task.
	messages map[int64]string
	// plans are a task's plan's content, by task.
	plans map[int64]string
	// files are the tasks' files, by task and file id.
	files map[string]addon.File
	// done is how many tasks were completed, and messages written, in a
	// workspace in the window asked.
	done map[int64][2]int
	// memories are a workspace's memories' content, by workspace and name.
	memories map[int64]map[string]string
	// docs are Pano docs, by id, and panoFiles their files, by doc and file.
	docs      map[int64]hostDoc
	panoFiles map[[2]int64]addon.File

	// posted and stats are what PostTask and TaskStats were asked.
	posted []addon.NewTask
	stats  []addon.StatsQuery
}

// hostDoc is a Pano doc: its owner, and the body the owner's read answers.
type hostDoc struct {
	owner int64
	body  string
}

// fileKey is the key of a task's file in hostView's files.
func fileKey(taskID int64, fileID string) string { return id62(taskID) + "/" + fileID }

// taskView is the task as the REST API renders it, as far as team mode
// reads it: its files linked where the owner reads them.
func (h *hostView) taskView(r taskRow) map[string]any {
	v := map[string]any{
		"id": id62(r.ID), "workspaceId": id62(r.WorkspaceID), "title": r.Title, "body": r.Body,
		"status": r.Status, "assignee": r.Assignee, "updatedAt": r.UpdatedAt,
	}
	var atts []map[string]any
	if r.Attachments != nil {
		_ = json.Unmarshal([]byte(*r.Attachments), &atts)
	}
	for _, a := range atts {
		a["url"] = fmt.Sprintf("/storage/artifacts/w-%d/%s/%v", r.WorkspaceID, id62(r.ID), a["id"])
	}
	v["attachments"] = atts
	if m, ok := h.messages[r.ID]; ok {
		v["messages"] = json.RawMessage(m)
	}
	return v
}

func (h *hostView) taskIn(ctx context.Context, workspaceID, taskID int64) (taskRow, error) {
	var rows []taskRow
	if err := h.db.WithContext(ctx).Where("id = ? AND workspace_id = ?", taskID, workspaceID).Limit(1).Find(&rows).Error; err != nil {
		return taskRow{}, err
	}
	if len(rows) == 0 {
		return taskRow{}, addon.ErrNotFound
	}
	return rows[0], nil
}

func (h *hostView) Tasks(ctx context.Context, q addon.TaskQuery) ([]json.RawMessage, error) {
	tx := h.db.WithContext(ctx).Where("workspace_id IN ?", q.WorkspaceIDs)
	if len(q.Status) > 0 {
		tx = tx.Where("status IN ?", q.Status)
	}
	var rows []taskRow
	if err := tx.Order("updated_at DESC, id DESC").Limit(q.Limit).Offset(q.Offset).Find(&rows).Error; err != nil {
		return nil, err
	}
	out := []json.RawMessage{}
	for _, r := range rows {
		b, _ := json.Marshal(h.taskView(r))
		out = append(out, b)
	}
	return out, nil
}

func (h *hostView) Task(ctx context.Context, workspaceID, taskID int64) (json.RawMessage, error) {
	r, err := h.taskIn(ctx, workspaceID, taskID)
	if err != nil {
		return nil, err
	}
	// The owner's page lists the owner's Pano docs about the task.
	return json.Marshal(map[string]any{"task": h.taskView(r), "panoDocs": []map[string]string{{"id": "x", "title": "private"}}})
}

func (h *hostView) TaskPlan(ctx context.Context, workspaceID, taskID int64) (json.RawMessage, error) {
	if _, err := h.taskIn(ctx, workspaceID, taskID); err != nil {
		return nil, err
	}
	p, ok := h.plans[taskID]
	if !ok {
		return nil, addon.ErrNotFound
	}
	return json.Marshal(map[string]any{"plan": map[string]any{"content": p, "version": 1}})
}

func (h *hostView) Attachment(ctx context.Context, workspaceID, taskID int64, attachmentID string) (addon.File, error) {
	if _, err := h.taskIn(ctx, workspaceID, taskID); err != nil {
		return addon.File{}, err
	}
	f, ok := h.files[fileKey(taskID, attachmentID)]
	if !ok {
		return addon.File{}, addon.ErrNotFound
	}
	return f, nil
}

func (h *hostView) TaskStats(_ context.Context, q addon.StatsQuery) (json.RawMessage, error) {
	// Kept past the request, whose buffer the route's strings may share.
	q.Range = strings.Clone(q.Range)
	h.stats = append(h.stats, q)
	var completed, messages int
	for _, id := range q.WorkspaceIDs {
		completed += h.done[id][0]
		messages += h.done[id][1]
	}
	return json.Marshal(map[string]any{"summary": map[string]int{"tasksCompleted": completed, "messages": messages}, "heatmap": map[string]any{}})
}

func (h *hostView) Memories(_ context.Context, workspaceID int64) (json.RawMessage, error) {
	ms := []map[string]string{}
	for name := range h.memories[workspaceID] {
		ms = append(ms, map[string]string{"id": name, "name": name})
	}
	slices.SortFunc(ms, func(a, b map[string]string) int { return strings.Compare(a["name"], b["name"]) })
	return json.Marshal(map[string]any{"memories": ms})
}

func (h *hostView) Memory(_ context.Context, workspaceID int64, name string) (json.RawMessage, error) {
	content, ok := h.memories[workspaceID][name]
	if !ok {
		return nil, addon.ErrNotFound
	}
	return json.Marshal(map[string]any{"memory": map[string]string{"id": name, "name": name, "content": content}})
}

func (h *hostView) PanoDoc(_ context.Context, userID, docID int64) (json.RawMessage, error) {
	d, ok := h.docs[docID]
	if !ok || d.owner != userID {
		return nil, addon.ErrNotFound
	}
	return json.RawMessage(d.body), nil
}

func (h *hostView) PanoFile(_ context.Context, userID, docID, fileID int64) (addon.File, error) {
	f, ok := h.panoFiles[[2]int64{docID, fileID}]
	if !ok || h.docs[docID].owner != userID {
		return addon.File{}, addon.ErrNotFound
	}
	return f, nil
}

// PostTask creates the task as the host does in the account's own
// workspace, not started; another's is not found.
func (h *hostView) PostTask(ctx context.Context, t addon.NewTask) (addon.PostedTask, error) {
	var n int64
	if err := h.db.WithContext(ctx).Model(&workspaceRow{}).Where("id = ? AND user_id = ?", t.WorkspaceID, t.UserID).Count(&n).Error; err != nil {
		return addon.PostedTask{}, err
	}
	if n == 0 {
		return addon.PostedTask{}, addon.ErrNotFound
	}
	atts := []map[string]string{}
	for i, f := range t.Attachments {
		atts = append(atts, map[string]string{"id": fmt.Sprintf("c%d", i), "filename": f.Filename, "mimeType": f.MimeType})
	}
	b, _ := json.Marshal(atts)
	stored := string(b)
	now := time.Now().UTC()
	r := taskRow{ID: h.ids.NextID(), UserID: t.UserID, WorkspaceID: t.WorkspaceID, CreatedBy: "human", Assignee: t.Assignee, Status: "notstarted",
		Title: t.Title, Body: t.Body, Attachments: &stored, CreatedAt: now, UpdatedAt: now}
	if err := h.db.WithContext(ctx).Create(&r).Error; err != nil {
		return addon.PostedTask{}, err
	}
	h.posted = append(h.posted, t)
	body, _ := json.Marshal(map[string]any{"task": h.taskView(r)})
	return addon.PostedTask{ID: r.ID, Body: body}, nil
}

// teamMode is the cast: Alice and Bob in team 10, Dave outside it.
//
//   - 100 "backend", Alice's, shared; 101 "backend fork" is its fork.
//   - 102 "secret", Alice's, not shared; 103 "old", shared, then archived.
//   - 200 "Backend ", Bob's, shared: the same team workspace as 100.
//   - 202 "api", Bob's, shared: a team workspace of its own.
//   - 201 "mine", Bob's, not shared: where he clones to.
type teamMode struct {
	app        *fiber.App
	db         *gorm.DB
	host       *hostView
	attachTask string // Alice's task in 100 with a file
	attachment string
	html, svg  string // two more of its files, a browser would run
}

var (
	teamTen  = monoflake.ID(10).String()
	ws100    = monoflake.ID(100).String()
	ws101    = monoflake.ID(101).String()
	ws102    = monoflake.ID(102).String()
	ws200    = monoflake.ID(200).String()
	ws201    = monoflake.ID(201).String()
	ws202    = monoflake.ID(202).String()
	task1010 = monoflake.ID(1010).String() // in 101, the fork
	task1020 = monoflake.ID(1020).String() // in 102, unshared
	task1030 = monoflake.ID(1030).String() // in 103, archived
	task2000 = monoflake.ID(2000).String() // Bob's, in 200
	task2010 = monoflake.ID(2010).String() // Bob's, in 201, unshared
)

// attachTaskID is Alice's task in 100 with files, a message and a plan.
const attachTaskID int64 = 1000

func newTeamMode(t *testing.T, db *gorm.DB) *teamMode {
	t.Helper()
	now := time.Now().UTC().Truncate(time.Second)
	archived := now.Add(-time.Hour)
	files := `[{"id":"n1","filename":"notes.txt","mimeType":"text/plain"},{"id":"h1","filename":"page.html","mimeType":"text/html"},{"id":"s1","filename":"pic.svg","mimeType":"image/svg+xml"}]`
	seed(t, db,
		&userRow{ID: 1, Name: "Alice", Email: "alice@example.com", Picture: "a.png"},
		&userRow{ID: 2, Name: "Bob", Email: "bob@example.com"},
		&userRow{ID: 3, Name: "Dave", Email: "dave@example.com"},
		&workspaceRow{ID: 100, UserID: 1, Name: "backend"},
		&workspaceRow{ID: 101, UserID: 1, Name: "backend fork", ForkOfID: 100},
		&workspaceRow{ID: 102, UserID: 1, Name: "secret"},
		&workspaceRow{ID: 103, UserID: 1, Name: "old", ArchivedAt: &archived},
		&workspaceRow{ID: 200, UserID: 2, Name: "Backend "},
		&workspaceRow{ID: 201, UserID: 2, Name: "mine"},
		&workspaceRow{ID: 202, UserID: 2, Name: "api"},
		&teammodel.Team{ID: 10, Name: "core", Version: 1, CreatedAt: now, UpdatedAt: now},
		&teammodel.TeamMember{ID: 11, TeamID: 10, UserID: 1},
		&teammodel.TeamMember{ID: 12, TeamID: 10, UserID: 2},
		&teammodel.TeamWorkspace{ID: 41, TeamID: 10, Name: "backend", NameKey: "backend"},
		&teammodel.TeamWorkspace{ID: 42, TeamID: 10, Name: "old", NameKey: "old"},
		&teammodel.TeamWorkspace{ID: 43, TeamID: 10, Name: "api", NameKey: "api"},
		&teammodel.WorkspaceShare{ID: 21, TeamID: 10, WorkspaceID: 100, UserID: 1, TeamWorkspaceID: 41},
		&teammodel.WorkspaceShare{ID: 22, TeamID: 10, WorkspaceID: 103, UserID: 1, TeamWorkspaceID: 42},
		&teammodel.WorkspaceShare{ID: 23, TeamID: 10, WorkspaceID: 200, UserID: 2, TeamWorkspaceID: 41},
		&teammodel.WorkspaceShare{ID: 24, TeamID: 10, WorkspaceID: 202, UserID: 2, TeamWorkspaceID: 43},
		// Dave's own team, and what it shares, is no business of team 10.
		&workspaceRow{ID: 300, UserID: 3, Name: "backend"},
		&teammodel.Team{ID: 30, Name: "other", Version: 1, CreatedAt: now, UpdatedAt: now},
		&teammodel.TeamMember{ID: 31, TeamID: 30, UserID: 3},
		&teammodel.TeamWorkspace{ID: 44, TeamID: 30, Name: "backend", NameKey: "backend"},
		&teammodel.WorkspaceShare{ID: 33, TeamID: 30, WorkspaceID: 300, UserID: 3, TeamWorkspaceID: 44},
		&taskRow{ID: 3000, UserID: 3, WorkspaceID: 300, Title: "dave's", Status: "notstarted", CreatedAt: now, UpdatedAt: now},
		&taskRow{ID: attachTaskID, UserID: 1, WorkspaceID: 100, Title: "ship it", Body: "the body", Status: "notstarted", Assignee: "human", CreatedBy: "human",
			Attachments: &files, CreatedAt: now, UpdatedAt: now},
		&taskRow{ID: 1010, UserID: 1, WorkspaceID: 101, Title: "in the fork", Status: "ongoing", CreatedAt: now, UpdatedAt: now.Add(-3 * time.Minute)},
		&taskRow{ID: 1020, UserID: 1, WorkspaceID: 102, Title: "secret", Status: "notstarted", CreatedAt: now, UpdatedAt: now},
		&taskRow{ID: 1030, UserID: 1, WorkspaceID: 103, Title: "archived", Status: "notstarted", CreatedAt: now, UpdatedAt: now},
		&taskRow{ID: 2000, UserID: 2, WorkspaceID: 200, Title: "bob's", Status: "completed", CreatedAt: now, UpdatedAt: now.Add(-2 * time.Minute)},
		&taskRow{ID: 2010, UserID: 2, WorkspaceID: 201, Title: "bob's own", Status: "notstarted", CreatedAt: now, UpdatedAt: now},
		// A memory's last write, which a teammate's list tells.
		&memoryRow{ID: 31, UserID: 1, WorkspaceID: 100, Name: "memory.md", Content: "alice's notes", CreatedAt: now, UpdatedAt: now},
		&memoryRow{ID: 33, UserID: 2, WorkspaceID: 200, Name: "memory.md", Content: "bob's notes", CreatedAt: now, UpdatedAt: now},
	)

	ids := &teamIDSequence{}
	host := &hostView{
		db: db, ids: ids,
		messages: map[int64]string{attachTaskID: `[{"id":"` + id62(41) + `","sender":"agent","text":"on it",` +
			`"attachments":[{"id":"m1","filename":"log.txt","mimeType":"text/plain","url":"/storage/artifacts/w-1/x/m1"}]}]`},
		plans: map[int64]string{attachTaskID: "1. ship"},
		files: map[string]addon.File{
			fileKey(attachTaskID, "n1"): {Filename: "notes.txt", MimeType: "text/plain", Data: []byte("file bytes")},
			fileKey(attachTaskID, "h1"): {Filename: "page.html", MimeType: "text/html", Data: []byte("<script>alert(document.cookie)</script>")},
			fileKey(attachTaskID, "s1"): {Filename: "pic.svg", MimeType: "image/svg+xml", Data: []byte(`<svg onload="alert(1)"/>`)},
			fileKey(attachTaskID, "m1"): {Filename: "log.txt", MimeType: "text/plain", Data: []byte("log")},
		},
		done: map[int64][2]int{100: {1, 0}, 101: {1, 0}, 200: {1, 1}, 102: {1, 0}, 103: {1, 0}, 201: {1, 0}},
		memories: map[int64]map[string]string{
			100: {"memory.md": "alice's notes"}, 102: {"memory.md": "secret notes"}, 200: {"memory.md": "bob's notes"},
		},
		docs:      map[int64]hostDoc{},
		panoFiles: map[[2]int64]addon.File{},
	}
	store := teamStore(db)
	teams := teamctrl.New(teamctrl.Params{Repository: store, Accounts: accounts{db}, IDGen: ids, Skills: keepNothing{}, BaseURL: "https://rq", MaxInvitesPerDay: 5})
	tv := teamview.New(teamview.Params{Teams: teams, Tasks: host, Reads: host, Repository: store})

	// The team routes, signed in as X-Test-User names.
	app := fiber.New()
	app.Use(func(c fiber.Ctx) error {
		c.Locals("user_id", c.Get("X-Test-User"))
		return c.Next()
	})
	Routes(withHost(Params{Teams: teams, View: tv}))(app.Group("/api/v1"))
	return &teamMode{app: app, db: db, host: host, attachTask: id62(attachTaskID), attachment: "n1", html: "h1", svg: "s1"}
}

// get is a GET as user, decoded.
func (m *teamMode) get(t *testing.T, user, path string) (int, map[string]any) {
	t.Helper()
	return call(t, m.app, user, http.MethodGet, path, "")
}

func TestTeamMode(t *testing.T) {
	for name, db := range databases(t) {
		t.Run(name, func(t *testing.T) {
			m := newTeamMode(t, db)
			t.Run("workspaces", m.workspaces)
			t.Run("tasks", m.tasks)
			t.Run("task", m.task)
			t.Run("attachment", m.attachmentRoute)
			t.Run("analytics", m.analytics)
			t.Run("removed routes", m.removedRoutes)
			t.Run("clone", m.clone)
			t.Run("skills", m.skills)
			t.Run("teammate memories", m.teammateMemories)
			t.Run("teammate memory read", m.teammateMemoryRead)
			t.Run("pano", m.pano)
			t.Run("unshare and remove", m.unshareAndRemove)
			t.Run("a team's life", m.flow)
		})
	}
}

func (m *teamMode) workspaces(t *testing.T) {
	status, body := m.get(t, bobID, "/teams/"+teamTen+"/workspaces")
	expectStatus(t, "Bob listing the team's workspaces", status, http.StatusOK, body)
	if got := idsOf(body, "workspaces", "id"); !sameList(got, ws202, ws200, ws100, ws101) {
		t.Errorf("Bob sees %v, want 202, then 200, 100 and its fork by team workspace and name: never the unshared 102 or the archived 103", got)
	}
	if got := idsOf(body, "workspaces", "sharedName"); !sameList(got, "api", "backend", "backend", "backend") {
		t.Errorf("the shared names are %v: the team workspace's, a fork's its parent's", got)
	}
	ws, _ := body["workspaces"].([]any)
	if len(ws) == 4 {
		fork, _ := ws[3].(map[string]any)
		owner, _ := fork["owner"].(map[string]any)
		if fork["forkOfId"] != ws100 || fork["name"] != "backend fork" || fork["group"] != nil || owner["name"] != "Alice" || owner["userId"] != aliceID {
			t.Errorf("the fork reads %v", fork)
		}
	}
	status, body = m.get(t, daveID, "/teams/"+teamTen+"/workspaces")
	expectStatus(t, "Dave, outside, listing", status, http.StatusNotFound, body)
	status, body = m.get(t, bobID, "/teams/!/workspaces")
	expectStatus(t, "a team id that is not one", status, http.StatusBadRequest, body)
}

func (m *teamMode) tasks(t *testing.T) {
	base := "/teams/" + teamTen + "/tasks"
	status, body := m.get(t, bobID, base)
	expectStatus(t, "Bob listing the team's tasks", status, http.StatusOK, body)
	if got := idsOf(body, "tasks", "id"); !sameList(got, m.attachTask, task2000, task1010) {
		t.Errorf("Bob lists %v, newest activity first, with nothing from 102, 103 or 201", got)
	}
	if ts, _ := body["tasks"].([]any); len(ts) > 0 {
		first, _ := ts[0].(map[string]any)
		owner, _ := first["owner"].(map[string]any)
		if owner["name"] != "Alice" || first["sharedName"] != "backend" || first["group"] != nil || first["title"] != "ship it" {
			t.Errorf("the first task reads %v", first)
		}
		if got, want := fileLinks(first), m.teamLinks(); got != want {
			t.Errorf("the listed task links its files to %q, want the team's route %q", got, want)
		}
	}
	for q, want := range map[string][]string{
		"?status=completed":                 {task2000},
		"?status=ongoing,notstarted":        {m.attachTask, task1010},
		"?member=" + bobID:                  {task2000},
		"?workspace=%20BACKEND":             {m.attachTask, task2000, task1010},
		"?workspace=api":                    {},
		"?workspace=frontend":               {},
		"?group=frontend":                   {m.attachTask, task2000, task1010},
		"?limit=1&offset=1":                 {task2000},
		"?limit=0&offset=-4":                {m.attachTask, task2000, task1010},
		"?member=" + daveID:                 {},
		"?member=" + aliceID + "&limit=100": {m.attachTask, task1010},
	} {
		status, body := m.get(t, bobID, base+q)
		if got := idsOf(body, "tasks", "id"); status != http.StatusOK || !sameList(got, want...) {
			t.Errorf("%s answered %d %v, want %v", q, status, got, want)
		}
	}
	status, body = m.get(t, bobID, base+"?member=!")
	expectStatus(t, "a member id that is not one", status, http.StatusBadRequest, body)
	status, body = m.get(t, daveID, base)
	expectStatus(t, "Dave, outside, listing tasks", status, http.StatusNotFound, body)
}

func (m *teamMode) task(t *testing.T) {
	path := "/teams/" + teamTen + "/tasks/"
	status, body := m.get(t, bobID, path+m.attachTask)
	expectStatus(t, "Bob reading Alice's task", status, http.StatusOK, body)
	plan, _ := body["plan"].(map[string]any)
	owner, _ := body["owner"].(map[string]any)
	ws, _ := body["workspace"].(map[string]any)
	task, _ := body["task"].(map[string]any)
	if task["title"] != "ship it" || plan["content"] != "1. ship" || owner["name"] != "Alice" || ws["id"] != ws100 || ws["sharedName"] != "backend" {
		t.Errorf("Alice's task reads %v", body)
	}
	if msgs, _ := task["messages"].([]any); len(msgs) != 1 {
		t.Errorf("the task's messages are %v", task["messages"])
	}
	want := m.teamLinks()
	if got := fileLinks(task); got != want {
		t.Errorf("the task links its files to %q, want the team's route %q", got, want)
	}
	// The link is one the reader can follow.
	link := strings.Fields(want)[0]
	if status, _, b := m.raw(t, bobID, strings.TrimPrefix(link, "/api/v1")); status != http.StatusOK || b != "file bytes" {
		t.Errorf("following %s answered %d %q", link, status, b)
	}
	if docs, ok := body["panoDocs"].([]any); ok && len(docs) > 0 {
		t.Errorf("a teammate sees the owner's Pano docs %v", docs)
	}

	status, body = m.get(t, aliceID, path+task1010)
	if status != http.StatusOK || body["plan"] != nil {
		t.Errorf("a task in the fork, which follows its parent's share, answered %d %v with no plan", status, body)
	}
	status, body = m.get(t, aliceID, path+task2000)
	expectStatus(t, "Alice reading Bob's shared task", status, http.StatusOK, body)
	for what, id := range map[string]string{
		"a task in an unshared workspace":       task1020,
		"a task in an archived workspace":       task1030,
		"Bob's task in his unshared workspace":  task2010,
		"a task that does not exist":            monoflake.ID(999).String(),
		"a task the team cannot see, by its id": monoflake.ID(5).String(),
		"a task shared with another team":       monoflake.ID(3000).String(),
	} {
		status, body := m.get(t, aliceID, path+id)
		expectStatus(t, what, status, http.StatusNotFound, body)
	}
	status, body = m.get(t, daveID, path+m.attachTask)
	expectStatus(t, "Dave, outside, reading a task", status, http.StatusNotFound, body)
	status, body = m.get(t, bobID, path+"!")
	expectStatus(t, "a task id that is not one", status, http.StatusBadRequest, body)
}

// teamLinks is team 10's links to the files of Alice's task, its own then
// its message's.
func (m *teamMode) teamLinks() string {
	base := "/api/v1/teams/" + teamTen + "/tasks/" + m.attachTask + "/attachments/"
	return base + m.attachment + " " + base + m.html + " " + base + m.svg + " " + base + "m1"
}

// fileLinks is the url of every file of task, its own then its messages'.
func fileLinks(task map[string]any) string {
	var out []string
	add := func(list any) {
		items, _ := list.([]any)
		for _, it := range items {
			a, _ := it.(map[string]any)
			u, _ := a["url"].(string)
			out = append(out, u)
		}
	}
	add(task["attachments"])
	msgs, _ := task["messages"].([]any)
	for _, it := range msgs {
		msg, _ := it.(map[string]any)
		add(msg["attachments"])
	}
	return strings.Join(out, " ")
}

// raw is a GET as user, undecoded.
func (m *teamMode) raw(t *testing.T, user, path string) (int, http.Header, string) {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/api/v1"+path, nil)
	req.Header.Set("X-Test-User", user)
	resp, err := m.app.Test(req, fiber.TestConfig{Timeout: 0, FailOnTimeout: false})
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, resp.Header, string(b)
}

// attachmentRoute: a teammate's file is handed to the host's SendFile as
// the owner's read gives it, which serves it sandboxed as the owner's own
// route does; that it does is the server's to test.
func (m *teamMode) attachmentRoute(t *testing.T) {
	path := "/teams/" + teamTen + "/tasks/" + m.attachTask + "/attachments/" + m.attachment
	status, hdr, body := m.raw(t, bobID, path)
	if status != http.StatusOK || body != "file bytes" || hdr.Get("Content-Type") != "text/plain" || !strings.Contains(hdr.Get("Content-Disposition"), "notes.txt") {
		t.Errorf("Bob reading Alice's file answered %d %v %q", status, hdr, body)
	}
	for _, id := range []string{m.html, m.svg} {
		f := m.host.files[fileKey(attachTaskID, id)]
		status, hdr, body := m.raw(t, bobID, "/teams/"+teamTen+"/tasks/"+m.attachTask+"/attachments/"+id)
		if status != http.StatusOK || body != string(f.Data) || hdr.Get("Content-Type") != f.MimeType || !strings.Contains(hdr.Get("Content-Disposition"), f.Filename) {
			t.Errorf("%s answered %d %v %q, want %s sent as it is", id, status, hdr, body, f.Filename)
		}
	}
	status, _, _ = m.raw(t, daveID, path)
	if status != http.StatusNotFound {
		t.Errorf("Dave, outside, reading the file answered %d", status)
	}
	status, _, _ = m.raw(t, bobID, "/teams/"+teamTen+"/tasks/"+task1020+"/attachments/"+m.attachment)
	if status != http.StatusNotFound {
		t.Errorf("the file by way of an unshared task answered %d", status)
	}
	status, _, _ = m.raw(t, bobID, "/teams/"+teamTen+"/tasks/"+m.attachTask+"/attachments/nope")
	if status != http.StatusNotFound {
		t.Errorf("a file that is not there answered %d", status)
	}
	status, _, _ = m.raw(t, bobID, "/teams/!/tasks/"+m.attachTask+"/attachments/"+m.attachment)
	if status != http.StatusBadRequest {
		t.Errorf("a team id that is not one answered %d", status)
	}
}

// A team's analytics sum what its members read: the shared workspaces and
// a shared one's fork, never an unshared, archived or outside workspace.
func (m *teamMode) analytics(t *testing.T) {
	path := "/teams/" + teamTen + "/analytics"
	summary := func(body map[string]any) map[string]any { s, _ := body["summary"].(map[string]any); return s }
	m.host.stats = nil
	status, body := m.get(t, bobID, path+"?range=7d")
	expectStatus(t, "Bob reading the team's analytics", status, http.StatusOK, body)
	if s := summary(body); s["tasksCompleted"] != float64(3) || s["messages"] != float64(1) {
		t.Errorf("the summary is %v: want 3 completions (100, its fork and 200) and 1 message, nothing from 102, 103 or 201", s)
	}
	if _, ok := body["heatmap"].(map[string]any); !ok {
		t.Errorf("no heatmap in %v", body)
	}
	status, body = m.get(t, bobID, path+"?workspace=api")
	if s := summary(body); status != http.StatusOK || s["tasksCompleted"] != float64(0) {
		t.Errorf("a team workspace with nothing done answered %d %v", status, body)
	}
	from, to := time.Now().Add(-2*time.Hour).Unix(), time.Now().Unix()
	status, body = m.get(t, aliceID, fmt.Sprintf("%s?range=custom&from=%d&to=%d&workspace=%%20BACKEND", path, from, to))
	if s := summary(body); status != http.StatusOK || s["tasksCompleted"] != float64(3) {
		t.Errorf("one team workspace over a custom window answered %d %v", status, body)
	}
	// The window asked is the host's to sum over; 7 days unless one is asked.
	if q := m.host.stats; len(q) != 3 || q[0].Range != "7d" || q[1].Range != "7d" || q[2].Range != "custom" || q[2].From != from || q[2].To != to {
		t.Errorf("the host was asked %+v", q)
	}
	status, body = m.get(t, daveID, path)
	expectStatus(t, "Dave, outside, reading analytics", status, http.StatusNotFound, body)
}

// The team's memory and the members' memory index are gone: their routes
// answer as any unknown route does.
func (m *teamMode) removedRoutes(t *testing.T) {
	for _, r := range []struct{ method, path string }{
		{http.MethodGet, "/memory"}, {http.MethodPut, "/memory"},
		{http.MethodGet, "/memory/index"}, {http.MethodGet, "/workspaces/" + ws100 + "/memory/memory.md"},
	} {
		status, body := call(t, m.app, bobID, r.method, "/teams/"+teamTen+r.path, "")
		if status != http.StatusNotFound && status != http.StatusMethodNotAllowed {
			t.Errorf("%s %s answered %d %v, want it gone", r.method, r.path, status, body)
		}
	}
}

// clone: the copy is made by the host's PostTask, as a person makes a
// task, with the task's files as the owner's read gives them. That the
// server stores them as files a browser cannot run is its own to test.
func (m *teamMode) clone(t *testing.T) {
	path := "/teams/" + teamTen + "/tasks/" + m.attachTask + "/clone"
	m.host.posted = nil
	status, body := call(t, m.app, bobID, http.MethodPost, path, `{"workspaceId":"`+ws201+`","assignee":"agent","status":"ongoing"}`)
	expectStatus(t, "Bob cloning Alice's task into his workspace, for his agent", status, http.StatusCreated, body)
	created, _ := body["task"].(map[string]any)
	id, _ := created["id"].(string)
	var clone taskRow
	if err := m.db.First(&clone, monoflake.IDFromBase62(id).Int64()).Error; err != nil {
		t.Fatalf("the clone %v: %v", body, err)
	}
	note := "the body\n\n---\nCloned from [core / Alice / backend](/teams/" + teamTen + "/workspaces/" + ws100 + "/tasks/" + m.attachTask + ")"
	if clone.WorkspaceID != 201 || clone.UserID != 2 || clone.Status != "notstarted" || clone.Title != "ship it" || clone.Body != note || clone.Assignee != "agent" {
		t.Errorf("the clone is %+v: want it not started, whatever status was sent", clone)
	}
	if len(m.host.posted) != 1 {
		t.Fatalf("the host was asked to create %d tasks", len(m.host.posted))
	}
	var got []string
	for _, f := range m.host.posted[0].Attachments {
		got = append(got, f.Filename+" "+f.MimeType+" "+string(f.Data))
	}
	if want := []string{"notes.txt text/plain file bytes", "page.html text/html <script>alert(document.cookie)</script>", `pic.svg image/svg+xml <svg onload="alert(1)"/>`}; !slices.Equal(got, want) {
		t.Errorf("the clone's files are %q, want all three as the owner's read gives them", got)
	}

	status, body = call(t, m.app, bobID, http.MethodPost, "/teams/"+teamTen+"/tasks/"+task2000+"/clone", `{"workspaceId":"`+ws201+`"}`)
	if created, _ := body["task"].(map[string]any); status != http.StatusCreated || created["status"] != "notstarted" || created["assignee"] != "human" {
		t.Errorf("a clone with no assignee answered %d %v, want it a human's, not started", status, body)
	}
	status, body = call(t, m.app, bobID, http.MethodPost, path, `{"workspaceId":"`+ws100+`"}`)
	expectStatus(t, "Bob cloning into Alice's workspace", status, http.StatusNotFound, body)
	status, body = call(t, m.app, bobID, http.MethodPost, path, `{"workspaceId":"`+ws201+`","assignee":"robot"}`)
	if status != http.StatusUnprocessableEntity || errorMessage(body) != `a clone is for a human or an agent, not "robot"` {
		t.Errorf("a clone for a robot answered %d %v", status, body)
	}
	status, body = call(t, m.app, bobID, http.MethodPost, "/teams/"+teamTen+"/tasks/"+task1020+"/clone", `{"workspaceId":"`+ws201+`"}`)
	expectStatus(t, "cloning an unshared task", status, http.StatusNotFound, body)
	status, body = call(t, m.app, daveID, http.MethodPost, path, `{"workspaceId":"`+ws201+`"}`)
	expectStatus(t, "Dave, outside, cloning", status, http.StatusNotFound, body)
	status, body = call(t, m.app, bobID, http.MethodPost, path, `{"workspaceId":"!"}`)
	expectStatus(t, "a workspace id that is not one", status, http.StatusBadRequest, body)
	status, body = call(t, m.app, bobID, http.MethodPost, path, `{`)
	expectStatus(t, "a body that is not JSON", status, http.StatusBadRequest, body)
}

// skills: the teammates' own skills are no longer listed, read or linked
// to a team; a team workspace's own skills are.
func (m *teamMode) skills(t *testing.T) {
	for _, path := range []string{"/teams/" + teamTen + "/skills", "/teams/" + teamTen + "/skills/deploy"} {
		status, body := m.get(t, aliceID, path)
		expectStatus(t, "the retired "+path, status, http.StatusNotFound, body)
	}
	status, body := call(t, m.app, bobID, http.MethodPost, "/teams/"+teamTen+"/skills/alice-only/add", `{"workspaceIds":["`+ws201+`"]}`)
	expectStatus(t, "the retired add", status, http.StatusNotFound, body)
}

// An unshared workspace and a removed member stop reading at once.
func (m *teamMode) unshareAndRemove(t *testing.T) {
	_, body := m.get(t, bobID, "/teams/"+teamTen)
	version, _ := body["version"].(float64)
	status, body := call(t, m.app, bobID, http.MethodDelete, fmt.Sprintf("/workspaces/%s/shares/%s?version=%d", ws200, teamTen, int(version)), "")
	if status != http.StatusOK || body["version"] != version+1 {
		t.Fatalf("Bob unsharing 200 answered %d %v", status, body)
	}
	status, body = m.get(t, aliceID, "/teams/"+teamTen+"/tasks/"+task2000)
	expectStatus(t, "a task of a workspace just unshared", status, http.StatusNotFound, body)
	status, body = m.get(t, aliceID, "/teams/"+teamTen+"/tasks")
	if got := idsOf(body, "tasks", "id"); status != http.StatusOK || sameList(got) || strings.Contains(strings.Join(got, ","), task2000) {
		t.Errorf("after the unshare Alice lists %d %v", status, got)
	}

	status, body = call(t, m.app, aliceID, http.MethodDelete, fmt.Sprintf("/teams/%s/members/%s?version=%d", teamTen, bobID, int(version)+1), "")
	if status != http.StatusOK || body["version"] != version+2 {
		t.Fatalf("Alice removing Bob answered %d %v", status, body)
	}
	for _, p := range []string{"/tasks", "/tasks/" + m.attachTask, "/tasks/" + m.attachTask + "/attachments/" + m.attachment,
		"/workspaces", "/skills", "/activities"} {
		status, body := m.get(t, bobID, "/teams/"+teamTen+p)
		expectStatus(t, "Bob, just removed, reading "+p, status, http.StatusNotFound, body)
	}
}

// A team from the start: made, an invitation sent and accepted, a workspace
// shared, every step in the activity, and a change from a version another
// change replaced refused with the version now.
func (m *teamMode) flow(t *testing.T) {
	status, body := call(t, m.app, aliceID, http.MethodPost, "/teams", `{"name":"launch"}`)
	expectStatus(t, "Alice making a team", status, http.StatusCreated, body)
	team, _ := body["id"].(string)
	status, body = call(t, m.app, aliceID, http.MethodPost, "/teams/"+team+"/invitations", `{"email":"dave@example.com","version":1}`)
	expectStatus(t, "Alice inviting Dave", status, http.StatusCreated, body)
	link, _ := body["link"].(string)
	_, token, _ := strings.Cut(link, "#")
	status, body = call(t, m.app, daveID, http.MethodPost, "/invitations/accept", `{"token":"`+token+`"}`)
	if status != http.StatusOK || body["version"] != float64(3) || body["memberCount"] != float64(2) {
		t.Fatalf("Dave accepting answered %d %v", status, body)
	}
	status, body = call(t, m.app, daveID, http.MethodPut, "/workspaces/"+monoflake.ID(300).String()+"/shares/"+team, `{"version":3}`)
	if status != http.StatusOK || body["version"] != float64(4) {
		t.Fatalf("Dave sharing answered %d %v", status, body)
	}
	status, body = m.get(t, aliceID, "/teams/"+team+"/workspaces")
	if got := idsOf(body, "workspaces", "sharedName"); status != http.StatusOK || !sameList(got, "backend") {
		t.Errorf("the new team's workspaces answered %d %v", status, got)
	}
	status, body = m.get(t, aliceID, "/teams/"+team+"/activities")
	if got := idsOf(body, "activities", "action"); status != http.StatusOK || body["version"] != float64(4) ||
		!sameList(got, "workspace.shared", "teamWorkspace.created", "invitation.accepted", "member.invited", "team.created") {
		t.Errorf("the activity answered %d %v at %v", status, got, body["version"])
	}
	status, body = call(t, m.app, aliceID, http.MethodPatch, "/teams/"+team, `{"name":"liftoff","version":2}`)
	if status != http.StatusConflict || body["conflict"] != true || body["version"] != float64(4) {
		t.Errorf("a rename from version 2 answered %d %v, want 409 at version 4", status, body)
	}
	status, body = call(t, m.app, aliceID, http.MethodPatch, "/teams/"+team, `{"name":"liftoff","version":4}`)
	if status != http.StatusOK || body["name"] != "liftoff" || body["version"] != float64(5) {
		t.Errorf("a rename from version 4 answered %d %v", status, body)
	}
}

// Each member chooses, for their own shared workspace, whose memory its
// agent reads: everyone by default, and a choice changes nobody else's.
func (m *teamMode) teammateMemories(t *testing.T) {
	path := func(ws string) string { return "/workspaces/" + ws + "/teammate-memories" }
	status, body := m.get(t, aliceID, path(ws100))
	if status != http.StatusOK || !sameList(idsOf(body, "teammates", "userId"), bobID) || !sameList(idsOf(body, "teammates", "workspaceId"), ws200) {
		t.Fatalf("alice's teammates in backend: %d %v", status, body)
	}
	bob := body["teammates"].([]any)[0].(map[string]any)
	if bob["name"] != "Bob" || bob["included"] != true || bob["updatedAt"] == nil {
		t.Errorf("bob, as alice sees him: %v", bob)
	}
	if status, body = m.get(t, bobID, path(ws202)); status != http.StatusOK || len(idsOf(body, "teammates", "userId")) != 0 {
		t.Errorf("a team workspace of bob's alone: %d %v", status, body)
	}
	for _, ws := range []string{ws100, ws102, monoflake.ID(999).String()} {
		if status, _ = m.get(t, bobID, path(ws)); status != http.StatusNotFound {
			t.Errorf("bob lists %s, not his: %d, want 404", ws, status)
		}
	}

	put := func(user, ws, who, payload string) (int, map[string]any) {
		return call(t, m.app, user, http.MethodPut, path(ws)+"/"+who, payload)
	}
	if status, body = put(aliceID, ws100, bobID, `{"included":false}`); status != http.StatusOK || body["teammate"].(map[string]any)["included"] != false {
		t.Fatalf("alice leaves bob out: %d %v", status, body)
	}
	if _, body = m.get(t, aliceID, path(ws100)); body["teammates"].([]any)[0].(map[string]any)["included"] != false {
		t.Errorf("bob is still included for alice: %v", body)
	}
	if _, body = m.get(t, bobID, path(ws200)); !sameList(idsOf(body, "teammates", "userId"), aliceID) || body["teammates"].([]any)[0].(map[string]any)["included"] != true {
		t.Errorf("alice's choice changed bob's: %v", body)
	}
	for _, tc := range []struct{ user, ws, who, payload string }{
		{bobID, ws100, aliceID, `{"included":false}`}, // someone else's workspace
		{aliceID, ws100, aliceID, `{"included":false}`},
		{aliceID, ws100, daveID, `{"included":false}`}, // not a teammate there
		{aliceID, ws102, bobID, `{"included":false}`},  // not shared
	} {
		if status, _ = put(tc.user, tc.ws, tc.who, tc.payload); status != http.StatusNotFound {
			t.Errorf("%s sets %s in %s: %d, want 404", tc.user, tc.who, tc.ws, status)
		}
	}
	for _, payload := range []string{`{}`, `{"included":"no"}`} {
		if status, _ = put(aliceID, ws100, bobID, payload); status != http.StatusBadRequest {
			t.Errorf("payload %s: %d, want 400", payload, status)
		}
	}
	if status, _ = put(aliceID, ws100, "!", `{"included":true}`); status != http.StatusBadRequest {
		t.Errorf("a bad user id: %d, want 400", status)
	}
	if status, body = put(aliceID, ws100, bobID, `{"included":true}`); status != http.StatusOK || body["teammate"].(map[string]any)["included"] != true {
		t.Errorf("alice takes bob back: %d %v", status, body)
	}
}

// A member reads a teammate's memories, read-only, from their own shared
// workspace, whether or not its agent's index includes that teammate.
func (m *teamMode) teammateMemoryRead(t *testing.T) {
	path := func(ws, of string) string { return "/workspaces/" + ws + "/teammate-memories/" + of + "/memories" }
	if status, body := call(t, m.app, aliceID, http.MethodPut, "/workspaces/"+ws100+"/teammate-memories/"+bobID, `{"included":false}`); status != http.StatusOK {
		t.Fatalf("alice leaves bob out: %d %v", status, body)
	}
	status, body := m.get(t, aliceID, path(ws100, ws200))
	if status != http.StatusOK || !sameList(idsOf(body, "memories", "name"), "memory.md") {
		t.Fatalf("bob's memories, as alice reads them: %d %v", status, body)
	}
	status, body = m.get(t, aliceID, path(ws100, ws200)+"/memory.md")
	if status != http.StatusOK || body["memory"].(map[string]any)["content"] != "bob's notes" {
		t.Fatalf("bob's memory.md, as alice reads it: %d %v", status, body)
	}
	if status, body = m.get(t, bobID, path(ws200, ws100)+"/memory.md"); status != http.StatusOK || body["memory"].(map[string]any)["content"] != "alice's notes" {
		t.Errorf("alice's memory.md, as bob reads it: %d %v", status, body)
	}
	for _, tc := range []struct{ user, ws, of string }{
		{aliceID, ws100, ws100},                      // her own
		{aliceID, ws100, ws102},                      // not shared
		{bobID, ws100, ws200},                        // someone else's workspace
		{bobID, ws202, ws100},                        // another team workspace
		{aliceID, ws100, monoflake.ID(999).String()}, // no workspace
	} {
		if status, _ = m.get(t, tc.user, path(tc.ws, tc.of)); status != http.StatusNotFound {
			t.Errorf("%s lists %s from %s: %d, want 404", tc.user, tc.of, tc.ws, status)
		}
		if status, _ = m.get(t, tc.user, path(tc.ws, tc.of)+"/memory.md"); status != http.StatusNotFound {
			t.Errorf("%s reads %s from %s: %d, want 404", tc.user, tc.of, tc.ws, status)
		}
	}
	if status, _ = m.get(t, aliceID, path(ws100, ws200)+"/missing.md"); status != http.StatusNotFound {
		t.Errorf("a memory bob never wrote: %d, want 404", status)
	}
	// httptest.NewRequest refuses a malformed escape, so the raw path is set by hand.
	raw := "/api/v1" + path(ws100, ws200) + "/%zz"
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.URL.Opaque = raw // Fiber's Test writes an opaque URL as it stands
	req.Header.Set("X-Test-User", aliceID)
	if res, err := m.app.Test(req, fiber.TestConfig{Timeout: 0, FailOnTimeout: false}); err != nil || res.StatusCode != http.StatusBadRequest {
		t.Errorf("a name that is not one: %v %v, want 400", res, err)
	}
	if status, _ = m.get(t, aliceID, path(ws100, "!")); status != http.StatusBadRequest {
		t.Errorf("a bad workspace id: %d, want 400", status)
	}
	if status, body = call(t, m.app, aliceID, http.MethodPut, "/workspaces/"+ws100+"/teammate-memories/"+bobID, `{"included":true}`); status != http.StatusOK {
		t.Errorf("alice takes bob back: %d %v", status, body)
	}
}
