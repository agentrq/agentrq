// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: LicenseRef-AgentRQ-Commercial

package projectapi

import (
	"fmt"
	"net/http"
	"path/filepath"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"github.com/gofiber/fiber/v3"
	"github.com/mustafaturan/monoflake"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/agentrq/agentrq/backend/commercial/internal/projectmodel"
	projectctrl "github.com/agentrq/agentrq/backend/commercial/internal/project"
	teamctrl "github.com/agentrq/agentrq/backend/internal/controller/team"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
)

// projectServer is the team and project routes over the real controllers
// and a SQLite database. Alice (1) and Bob (2) are in team 10, keyless at
// version 1; Dave (3) is not. Alice's workspace 100 is shared with it, and
// her doc 7 is not. Off (enabled false), projects are turned off.
func projectServer(t *testing.T, enabled bool) *fiber.App {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file:"+filepath.Join(t.TempDir(), "p.db")+"?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)"),
		&gorm.Config{TranslateError: true, Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if sqlDB, err := db.DB(); err == nil {
			_ = sqlDB.Close()
		}
	})
	if err := db.AutoMigrate(&model.User{}, &model.Workspace{}, &model.Team{}, &model.TeamMember{}, &model.WorkspaceShare{}, &model.TeamWorkspace{},
		&model.PanoDoc{}, &model.PanoDocShare{}, &model.TeamManagementActivity{},
		&projectmodel.Project{}, &projectmodel.ProjectMilestone{}, &projectmodel.ProjectLink{}, &projectmodel.ProjectWorkspace{},
		&model.Task{}, &projectmodel.Issue{}, &projectmodel.IssueActivity{}, &projectmodel.IssueLink{}, &projectmodel.TeamIssueCounter{}, &model.EventTrigger{}); err != nil {
		t.Fatal(err)
	}
	for _, row := range []any{
		&model.User{ID: 1, Name: "Alice", Email: "alice@example.com"},
		&model.User{ID: 2, Name: "Bob", Email: "bob@example.com"},
		&model.User{ID: 3, Name: "Dave", Email: "dave@example.com"},
		&model.Team{ID: 10, Name: "core", Version: 1},
		&model.TeamMember{ID: 1, TeamID: 10, UserID: 1},
		&model.TeamMember{ID: 2, TeamID: 10, UserID: 2},
		&model.Workspace{ID: 100, UserID: 1, Name: "backend"},
		&model.TeamWorkspace{ID: 50, TeamID: 10, Name: "Backend", NameKey: "backend"},
		&model.WorkspaceShare{ID: 1, TeamID: 10, WorkspaceID: 100, UserID: 1, TeamWorkspaceID: 50},
		&model.PanoDoc{ID: 7, UserID: 1, Title: "plan", ExpiresAt: time.Now().Add(time.Hour)},
	} {
		if err := db.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	repo := base.New(teamConn{db})
	ids := &teamIDSequence{}
	teams := teamctrl.New(teamctrl.Params{Repository: repo, IDGen: ids, Skills: keepNothing{}, BaseURL: "https://rq", ProjectsEnabled: enabled})
	projects := projectctrl.New(projectctrl.Params{Repository: repo, IDGen: ids, Origin: "https://rq",
		Caps: projectctrl.Caps{Enabled: enabled, MaxProjectsPerTeam: 5, MaxMilestonesPerProject: 1}})
	app := fiber.New()
	app.Use(func(c fiber.Ctx) error {
		c.Locals("user_id", c.Get("X-Test-User"))
		return c.Next()
	})
	h := &handler{router: app.Group("/api/v1"), teams: teams, projects: projects}
	h.registerTeamRoutes()
	h.registerProjectRoutes()
	return app
}

var (
	coreID = monoflake.ID(10).String()
	planID = monoflake.ID(7).String()
)

