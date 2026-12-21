// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/addons/teams/teammodel"

	"github.com/glebarez/sqlite"
	"github.com/gofiber/fiber/v3"
	"github.com/mustafaturan/monoflake"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/agentrq/agentrq/backend/addon"
	teamctrl "github.com/agentrq/agentrq/backend/addons/teams/team"
	"github.com/agentrq/agentrq/backend/addons/teams/teamapi"
	"github.com/agentrq/agentrq/backend/addons/teams/teamskill"
	"github.com/agentrq/agentrq/backend/addons/teams/teamview"
	"github.com/agentrq/agentrq/backend/internal/controller/addonread"
	"github.com/agentrq/agentrq/backend/internal/controller/crud"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	handlerapi "github.com/agentrq/agentrq/backend/internal/handler/api"
	mapper "github.com/agentrq/agentrq/backend/internal/mapper/api"
	modelmapper "github.com/agentrq/agentrq/backend/internal/mapper/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/agentrq/agentrq/backend/internal/service/auth"
	"github.com/agentrq/agentrq/backend/internal/service/storage"
)

// These are Teams' team mode routes over the server's own reads: its task
// list, task page, files, analytics, task creation, memories and Pano, as
// addon.Host gives them, with the server's routes beside them. The Teams
// add-on tests the routes on a host of its own; what is tested here is what
// the server answers them.

type tmConn struct{ db *gorm.DB }

func (c tmConn) Conn(context.Context) *gorm.DB { return c.db }
func (c tmConn) Close(context.Context)         {}

type tmIDs struct{ n int64 }

func (s *tmIDs) NextID() int64 { s.n++; return 5000 + s.n }

// tmHost is p with the functions the server's addon.Host gives the team
// routes: the server's own.
func tmHost(p teamapi.Params) teamapi.Params {
	p.UserID = func(c fiber.Ctx) string {
		id, _ := c.Locals("user_id").(string)
		return id
	}
	p.Request = handlerapi.RequestContext
	p.Audit = handlerapi.AuditOK
	p.AuditRefused = handlerapi.AuditRefused
	p.SendFile = func(c fiber.Ctx, f addon.File) error { return handlerapi.SendFile(c, f.MimeType, f.Filename, f.Data) }
	return p
}

var (
	tmAlice = monoflake.ID(1).String()
	tmBob   = monoflake.ID(2).String()
	tmDave  = monoflake.ID(3).String()
)

// tmCall sends a request as user and returns the status and the decoded body.
func tmCall(t *testing.T, app *fiber.App, user, method, path, body string) (int, map[string]any) {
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

func tmExpectStatus(t *testing.T, what string, got, want int, body map[string]any) {
	t.Helper()
	if got != want {
		t.Errorf("%s answered %d (%v), want %d", what, got, body, want)
	}
}

func tmErrorMessage(body map[string]any) string {
	e, _ := body["error"].(map[string]any)
	s, _ := e["message"].(string)
	return s
}

// tmDatabases is a SQLite file, and a database of its own on the
// Postgres AGENTRQ_TEST_POSTGRES_DSN names, when it is set.
func tmDatabases(t *testing.T) map[string]*gorm.DB {
	t.Helper()
	open := func(d gorm.Dialector) *gorm.DB {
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
	dbs := map[string]*gorm.DB{"sqlite": open(sqlite.Open("file:" + filepath.Join(t.TempDir(), "a.db") + "?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)"))}
	if dsn := os.Getenv("AGENTRQ_TEST_POSTGRES_DSN"); dsn != "" {
		admin := open(postgres.Open(dsn))
		name := fmt.Sprintf("team_mode_%d", time.Now().UnixNano())
		if err := admin.Exec("CREATE DATABASE " + name).Error; err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { admin.Exec("DROP DATABASE " + name + " WITH (FORCE)") })
		dbs["postgres"] = open(postgres.Open(dsn + " dbname=" + name))
	}
	return dbs
}

// teamModeEnv is the cast: Alice and Bob in team 10, Dave outside it.
//
//   - 100 "backend", Alice's, shared; 101 "backend fork" is its fork.
//   - 102 "secret", Alice's, not shared; 103 "old", shared, then archived.
//   - 200 "Backend ", Bob's, shared: the same team workspace as 100.
//   - 202 "api", Bob's, shared: a team workspace of its own.
//   - 201 "mine", Bob's, not shared: where he clones to.
type teamModeEnv struct {
	crud       crud.Controller
	app        *fiber.App
	db         *gorm.DB
	attachTask string // Alice's task in 100 with a file
	attachment string
	html, svg  string // two more of its files, a browser would run
}

var (
	tmTeamTen  = monoflake.ID(10).String()
	tmWS100    = monoflake.ID(100).String()
	tmWS101    = monoflake.ID(101).String()
	tmWS102    = monoflake.ID(102).String()
	tmWS103    = monoflake.ID(103).String()
	tmWS200    = monoflake.ID(200).String()
	tmWS201    = monoflake.ID(201).String()
	tmWS202    = monoflake.ID(202).String()
	tmTask1010 = monoflake.ID(1010).String() // in 101, the fork
	tmTask1020 = monoflake.ID(1020).String() // in 102, unshared
	tmTask1030 = monoflake.ID(1030).String() // in 103, archived
	tmTask2000 = monoflake.ID(2000).String() // Bob's, in 200
	tmTask2010 = monoflake.ID(2010).String() // Bob's, in 201, unshared
)

func newTeamModeEnv(t *testing.T, db *gorm.DB) *teamModeEnv {
	t.Helper()
	ctx := context.Background()
	if err := db.AutoMigrate(&model.User{}, &model.Workspace{}, &model.Task{}, &model.Message{}, &model.ToolCall{}, &model.TaskPlan{}, &model.TaskAgentSession{},
		&model.Telemetry{}, &model.Memory{}, &model.Skill{}, &model.SkillFile{}, &teammodel.TeamSkillChoice{}, &teammodel.TeamSkill{}, &teammodel.TeamSkillFile{}, &model.WorkspaceSkill{}, &model.PanoDoc{}, &model.PanoDocTask{}, &model.PanoFile{}, &model.PanoComment{},
		&model.Agent{}, &model.AgentModel{}, &model.TaskStateTransition{},
		&teammodel.Team{}, &teammodel.TeamMember{}, &teammodel.TeamInvitation{}, &teammodel.WorkspaceShare{}, &teammodel.TeamWorkspace{}, &teammodel.TeamWorkspaceGitSync{}, &teammodel.PanoDocShare{}, &teammodel.TeamManagementActivity{}, &teammodel.MemoryExclusion{}); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Second)
	archived := now.Add(-time.Hour)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	for _, row := range []any{
		&model.User{ID: 1, Name: "Alice", Email: "alice@example.com", Picture: "a.png"},
		&model.User{ID: 2, Name: "Bob", Email: "bob@example.com"},
		&model.User{ID: 3, Name: "Dave", Email: "dave@example.com"},
		&model.Workspace{ID: 100, UserID: 1, Name: "backend"},
		&model.Workspace{ID: 101, UserID: 1, Name: "backend fork", ForkOfID: 100},
		&model.Workspace{ID: 102, UserID: 1, Name: "secret"},
		&model.Workspace{ID: 103, UserID: 1, Name: "old", ArchivedAt: &archived},
		&model.Workspace{ID: 200, UserID: 2, Name: "Backend "},
		&model.Workspace{ID: 201, UserID: 2, Name: "mine"},
		&model.Workspace{ID: 202, UserID: 2, Name: "api"},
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
		&model.Workspace{ID: 300, UserID: 3, Name: "backend"},
		&teammodel.Team{ID: 30, Name: "other", Version: 1, CreatedAt: now, UpdatedAt: now},
		&teammodel.TeamMember{ID: 31, TeamID: 30, UserID: 3},
		&teammodel.TeamWorkspace{ID: 44, TeamID: 30, Name: "backend", NameKey: "backend"},
		&teammodel.WorkspaceShare{ID: 33, TeamID: 30, WorkspaceID: 300, UserID: 3, TeamWorkspaceID: 44},
		&model.Task{ID: 3000, UserID: 3, WorkspaceID: 300, Title: "dave's", Status: "notstarted", CreatedAt: now, UpdatedAt: now},
		&model.Task{ID: 1010, UserID: 1, WorkspaceID: 101, Title: "in the fork", Status: "ongoing", CreatedAt: now, UpdatedAt: now.Add(-3 * time.Minute)},
		&model.Task{ID: 1020, UserID: 1, WorkspaceID: 102, Title: "secret", Status: "notstarted", CreatedAt: now, UpdatedAt: now},
		&model.Task{ID: 1030, UserID: 1, WorkspaceID: 103, Title: "archived", Status: "notstarted", CreatedAt: now, UpdatedAt: now},
		&model.Task{ID: 2000, UserID: 2, WorkspaceID: 200, Title: "bob's", Status: "completed", CreatedAt: now, UpdatedAt: now.Add(-2 * time.Minute)},
		&model.Task{ID: 2010, UserID: 2, WorkspaceID: 201, Title: "bob's own", Status: "notstarted", CreatedAt: now, UpdatedAt: now},
		&model.Memory{ID: 31, UserID: 1, WorkspaceID: 100, Name: "memory.md", Content: "alice's notes", CreatedAt: now, UpdatedAt: now},
		&model.Memory{ID: 32, UserID: 1, WorkspaceID: 102, Name: "memory.md", Content: "secret notes", CreatedAt: now, UpdatedAt: now},
		&model.Memory{ID: 33, UserID: 2, WorkspaceID: 200, Name: "memory.md", Content: "bob's notes", CreatedAt: now, UpdatedAt: now},
		// Filed under the fork itself, which reads its parent's: its owner never sees it.
		&model.Memory{ID: 34, UserID: 1, WorkspaceID: 101, Name: "stale.md", Content: "stale", CreatedAt: now, UpdatedAt: now},
	} {
		must(db.Create(row).Error)
	}
	at := now.Add(-time.Hour).Unix()
	for _, tl := range []model.Telemetry{
		{UserID: 1, WorkspaceID: 100, OccurredAt: at, Action: model.ActionIDTaskComplete},
		{UserID: 1, WorkspaceID: 101, OccurredAt: at, Action: model.ActionIDTaskComplete},
		{UserID: 2, WorkspaceID: 200, OccurredAt: at, Action: model.ActionIDTaskComplete},
		{UserID: 2, WorkspaceID: 200, OccurredAt: at, Action: model.ActionIDMessageCreate},
		{UserID: 1, WorkspaceID: 102, OccurredAt: at, Action: model.ActionIDTaskComplete},
		{UserID: 1, WorkspaceID: 103, OccurredAt: at, Action: model.ActionIDTaskComplete},
		{UserID: 2, WorkspaceID: 201, OccurredAt: at, Action: model.ActionIDTaskComplete},
	} {
		must(db.Create(&tl).Error)
	}

	repo := base.New(tmConn{db})
	ids := &tmIDs{}
	dir := t.TempDir()
	atts, err := storage.NewNestedPublic(filepath.Join(dir, "artifacts"), "u")
	must(err)
	skillFiles, err := storage.NewNestedPublic(filepath.Join(dir, "skills"), "u")
	must(err)
	panoFiles, err := storage.NewNestedPublic(filepath.Join(dir, "pano"), "u")
	must(err)
	crudCtrl := crud.New(crud.Params{IDGen: ids, Repository: repo, Storage: atts, SkillStorage: skillFiles, PanoStorage: panoFiles})
	keeper := teamskill.New(teamskill.Params{
		Store: teamStore(tmConn{db}), NextID: ids.NextID, Rules: crud.AddOnSkillRules(), Files: crud.AddOnSkillFiles(skillFiles),
		Accounts: crud.AddOnAccountSkills(func() crud.AddOnAccountSkiller { return crudCtrl }, ids.NextID),
		Owner:    crudCtrl.SkillOwner, OwnOn: crudCtrl.OwnSkillsOn,
	})
	teams := teamctrl.New(teamctrl.Params{Repository: teamStore(tmConn{db}), Accounts: addonread.New(nil, repo, nil), IDGen: ids, Skills: keeper, BaseURL: "https://rq", MaxInvitesPerDay: 5})
	tv := teamview.New(teamview.Params{Teams: teams, Tasks: tmHostTasks{crudCtrl}, Reads: addonread.New(func() addonread.Owner { return crudCtrl }, repo, nil), Repository: teamStore(tmConn{db})})

	// Alice's task with a file, a message and a plan.
	rs, err := crudCtrl.CreateTask(ctx, entity.CreateTaskRequest{UserID: tmAlice, Task: entity.Task{
		WorkspaceID: 100, Title: "ship it", Body: "the body", Status: "notstarted", Assignee: "human", CreatedBy: "human",
		Attachments: []entity.Attachment{
			{Filename: "notes.txt", MimeType: "text/plain", Data: base64.StdEncoding.EncodeToString([]byte("file bytes"))},
			{Filename: "page.html", MimeType: "text/html", Data: base64.StdEncoding.EncodeToString([]byte("<script>alert(document.cookie)</script>"))},
			{Filename: "pic.svg", MimeType: "image/svg+xml", Data: base64.StdEncoding.EncodeToString([]byte(`<svg onload="alert(1)"/>`))},
		},
	}})
	must(err)
	m := &teamModeEnv{crud: crudCtrl, db: db, attachTask: monoflake.ID(rs.Task.ID).String(), attachment: rs.Task.Attachments[0].ID,
		html: rs.Task.Attachments[1].ID, svg: rs.Task.Attachments[2].ID}
	must(db.Create(&model.Message{ID: 41, TaskID: rs.Task.ID, UserID: 1, Sender: "agent", Text: "on it", CreatedAt: now,
		Attachments: []byte(`[{"id":"m1","filename":"log.txt","mimeType":"text/plain","url":"/storage/artifacts/w-1/x/m1"}]`)}).Error)
	must(db.Create(&model.TaskPlan{ID: rs.Task.ID, Content: "1. ship", Version: 1, CreatedAt: now, UpdatedAt: now}).Error)
	// A doc of Alice's Pano about the task, which her teammates never see.
	must(db.Create(&model.PanoDoc{ID: 51, UserID: 1, Title: "private", TTLDays: 30, CreatedAt: now, UpdatedAt: now, ExpiresAt: now.Add(24 * time.Hour)}).Error)
	must(db.Create(&model.PanoDocTask{ID: 52, UserID: 1, DocID: 51, TaskID: rs.Task.ID, WorkspaceID: 100, CreatedAt: now}).Error)

	// The server's own routes, the owner's among them, and the team routes
	// after them as an add-on's, signed in as X-Test-User names.
	tokens := auth.NewTokenService(auth.TokenConfig{APISecret: "test-secret", MCPSecret: "test-secret"})
	app := fiber.New()
	app.Use(func(c fiber.Ctx) error {
		if user := c.Get("X-Test-User"); user != "" {
			session, err := tokens.CreateToken(user, "", "", "")
			if err != nil {
				return err
			}
			c.Request().Header.SetCookie("at", session)
		}
		return c.Next()
	})
	_, err = handlerapi.New(handlerapi.Params{
		Crud: crudCtrl, TokenSvc: tokens, Router: app.Group("/api/v1"),
		AddOnRoutes: []func(fiber.Router){teamapi.Routes(tmHost(teamapi.Params{Teams: teams, View: tv}))},
	})
	must(err)
	m.app = app
	return m
}