func TestProjectRoutes(t *testing.T) {
	app := projectServer(t, true)
	teams := "/teams/" + coreID + "/projects"

	status, body := call(t, app, aliceID, http.MethodGet, "/teams/"+coreID, "")
	if status != http.StatusOK || body["issueKey"] != "" || body["projectsEnabled"] != true {
		t.Errorf("the team reads %d %v", status, body)
	}
	status, body = call(t, app, aliceID, http.MethodPost, teams, `{"name":"Launch"}`)
	if status != http.StatusUnprocessableEntity || errorMessage(body) != "set the team's issue key first: 3 capital letters, like ENG" {
		t.Errorf("a project with no key answered %d %v", status, body)
	}
	status, body = call(t, app, aliceID, http.MethodPost, teams, `{"name":"Launch","issueKey":"ENG","teamVersion":1,"leadUserId":"`+bobID+`","targetDate":"2027-02-01","color":"sky"}`)
	expectStatus(t, "creating a project, setting the key", status, http.StatusCreated, body)
	p, _ := body["project"].(map[string]any)
	id, _ := p["id"].(string)
	lead, _ := p["lead"].(map[string]any)
	if body["teamVersion"] != float64(2) || p["status"] != "backlog" || p["color"] != "sky" || p["targetDate"] != "2027-02-01" || lead["name"] != "Bob" ||
		p["version"] != float64(1) || fmt.Sprint(body["milestones"], body["links"], body["workspaces"]) != "[] [] []" {
		t.Errorf("the new project answered %v", body)
	}
	if _, team := call(t, app, aliceID, http.MethodGet, "/teams/"+coreID, ""); team["issueKey"] != "ENG" {
		t.Errorf("the team's key is %v", team["issueKey"])
	}
	for what, b := range map[string]string{"not JSON": `[`, "a lead that is no id": `{"name":"x","leadUserId":"!"}`} {
		status, body = call(t, app, aliceID, http.MethodPost, teams, b)
		expectStatus(t, "creating from "+what, status, http.StatusBadRequest, body)
	}
	status, body = call(t, app, aliceID, http.MethodPost, "/teams/!/projects", `{"name":"x"}`)
	expectStatus(t, "creating in a team that is no id", status, http.StatusBadRequest, body)
	status, body = call(t, app, daveID, http.MethodPost, teams, `{"name":"x"}`)
	expectStatus(t, "Dave creating", status, http.StatusNotFound, body)

	status, body = call(t, app, bobID, http.MethodGet, teams+"?q=LAUN&status=active,completed&limit=5", "")
	if list, _ := body["projects"].([]any); status != http.StatusOK || len(list) != 1 || body["nextCursor"] != "" {
		t.Errorf("searching answered %d %v", status, body)
	}
	if caps, _ := body["caps"].(map[string]any); caps["maxProjects"] != float64(5) || caps["projectCount"] != float64(1) {
		t.Errorf("the search's caps are %v", body["caps"])
	}
	for _, q := range []string{"?status=done", "?limit=0", "?limit=x", "?cursor=!"} {
		status, body = call(t, app, bobID, http.MethodGet, teams+q, "")
		expectStatus(t, "searching with "+q, status, http.StatusBadRequest, body)
	}
	status, body = call(t, app, bobID, http.MethodGet, teams+"?status=archived&cursor="+id, "")
	if list, _ := body["projects"].([]any); status != http.StatusOK || len(list) != 0 {
		t.Errorf("archived after a cursor answered %d %v", status, body)
	}

	one := teams + "/" + id
	status, body = call(t, app, bobID, http.MethodGet, one, "")
	if p, _ := body["project"].(map[string]any); status != http.StatusOK || p["name"] != "Launch" {
		t.Errorf("reading it answered %d %v", status, body)
	}
	status, body = call(t, app, daveID, http.MethodGet, one, "")
	expectStatus(t, "Dave reading it", status, http.StatusNotFound, body)
	status, body = call(t, app, bobID, http.MethodGet, teams+"/!", "")
	expectStatus(t, "reading a project that is no id", status, http.StatusBadRequest, body)

	status, body = call(t, app, bobID, http.MethodPatch, one, `{"version":1,"status":"ongoing","leadUserId":""}`)
	if status != http.StatusOK || body["status"] != "ongoing" || body["lead"] != nil || body["version"] != float64(2) {
		t.Errorf("changing it answered %d %v", status, body)
	}
	status, body = call(t, app, bobID, http.MethodPatch, one, `{"version":1,"name":"x"}`)
	if status != http.StatusConflict || body["conflict"] != true || body["version"] != float64(2) ||
		errorMessage(body) != "someone changed this project: reload it and try again" {
		t.Errorf("a stale change answered %d %v", status, body)
	}
	status, body = call(t, app, bobID, http.MethodPatch, one, `[`)
	expectStatus(t, "changing from a body that is not JSON", status, http.StatusBadRequest, body)

	// Milestones; the cap is 1.
	status, body = call(t, app, bobID, http.MethodPost, one+"/milestones", `{"name":"Beta","targetDate":"2027-01-20"}`)
	expectStatus(t, "adding a milestone", status, http.StatusCreated, body)
	ms, _ := body["id"].(string)
	if body["projectId"] != id || body["targetDate"] != "2027-01-20" {
		t.Errorf("the milestone answered %v", body)
	}
	status, body = call(t, app, bobID, http.MethodPost, one+"/milestones", `{"name":"GA"}`)
	if status != http.StatusTooManyRequests || errorMessage(body) != "this project has reached its limit of 1 milestone: delete one first" {
		t.Errorf("a second milestone answered %d %v", status, body)
	}
	status, body = call(t, app, bobID, http.MethodPost, one+"/milestones", `[`)
	expectStatus(t, "a milestone that is not JSON", status, http.StatusBadRequest, body)
	status, body = call(t, app, bobID, http.MethodPatch, one+"/milestones/"+ms, `{"version":1,"name":"Beta 1"}`)
	if status != http.StatusOK || body["name"] != "Beta 1" || body["version"] != float64(2) {
		t.Errorf("changing the milestone answered %d %v", status, body)
	}
	status, body = call(t, app, bobID, http.MethodPatch, one+"/milestones/"+ms, `{"version":1,"name":"x"}`)
	if status != http.StatusConflict || errorMessage(body) != "someone changed this milestone: reload it and try again" {
		t.Errorf("a stale milestone change answered %d %v", status, body)
	}
	status, body = call(t, app, bobID, http.MethodPatch, one+"/milestones/"+ms, `[`)
	expectStatus(t, "a milestone change that is not JSON", status, http.StatusBadRequest, body)
	status, body = call(t, app, bobID, http.MethodDelete, one+"/milestones/"+ms+"?version=2", "")
	expectStatus(t, "deleting the milestone", status, http.StatusNoContent, body)

	// Links.
	status, body = call(t, app, bobID, http.MethodPost, one+"/links", `{"url":"https://github.com/o/r/pull/3"}`)
	expectStatus(t, "linking a pull request", status, http.StatusCreated, body)
	link, _ := body["id"].(string)
	if body["kind"] != "pullRequest" || body["provider"] != "github" || body["title"] != "r#3" || body["docId"] != nil {
		t.Errorf("the link answered %v", body)
	}
	status, body = call(t, app, aliceID, http.MethodPost, one+"/links", `{"docId":"`+planID+`"}`)
	if status != http.StatusCreated || body["kind"] != "pano" || body["docId"] != planID || body["url"] != nil {
		t.Errorf("linking Alice's doc answered %d %v", status, body)
	}
	status, body = call(t, app, aliceID, http.MethodPost, one+"/links", `{"url":"https://rq/pano/`+planID+`"}`)
	if status != http.StatusConflict || errorMessage(body) != "the project has this link already" {
		t.Errorf("the doc by its link again answered %d %v", status, body)
	}
	for what, b := range map[string]string{"not JSON": `[`, "a docId that is no id": `{"docId":"!"}`} {
		status, body = call(t, app, bobID, http.MethodPost, one+"/links", b)
		expectStatus(t, "a link from "+what, status, http.StatusBadRequest, body)
	}
	status, body = call(t, app, bobID, http.MethodPost, one+"/links", `{"url":"ftp://x"}`)
	expectStatus(t, "an ftp link", status, http.StatusUnprocessableEntity, body)
	status, body = call(t, app, bobID, http.MethodDelete, one+"/links/"+link, "")
	expectStatus(t, "removing a link", status, http.StatusNoContent, body)
	status, body = call(t, app, bobID, http.MethodDelete, one+"/links/"+link, "")
	expectStatus(t, "removing it again", status, http.StatusNotFound, body)

	// Workspaces: only their owner adds or takes one off.
	status, body = call(t, app, aliceID, http.MethodPost, one+"/workspaces", `{"workspaceId":"`+wsID+`"}`)
	if status != http.StatusCreated || body["workspaceId"] != wsID || body["sharedName"] != "Backend" {
		t.Errorf("adding a workspace answered %d %v", status, body)
	}
	status, body = call(t, app, bobID, http.MethodPost, one+"/workspaces", `{"workspaceId":"`+wsID+`"}`)
	expectStatus(t, "Bob adding Alice's workspace", status, http.StatusNotFound, body)
	for what, b := range map[string]string{"not JSON": `[`, "no workspace": `{}`} {
		status, body = call(t, app, aliceID, http.MethodPost, one+"/workspaces", b)
		expectStatus(t, "a workspace from "+what, status, http.StatusBadRequest, body)
	}
	status, body = call(t, app, bobID, http.MethodDelete, one+"/workspaces/"+wsID, "")
	expectStatus(t, "Bob taking it off", status, http.StatusNotFound, body)
	status, body = call(t, app, aliceID, http.MethodDelete, one+"/workspaces/"+wsID, "")
	expectStatus(t, "Alice taking it off", status, http.StatusNoContent, body)

	status, body = call(t, app, bobID, http.MethodDelete, one+"?version=1", "")
	expectStatus(t, "a stale delete", status, http.StatusConflict, body)
	status, body = call(t, app, bobID, http.MethodDelete, one, "")
	expectStatus(t, "a delete with no version", status, http.StatusUnprocessableEntity, body)
	status, body = call(t, app, bobID, http.MethodDelete, one+"?version=2", "")
	expectStatus(t, "deleting it", status, http.StatusNoContent, body)
	status, body = call(t, app, bobID, http.MethodGet, one, "")
	expectStatus(t, "reading it after", status, http.StatusNotFound, body)
}