// get is a GET as user, decoded.
func (m *teamModeEnv) get(t *testing.T, user, path string) (int, map[string]any) {
	t.Helper()
	return tmCall(t, m.app, user, http.MethodGet, path, "")
}

// tmIDsOf is the ids of the objects under key in body, by field.
func tmIDsOf(body map[string]any, key, field string) []string {
	items, _ := body[key].([]any)
	out := []string{}
	for _, it := range items {
		o, _ := it.(map[string]any)
		s, _ := o[field].(string)
		out = append(out, s)
	}
	return out
}

func tmSameList(got []string, want ...string) bool {
	return strings.Join(got, ",") == strings.Join(want, ",")
}

func TestTeamModeOnTheServersReads(t *testing.T) {
	for name, db := range tmDatabases(t) {
		t.Run(name, func(t *testing.T) {
			m := newTeamModeEnv(t, db)
			t.Run("tasks", m.tasks)
			t.Run("task", m.task)
			t.Run("attachment", m.attachmentRoute)
			t.Run("analytics", m.analytics)
			t.Run("clone", m.clone)
			t.Run("teammate memory read", m.teammateMemoryRead)
			t.Run("pano", m.pano)
		})
	}
}

func (m *teamModeEnv) tasks(t *testing.T) {
	base := "/teams/" + tmTeamTen + "/tasks"
	status, body := m.get(t, tmBob, base)
	tmExpectStatus(t, "Bob listing the team's tasks", status, http.StatusOK, body)
	if got := tmIDsOf(body, "tasks", "id"); !tmSameList(got, m.attachTask, tmTask2000, tmTask1010) {
		t.Errorf("Bob lists %v, newest activity first, with nothing from 102, 103 or 201", got)
	}
	if ts, _ := body["tasks"].([]any); len(ts) > 0 {
		first, _ := ts[0].(map[string]any)
		owner, _ := first["owner"].(map[string]any)
		if owner["name"] != "Alice" || first["sharedName"] != "backend" || first["group"] != nil || first["title"] != "ship it" {
			t.Errorf("the first task reads %v", first)
		}
		if got, want := tmFileLinks(first), m.teamLinks(); got != want {
			t.Errorf("the listed task links its files to %q, want the team's route %q", got, want)
		}
	}
	for q, want := range map[string][]string{
		"?status=completed":                 {tmTask2000},
		"?status=ongoing,notstarted":        {m.attachTask, tmTask1010},
		"?member=" + tmBob:                  {tmTask2000},
		"?workspace=%20BACKEND":             {m.attachTask, tmTask2000, tmTask1010},
		"?workspace=api":                    {},
		"?workspace=frontend":               {},
		"?group=frontend":                   {m.attachTask, tmTask2000, tmTask1010},
		"?limit=1&offset=1":                 {tmTask2000},
		"?limit=0&offset=-4":                {m.attachTask, tmTask2000, tmTask1010},
		"?member=" + tmDave:                 {},
		"?member=" + tmAlice + "&limit=100": {m.attachTask, tmTask1010},
	} {
		status, body := m.get(t, tmBob, base+q)
		if got := tmIDsOf(body, "tasks", "id"); status != http.StatusOK || !tmSameList(got, want...) {
			t.Errorf("%s answered %d %v, want %v", q, status, got, want)
		}
	}
	status, body = m.get(t, tmBob, base+"?member=!")
	tmExpectStatus(t, "a member id that is not one", status, http.StatusBadRequest, body)
	status, body = m.get(t, tmDave, base)
	tmExpectStatus(t, "Dave, outside, listing tasks", status, http.StatusNotFound, body)
}

func (m *teamModeEnv) task(t *testing.T) {
	path := "/teams/" + tmTeamTen + "/tasks/"
	status, body := m.get(t, tmBob, path+m.attachTask)
	tmExpectStatus(t, "Bob reading Alice's task", status, http.StatusOK, body)
	plan, _ := body["plan"].(map[string]any)
	owner, _ := body["owner"].(map[string]any)
	ws, _ := body["workspace"].(map[string]any)
	task, _ := body["task"].(map[string]any)
	if task["title"] != "ship it" || plan["content"] != "1. ship" || owner["name"] != "Alice" || ws["id"] != tmWS100 || ws["sharedName"] != "backend" {
		t.Errorf("Alice's task reads %v", body)
	}
	if msgs, _ := task["messages"].([]any); len(msgs) != 1 {
		t.Errorf("the task's messages are %v", task["messages"])
	}
	want := m.teamLinks()
	if got := tmFileLinks(task); got != want {
		t.Errorf("the task links its files to %q, want the team's route %q", got, want)
	}
	// The link is one the reader can follow.
	link := strings.Fields(want)[0]
	if status, _, b := m.raw(t, tmBob, strings.TrimPrefix(link, "/api/v1")); status != http.StatusOK || b != "file bytes" {
		t.Errorf("following %s answered %d %q", link, status, b)
	}
	if docs, ok := body["panoDocs"].([]any); ok && len(docs) > 0 {
		t.Errorf("a teammate sees the owner's Pano docs %v", docs)
	}

	status, body = m.get(t, tmAlice, path+tmTask1010)
	if status != http.StatusOK || body["plan"] != nil {
		t.Errorf("a task in the fork, which follows its parent's share, answered %d %v with no plan", status, body)
	}
	status, body = m.get(t, tmAlice, path+tmTask2000)
	tmExpectStatus(t, "Alice reading Bob's shared task", status, http.StatusOK, body)
	for what, id := range map[string]string{
		"a task in an unshared workspace":       tmTask1020,
		"a task in an archived workspace":       tmTask1030,
		"Bob's task in his unshared workspace":  tmTask2010,
		"a task that does not exist":            monoflake.ID(999).String(),
		"a task the team cannot see, by its id": monoflake.ID(5).String(),
		"a task shared with another team":       monoflake.ID(3000).String(),
	} {
		status, body := m.get(t, tmAlice, path+id)
		tmExpectStatus(t, what, status, http.StatusNotFound, body)
	}
	status, body = m.get(t, tmDave, path+m.attachTask)
	tmExpectStatus(t, "Dave, outside, reading a task", status, http.StatusNotFound, body)
	status, body = m.get(t, tmBob, path+"!")
	tmExpectStatus(t, "a task id that is not one", status, http.StatusBadRequest, body)
}

// teamLinks is team 10's links to the files of Alice's task, its own then
// its message's.
func (m *teamModeEnv) teamLinks() string {
	base := "/api/v1/teams/" + tmTeamTen + "/tasks/" + m.attachTask + "/attachments/"
	return base + m.attachment + " " + base + m.html + " " + base + m.svg + " " + base + "m1"
}