func TestProjectRoutesWhenProjectsAreOff(t *testing.T) {
	app := projectServer(t, false)
	status, body := call(t, app, aliceID, http.MethodGet, "/teams/"+coreID, "")
	if status != http.StatusOK || body["projectsEnabled"] != false {
		t.Errorf("the team reads %d %v", status, body)
	}
	status, body = call(t, app, aliceID, http.MethodGet, "/teams/"+coreID+"/projects", "")
	if status != http.StatusForbidden || errorMessage(body) != "projects are turned off on this server" {
		t.Errorf("searching answered %d %v", status, body)
	}
	status, body = call(t, app, aliceID, http.MethodPost, "/teams/"+coreID+"/projects", `{"name":"x"}`)
	expectStatus(t, "creating", status, http.StatusForbidden, body)
}

// A team's issue key is set from the team's PATCH, alone or with a rename,
// once.
func TestTeamIssueKeyRoute(t *testing.T) {
	app := projectServer(t, true)
	team := "/teams/" + coreID
	status, body := call(t, app, aliceID, http.MethodPatch, team, `{"issueKey":"eng","version":1}`)
	expectStatus(t, "a key in small letters", status, http.StatusUnprocessableEntity, body)
	status, body = call(t, app, aliceID, http.MethodPatch, team, `{"name":"platform","issueKey":"EN","version":1}`)
	expectStatus(t, "a rename with a bad key", status, http.StatusUnprocessableEntity, body)
	// Neither landed: the bad key is refused before the rename.
	status, body = call(t, app, aliceID, http.MethodPatch, team, `{"name":"platform 2","issueKey":"PLT","version":1}`)
	if status != http.StatusOK || body["name"] != "platform 2" || body["issueKey"] != "PLT" || body["version"] != float64(3) {
		t.Errorf("a rename and a key answered %d %v", status, body)
	}
	status, body = call(t, app, aliceID, http.MethodPatch, team, `{"name":"platform 3","issueKey":"ENG","version":3}`)
	if status != http.StatusConflict || errorMessage(body) != "the team's issue key is set already and never changes" {
		t.Errorf("another key answered %d %v", status, body)
	}
	// Neither landed: the team keeps its name.
	if _, got := call(t, app, aliceID, http.MethodGet, team, ""); got["name"] != "platform 2" || got["version"] != float64(3) {
		t.Errorf("after another key with a rename, the team is %v", got)
	}
	status, body = call(t, app, daveID, http.MethodPatch, team, `{"name":"mine","issueKey":"PLT","version":3}`)
	expectStatus(t, "a stranger's rename and key", status, http.StatusNotFound, body)
	status, body = call(t, app, aliceID, http.MethodPatch, team, `{"issueKey":"PLT","version":3}`)
	// Changing nothing, it leaves the team's version as it was.
	if status != http.StatusOK || body["issueKey"] != "PLT" || body["version"] != float64(3) {
		t.Errorf("the same key again answered %d %v", status, body)
	}
}