// tmFileLinks is the url of every file of task, its own then its messages'.
func tmFileLinks(task map[string]any) string {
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
func (m *teamModeEnv) raw(t *testing.T, user, path string) (int, http.Header, string) {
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

func (m *teamModeEnv) attachmentRoute(t *testing.T) {
	path := "/teams/" + tmTeamTen + "/tasks/" + m.attachTask + "/attachments/" + m.attachment
	status, hdr, body := m.raw(t, tmBob, path)
	if status != http.StatusOK || body != "file bytes" || hdr.Get("Content-Type") != "text/plain" || !strings.Contains(hdr.Get("Content-Disposition"), "notes.txt") {
		t.Errorf("Bob reading Alice's file answered %d %v %q", status, hdr, body)
	}
	// A file a browser would run is served as one it cannot, on the team's
	// route and the owner's alike, and a plain one is sandboxed too.
	for _, f := range []struct{ user, path, disposition string }{
		{tmBob, path, "inline"},
		{tmBob, "/teams/" + tmTeamTen + "/tasks/" + m.attachTask + "/attachments/" + m.html, "attachment"},
		{tmBob, "/teams/" + tmTeamTen + "/tasks/" + m.attachTask + "/attachments/" + m.svg, "attachment"},
		{tmAlice, "/workspaces/" + tmWS100 + "/tasks/" + m.attachTask + "/attachments/" + m.attachment, "inline"},
		{tmAlice, "/workspaces/" + tmWS100 + "/tasks/" + m.attachTask + "/attachments/" + m.html, "attachment"},
		{tmAlice, "/workspaces/" + tmWS100 + "/tasks/" + m.attachTask + "/attachments/" + m.svg, "attachment"},
	} {
		status, hdr, _ := m.raw(t, f.user, f.path)
		ct := map[string]string{"inline": "text/plain", "attachment": "application/octet-stream"}[f.disposition]
		if status != http.StatusOK || hdr.Get("Content-Type") != ct || hdr.Get("X-Content-Type-Options") != "nosniff" ||
			!strings.HasSuffix(hdr.Get("Content-Security-Policy"), "; sandbox") || !strings.HasPrefix(hdr.Get("Content-Disposition"), f.disposition+"; filename=") {
			t.Errorf("%s answered %d %v, want %s as %s, nosniff, sandboxed", f.path, status, hdr, f.disposition, ct)
		}
	}
	status, _, _ = m.raw(t, tmDave, path)
	if status != http.StatusNotFound {
		t.Errorf("Dave, outside, reading the file answered %d", status)
	}
	status, _, _ = m.raw(t, tmBob, "/teams/"+tmTeamTen+"/tasks/"+tmTask1020+"/attachments/"+m.attachment)
	if status != http.StatusNotFound {
		t.Errorf("the file by way of an unshared task answered %d", status)
	}
	status, _, _ = m.raw(t, tmBob, "/teams/"+tmTeamTen+"/tasks/"+m.attachTask+"/attachments/nope")
	if status != http.StatusNotFound {
		t.Errorf("a file that is not there answered %d", status)
	}
	status, _, _ = m.raw(t, tmBob, "/teams/!/tasks/"+m.attachTask+"/attachments/"+m.attachment)
	if status != http.StatusBadRequest {
		t.Errorf("a team id that is not one answered %d", status)
	}
}

// A team's analytics sum what its members read: the shared workspaces and
// a shared one's fork, never an unshared, archived or outside workspace.
func (m *teamModeEnv) analytics(t *testing.T) {
	path := "/teams/" + tmTeamTen + "/analytics"
	summary := func(body map[string]any) map[string]any { s, _ := body["summary"].(map[string]any); return s }
	status, body := m.get(t, tmBob, path+"?range=7d")
	tmExpectStatus(t, "Bob reading the team's analytics", status, http.StatusOK, body)
	if s := summary(body); s["tasksCompleted"] != float64(3) || s["messages"] != float64(1) {
		t.Errorf("the summary is %v: want 3 completions (100, its fork and 200) and 1 message, nothing from 102, 103 or 201", s)
	}
	if _, ok := body["heatmap"].(map[string]any); !ok {
		t.Errorf("no heatmap in %v", body)
	}
	status, body = m.get(t, tmBob, path+"?workspace=api")
	if s := summary(body); status != http.StatusOK || s["tasksCompleted"] != float64(0) {
		t.Errorf("a team workspace with nothing done answered %d %v", status, body)
	}
	from := time.Now().Add(-2 * time.Hour).Unix()
	status, body = m.get(t, tmAlice, fmt.Sprintf("%s?range=custom&from=%d&to=%d&workspace=%%20BACKEND", path, from, time.Now().Unix()))
	if s := summary(body); status != http.StatusOK || s["tasksCompleted"] != float64(3) {
		t.Errorf("one team workspace over a custom window answered %d %v", status, body)
	}
	status, body = m.get(t, tmDave, path)
	tmExpectStatus(t, "Dave, outside, reading analytics", status, http.StatusNotFound, body)
}

func (m *teamModeEnv) clone(t *testing.T) {
	path := "/teams/" + tmTeamTen + "/tasks/" + m.attachTask + "/clone"
	status, body := tmCall(t, m.app, tmBob, http.MethodPost, path, `{"workspaceId":"`+tmWS201+`","assignee":"agent","status":"ongoing"}`)
	tmExpectStatus(t, "Bob cloning Alice's task into his workspace, for his agent", status, http.StatusCreated, body)
	created, _ := body["task"].(map[string]any)
	id, _ := created["id"].(string)
	var clone model.Task
	if err := m.db.First(&clone, monoflake.IDFromBase62(id).Int64()).Error; err != nil {
		t.Fatalf("the clone %v: %v", body, err)
	}
	note := "the body\n\n---\nCloned from [core / Alice / backend](/teams/" + tmTeamTen + "/workspaces/" + tmWS100 + "/tasks/" + m.attachTask + ")"
	if clone.WorkspaceID != 201 || clone.UserID != 2 || clone.Status != "notstarted" || clone.Title != "ship it" || clone.Body != note || clone.Assignee != "agent" {
		t.Errorf("the clone is %+v: want it not started, whatever status was sent", clone)
	}
	if got := string(clone.Attachments); !strings.Contains(got, "notes.txt") || !strings.Contains(got, "page.html") ||
		strings.Contains(got, "text/html") || strings.Contains(got, "image/svg") {
		t.Errorf("the clone's files are %s: want all three, none typed as one a browser runs", got)
	}

	status, body = tmCall(t, m.app, tmBob, http.MethodPost, "/teams/"+tmTeamTen+"/tasks/"+tmTask2000+"/clone", `{"workspaceId":"`+tmWS201+`"}`)
	if created, _ := body["task"].(map[string]any); status != http.StatusCreated || created["status"] != "notstarted" || created["assignee"] != "human" {
		t.Errorf("a clone with no assignee answered %d %v, want it a human's, not started", status, body)
	}
	status, body = tmCall(t, m.app, tmBob, http.MethodPost, path, `{"workspaceId":"`+tmWS100+`"}`)
	tmExpectStatus(t, "Bob cloning into Alice's workspace", status, http.StatusNotFound, body)
	status, body = tmCall(t, m.app, tmBob, http.MethodPost, path, `{"workspaceId":"`+tmWS201+`","assignee":"robot"}`)
	if status != http.StatusUnprocessableEntity || tmErrorMessage(body) != `a clone is for a human or an agent, not "robot"` {
		t.Errorf("a clone for a robot answered %d %v", status, body)
	}
	status, body = tmCall(t, m.app, tmBob, http.MethodPost, "/teams/"+tmTeamTen+"/tasks/"+tmTask1020+"/clone", `{"workspaceId":"`+tmWS201+`"}`)
	tmExpectStatus(t, "cloning an unshared task", status, http.StatusNotFound, body)
	status, body = tmCall(t, m.app, tmDave, http.MethodPost, path, `{"workspaceId":"`+tmWS201+`"}`)
	tmExpectStatus(t, "Dave, outside, cloning", status, http.StatusNotFound, body)
	status, body = tmCall(t, m.app, tmBob, http.MethodPost, path, `{"workspaceId":"!"}`)
	tmExpectStatus(t, "a workspace id that is not one", status, http.StatusBadRequest, body)
	status, body = tmCall(t, m.app, tmBob, http.MethodPost, path, `{`)
	tmExpectStatus(t, "a body that is not JSON", status, http.StatusBadRequest, body)
}

// A member reads a teammate's memories, read-only, from their own shared
// workspace, whether or not its agent's index includes that teammate.
func (m *teamModeEnv) teammateMemoryRead(t *testing.T) {
	path := func(ws, of string) string { return "/workspaces/" + ws + "/teammate-memories/" + of + "/memories" }
	if status, body := tmCall(t, m.app, tmAlice, http.MethodPut, "/workspaces/"+tmWS100+"/teammate-memories/"+tmBob, `{"included":false}`); status != http.StatusOK {
		t.Fatalf("alice leaves bob out: %d %v", status, body)
	}
	status, body := m.get(t, tmAlice, path(tmWS100, tmWS200))
	if status != http.StatusOK || !tmSameList(tmIDsOf(body, "memories", "name"), "memory.md") {
		t.Fatalf("bob's memories, as alice reads them: %d %v", status, body)
	}
	status, body = m.get(t, tmAlice, path(tmWS100, tmWS200)+"/memory.md")
	if status != http.StatusOK || body["memory"].(map[string]any)["content"] != "bob's notes" {
		t.Fatalf("bob's memory.md, as alice reads it: %d %v", status, body)
	}
	if status, body = m.get(t, tmBob, path(tmWS200, tmWS100)+"/memory.md"); status != http.StatusOK || body["memory"].(map[string]any)["content"] != "alice's notes" {
		t.Errorf("alice's memory.md, as bob reads it: %d %v", status, body)
	}
	for _, tc := range []struct{ user, ws, of string }{
		{tmAlice, tmWS100, tmWS100},                    // her own
		{tmAlice, tmWS100, tmWS102},                    // not shared
		{tmBob, tmWS100, tmWS200},                      // someone else's workspace
		{tmBob, tmWS202, tmWS100},                      // another team workspace
		{tmAlice, tmWS100, monoflake.ID(999).String()}, // no workspace
	} {
		if status, _ = m.get(t, tc.user, path(tc.ws, tc.of)); status != http.StatusNotFound {
			t.Errorf("%s lists %s from %s: %d, want 404", tc.user, tc.of, tc.ws, status)
		}
		if status, _ = m.get(t, tc.user, path(tc.ws, tc.of)+"/memory.md"); status != http.StatusNotFound {
			t.Errorf("%s reads %s from %s: %d, want 404", tc.user, tc.of, tc.ws, status)
		}
	}
	if status, _ = m.get(t, tmAlice, path(tmWS100, tmWS200)+"/missing.md"); status != http.StatusNotFound {
		t.Errorf("a memory bob never wrote: %d, want 404", status)
	}
	// httptest.NewRequest refuses a malformed escape, so the raw path is set by hand.
	raw := "/api/v1" + path(tmWS100, tmWS200) + "/%zz"
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.URL.Opaque = raw // Fiber's Test writes an opaque URL as it stands
	req.Header.Set("X-Test-User", tmAlice)
	if res, err := m.app.Test(req, fiber.TestConfig{Timeout: 0, FailOnTimeout: false}); err != nil || res.StatusCode != http.StatusBadRequest {
		t.Errorf("a name that is not one: %v %v, want 400", res, err)
	}
	if status, _ = m.get(t, tmAlice, path(tmWS100, "!")); status != http.StatusBadRequest {
		t.Errorf("a bad workspace id: %d, want 400", status)
	}
	if status, body = tmCall(t, m.app, tmAlice, http.MethodPut, "/workspaces/"+tmWS100+"/teammate-memories/"+tmBob, `{"included":true}`); status != http.StatusOK {
		t.Errorf("alice takes bob back: %d %v", status, body)
	}
}

// tmHostTasks creates a clone's task as the add-on host's PostTask does.
type tmHostTasks struct{ crud crud.Controller }

func (h tmHostTasks) PostTask(ctx context.Context, t addon.NewTask) (addon.PostedTask, error) {
	rs, err := h.crud.CreateTaskStoring(ctx, modelmapper.FromAddOnNewTaskToCreateTaskRequest(ctx, t), nil)
	if err != nil {
		return addon.PostedTask{}, addonread.Error(err)
	}
	return addon.PostedTask{ID: rs.Task.ID, Body: mapper.FromCreateTaskResponseEntityToHTTPResponse(rs)}, nil
}

// must is a GET as user that must answer 200, decoded.
func (m *teamModeEnv) must(t *testing.T, user, path string) map[string]any {
	t.Helper()
	status, body := m.get(t, user, path)
	if status != http.StatusOK {
		t.Fatalf("%s answered %d %v", path, status, body)
	}
	return body
}

// teamVersion is team 10's version now, as Alice reads it.
func (m *teamModeEnv) teamVersion(t *testing.T) int {
	t.Helper()
	_, body := m.get(t, tmAlice, "/teams/"+tmTeamTen)
	v, _ := body["version"].(float64)
	return int(v)
}

// pano: Alice shares one doc of her Pano with team 10; Bob reads it, and
// its files on the team's route, until she unshares it; nobody else ever
// does, and her other docs stay hers.
func (m *teamModeEnv) pano(t *testing.T) {
	ctx := context.Background()
	b64 := func(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }
	saved, err := m.crud.SavePanoDoc(ctx, entity.SavePanoDocRequest{UserID: tmAlice, Title: "Plan", Markdown: "# Plan\n\n![chart](chart.png)",
		Files: []entity.PanoUpload{{Filename: "chart.png", MimeType: "image/png", Data: b64("png bytes")}}})
	if err != nil {
		t.Fatal(err)
	}
	doc := monoflake.ID(saved.Doc.ID).String()
	if _, err := m.crud.AttachPanoFiles(ctx, entity.AttachPanoFilesRequest{UserID: tmAlice, ID: saved.Doc.ID,
		Files: []entity.PanoUpload{{Filename: "page.html", MimeType: "text/html", Data: b64("<script>alert(1)</script>")}}}); err != nil {
		t.Fatal(err)
	}
	// A comment of hers, which her teammates never read.
	if _, err := m.crud.AddPanoComment(ctx, entity.AddPanoCommentRequest{UserID: tmAlice, ID: saved.Doc.ID, Body: "alice's private note"}); err != nil {
		t.Fatal(err)
	}
	private, err := m.crud.SavePanoDoc(ctx, entity.SavePanoDocRequest{UserID: tmAlice, Title: "Mine", Markdown: "![secret](secret.png)",
		Files: []entity.PanoUpload{{Filename: "secret.png", MimeType: "image/png", Data: b64("secret bytes")}}})
	if err != nil {
		t.Fatal(err)
	}
	mine := monoflake.ID(private.Doc.ID).String()
	secretFile := monoflake.ID(private.Doc.Files[0].ID).String()
	// Dave's own doc, shared with his own team: no business of team 10.
	daves, err := m.crud.SavePanoDoc(ctx, entity.SavePanoDocRequest{UserID: tmDave, Title: "Dave's", Markdown: "dave"})
	if err != nil {
		t.Fatal(err)
	}
	daveDoc := monoflake.ID(daves.Doc.ID).String()
	teamThirty := monoflake.ID(30).String()
	_, body := m.get(t, tmDave, "/teams/"+teamThirty)
	status, body := tmCall(t, m.app, tmDave, http.MethodPut, "/pano/"+daveDoc+"/shares/"+teamThirty, fmt.Sprintf(`{"version":%d}`, int(body["version"].(float64))))
	tmExpectStatus(t, "Dave sharing his doc with his own team", status, http.StatusOK, body)

	status, body = m.get(t, tmBob, "/teams/"+tmTeamTen+"/pano")
	if status != http.StatusOK || len(tmIDsOf(body, "docs", "id")) != 0 {
		t.Errorf("before any share, Bob's team Pano answered %d %v", status, body)
	}
	status, body = m.get(t, tmAlice, "/pano/"+doc+"/shares")
	if shares := tmIDsOf(body, "shares", "teamId"); status != http.StatusOK || len(shares) != 0 {
		t.Errorf("Plan's shares before sharing: %d %v", status, body)
	}

	v := m.teamVersion(t)
	status, body = tmCall(t, m.app, tmAlice, http.MethodPut, "/pano/"+doc+"/shares/"+tmTeamTen, fmt.Sprintf(`{"version":%d}`, v))
	if status != http.StatusOK || body["teamName"] != "core" || body["docId"] != doc || body["version"] != float64(v+1) {
		t.Errorf("Alice sharing Plan answered %d %v", status, body)
	}
	status, body = tmCall(t, m.app, tmBob, http.MethodPut, "/pano/"+doc+"/shares/"+tmTeamTen, fmt.Sprintf(`{"version":%d}`, v+1))
	tmExpectStatus(t, "Bob sharing Alice's doc", status, http.StatusNotFound, body)
	status, body = tmCall(t, m.app, tmAlice, http.MethodPut, "/pano/"+doc+"/shares/"+tmTeamTen, `{"version":0}`)
	tmExpectStatus(t, "sharing with no version", status, http.StatusBadRequest, body)
	status, body = m.get(t, tmAlice, "/pano/"+doc+"/shares")
	if shares := tmIDsOf(body, "shares", "teamName"); status != http.StatusOK || !tmSameList(shares, "core") {
		t.Errorf("Plan's shares: %d %v", status, body)
	}
	status, body = m.get(t, tmBob, "/pano/"+doc+"/shares")
	tmExpectStatus(t, "Bob listing the shares of Alice's doc", status, http.StatusNotFound, body)

	status, body = m.get(t, tmBob, "/teams/"+tmTeamTen+"/pano")
	docs, _ := body["docs"].([]any)
	if status != http.StatusOK || len(docs) != 1 {
		t.Fatalf("Bob's team Pano answered %d %v", status, body)
	}
	if d := docs[0].(map[string]any); d["id"] != doc || d["title"] != "Plan" || d["ownerName"] != "Alice" || d["ownerId"] != tmAlice || d["markdown"] != nil {
		t.Errorf("the shared doc is listed as %v", d)
	}
	status, body = m.get(t, tmDave, "/teams/"+tmTeamTen+"/pano")
	tmExpectStatus(t, "Dave, outside, listing the team's Pano", status, http.StatusNotFound, body)

	status, body = m.get(t, tmBob, "/teams/"+tmTeamTen+"/pano/"+doc)
	d, _ := body["doc"].(map[string]any)
	if status != http.StatusOK || d["markdown"] != "# Plan\n\n![chart](chart.png)" || d["ownerId"] != tmAlice || d["ownerName"] != "Alice" || d["ownerPicture"] != "a.png" || d["tasks"] != nil || d["comments"] != nil {
		t.Fatalf("Bob reading Plan answered %d %v", status, body)
	}
	files, _ := d["files"].([]any)
	atts, _ := d["attachments"].([]any)
	if len(files) != 1 || len(atts) != 1 {
		t.Fatalf("Plan's files are %v and %v", files, atts)
	}
	png, _ := files[0].(map[string]any)["url"].(string)
	html, _ := atts[0].(map[string]any)["url"].(string)
	for _, u := range []string{png, html} {
		if !strings.HasPrefix(u, "/api/v1/teams/"+tmTeamTen+"/pano/"+doc+"/files/") {
			t.Errorf("a file is linked by %q, not the team's route", u)
		}
	}
	status, hdr, raw := m.raw(t, tmBob, strings.TrimPrefix(png, "/api/v1"))
	if status != http.StatusOK || raw != "png bytes" || hdr.Get("Content-Type") != "image/png" || !strings.HasPrefix(hdr.Get("Content-Disposition"), "inline") {
		t.Errorf("Bob reading the chart answered %d %v %q", status, hdr, raw)
	}
	status, hdr, _ = m.raw(t, tmBob, strings.TrimPrefix(html, "/api/v1"))
	if status != http.StatusOK || hdr.Get("Content-Type") != "application/octet-stream" || !strings.HasSuffix(hdr.Get("Content-Security-Policy"), "; sandbox") {
		t.Errorf("an HTML file answered %d %v, want it served as one a browser cannot run", status, hdr)
	}

	for _, r := range []struct {
		what, user, path string
		want             int
	}{
		{"Dave, outside, reading Plan", tmDave, "/teams/" + tmTeamTen + "/pano/" + doc, http.StatusNotFound},
		{"Dave, outside, reading its chart", tmDave, strings.TrimPrefix(png, "/api/v1"), http.StatusNotFound},
		{"Bob reading Alice's unshared doc", tmBob, "/teams/" + tmTeamTen + "/pano/" + mine, http.StatusNotFound},
		{"Bob reading a file by way of the unshared doc", tmBob, "/teams/" + tmTeamTen + "/pano/" + mine + "/files/" + strings.TrimPrefix(png, "/api/v1/teams/"+tmTeamTen+"/pano/"+doc+"/files/"), http.StatusNotFound},
		{"a file of Plan that is not there", tmBob, "/teams/" + tmTeamTen + "/pano/" + doc + "/files/" + monoflake.ID(424242).String(), http.StatusNotFound},
		{"Bob reading an unshared doc's file by way of Plan", tmBob, "/teams/" + tmTeamTen + "/pano/" + doc + "/files/" + secretFile, http.StatusNotFound},
		{"Bob reading Dave's doc, shared with another team, by way of team 10", tmBob, "/teams/" + tmTeamTen + "/pano/" + daveDoc, http.StatusNotFound},
		{"Bob reading Dave's doc by way of Dave's team", tmBob, "/teams/" + teamThirty + "/pano/" + daveDoc, http.StatusNotFound},
		{"Bob listing Dave's team's Pano", tmBob, "/teams/" + teamThirty + "/pano", http.StatusNotFound},
		{"Dave reading Plan by way of his own team", tmDave, "/teams/" + teamThirty + "/pano/" + doc, http.StatusNotFound},
		{"Alice reading Plan by way of Dave's team", tmAlice, "/teams/" + teamThirty + "/pano/" + doc, http.StatusNotFound},
		{"Alice changing Dave's doc's shares", tmAlice, "/pano/" + daveDoc + "/shares", http.StatusNotFound},
		{"a doc id that is not one", tmBob, "/teams/" + tmTeamTen + "/pano/!", http.StatusBadRequest},
		{"a file id that is not one", tmBob, "/teams/" + tmTeamTen + "/pano/" + doc + "/files/!", http.StatusBadRequest},
	} {
		if status, _, _ := m.raw(t, r.user, r.path); status != r.want {
			t.Errorf("%s answered %d, want %d", r.what, status, r.want)
		}
	}

	if docs := tmIDsOf(m.must(t, tmBob, "/teams/"+tmTeamTen+"/pano"), "docs", "id"); !tmSameList(docs, doc) {
		t.Errorf("Bob's team Pano lists %v, want only Plan: never Dave's, shared with another team", docs)
	}
	if docs := tmIDsOf(m.must(t, tmDave, "/teams/"+teamThirty+"/pano"), "docs", "id"); !tmSameList(docs, daveDoc) {
		t.Errorf("Dave's team Pano lists %v, want only his own doc", docs)
	}

	v = m.teamVersion(t)
	status, body = tmCall(t, m.app, tmAlice, http.MethodDelete, "/pano/"+doc+"/shares/"+tmTeamTen, "")
	tmExpectStatus(t, "unsharing with no version", status, http.StatusBadRequest, body)
	status, body = tmCall(t, m.app, tmAlice, http.MethodDelete, fmt.Sprintf("/pano/%s/shares/%s?version=%d", doc, tmTeamTen, v), "")
	if status != http.StatusOK || body["version"] != float64(v+1) {
		t.Errorf("Alice unsharing Plan answered %d %v", status, body)
	}
	if status, _, _ := m.raw(t, tmBob, "/teams/"+tmTeamTen+"/pano/"+doc); status != http.StatusNotFound {
		t.Errorf("Bob reading Plan after the unshare answered %d", status)
	}
	if status, _, _ := m.raw(t, tmBob, strings.TrimPrefix(png, "/api/v1")); status != http.StatusNotFound {
		t.Errorf("Bob reading the chart after the unshare answered %d", status)
	}
	_, body = m.get(t, tmAlice, "/teams/"+tmTeamTen+"/activities")
	acts := tmIDsOf(body, "activities", "action")
	if len(acts) < 2 || acts[0] != "pano.unshared" || acts[1] != "pano.shared" {
		t.Errorf("the team's activity is %v, want the share and the unshare", acts)
	}
}
