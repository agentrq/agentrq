// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: LicenseRef-AgentRQ-Commercial

package project

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"github.com/golang/mock/gomock"
	"github.com/mustafaturan/monoflake"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/agentrq/agentrq/backend/commercial/internal/projectentity"
	"github.com/agentrq/agentrq/backend/commercial/internal/projectmodel"
	"github.com/agentrq/agentrq/backend/commercial/internal/projectrepo"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/agentrq/agentrq/backend/internal/service/pubsub"
)

// Alice and Bob are in team 1; Carol is in no team.
const (
	alice, bob, carol = int64(1), int64(2), int64(3)
	backend           = int64(100) // Alice's, shared with team 1 with its tasks
	plan              = int64(7)   // Alice's Pano doc
	origin            = "https://agentrq.example"
)

var t0 = time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)

var errDB = errors.New("database unavailable")

type testConn struct{ db *gorm.DB }

func (c testConn) Conn(context.Context) *gorm.DB { return c.db }
func (c testConn) Close(context.Context)         {}

type sequence struct{ n atomic.Int64 }

func (s *sequence) NextID() int64 { return 1000 + s.n.Add(1) }

// events records what was published.
type events struct {
	mu   sync.Mutex
	seen []entity.CRUDEvent
}

func (e *events) Publish(_ context.Context, rq pubsub.PublishRequest) (*pubsub.PublishResponse, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.seen = append(e.seen, rq.Event.(entity.CRUDEvent))
	return &pubsub.PublishResponse{}, nil
}

// take is what was published since the last take, one line each:
// "action resource:id actor".
func (e *events) take() []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	out := []string{}
	for _, ev := range e.seen {
		out = append(out, fmt.Sprintf("%s %s:%d %s", ev.Action, ev.ResourceType, ev.ResourceID, actorName(ev.Actor)))
	}
	e.seen = nil
	return out
}

// limiter lets n projects through, then none.
type limiter struct{ n int }

func (l *limiter) AllowProject(int64) bool { l.n--; return l.n >= 0 }

func caps() Caps {
	return Caps{Enabled: true, MaxProjectsPerTeam: 10, MaxActiveProjectsPerTeam: 5, MaxIssuesPerProject: 100, MaxMilestonesPerProject: 3,
		MaxLinksPerProject: 4, MaxWorkspacesPerProject: 2, MaxLinksPerIssue: 7}
}

type fixture struct {
	ctx    context.Context
	db     *gorm.DB
	c      Controller
	events *events
}

// newFixture is team 1 with no issue key, its members, Alice's shared
// workspace and her doc, behind a controller with caps().
func newFixture(t *testing.T) *fixture {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file::memory:"), &gorm.Config{TranslateError: true, Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&model.User{}, &model.Workspace{}, &model.Team{}, &model.TeamMember{}, &model.WorkspaceShare{}, &model.Task{}, &projectmodel.Issue{}, &projectmodel.IssueActivity{}, &projectmodel.IssueLink{}, &projectmodel.IssueBlocker{}, &projectmodel.TeamIssueCounter{},
		&model.TeamWorkspace{}, &model.PanoDoc{}, &model.PanoDocShare{}, &model.TeamManagementActivity{},
		&projectmodel.Project{}, &projectmodel.ProjectMilestone{}, &projectmodel.ProjectLink{}, &projectmodel.ProjectWorkspace{}, &model.EventTrigger{}); err != nil {
		t.Fatal(err)
	}
	for _, row := range []any{
		&model.User{ID: alice, Email: "a@x.io", Name: "Alice", Picture: "a.png"},
		&model.User{ID: bob, Email: "b@x.io", Name: "Bob"},
		&model.User{ID: carol, Email: "c@x.io", Name: "Carol"},
		&model.Team{ID: 1, Name: "core", Version: 1, CreatedAt: t0},
		&model.TeamMember{ID: 1, TeamID: 1, UserID: alice},
		&model.TeamMember{ID: 2, TeamID: 1, UserID: bob},
		&model.Workspace{ID: backend, UserID: alice, Name: "backend"},
		&model.TeamWorkspace{ID: 50, TeamID: 1, Name: "Backend", NameKey: "backend"},
		&model.WorkspaceShare{ID: 1, TeamID: 1, WorkspaceID: backend, UserID: alice, TeamWorkspaceID: 50},
		&model.PanoDoc{ID: plan, UserID: alice, Title: "plan", ExpiresAt: t0.Add(time.Hour)},
	} {
		if err := db.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	ev := &events{}
	c := New(Params{Repository: newRepo(testConn{db}), IDGen: &sequence{}, PubSub: ev, Limiter: &limiter{n: 100},
		Caps: caps(), Origin: origin + "/", Now: func() time.Time { return t0 }})
	return &fixture{ctx: context.Background(), db: db, c: c, events: ev}
}

func ptr[T any](v T) *T { return &v }

// teamErr reports whether err is a TeamError of kind whose message holds
// want.
func teamErr(err error, kind entity.TeamErrorKind, want string) bool {
	var te *entity.TeamError
	return errors.As(err, &te) && te.Kind == kind && strings.Contains(te.Message, want)
}

// create makes a project in team 1 as Alice, setting the key ENG if the team
// has none.
func (f *fixture) create(t *testing.T, name, status string) projectentity.ProjectDetail {
	t.Helper()
	var key string
	var version int64
	var team model.Team
	f.db.First(&team, 1)
	if team.IssueKey == "" {
		key, version = "ENG", team.Version
	}
	d, err := f.c.CreateProject(f.ctx, projectentity.CreateProjectRequest{UserID: alice, TeamID: 1, IssueKey: key, TeamVersion: version,
		Fields: projectentity.ProjectFields{Name: ptr(name), Status: ptr(status)}})
	if err != nil {
		t.Fatalf("create %s: %v", name, err)
	}
	return d
}

func TestProjectsTurnedOffRefuseEverything(t *testing.T) {
	c := New(Params{Caps: Caps{MaxProjectsPerTeam: 10, MaxLinksPerProject: 5}})
	ctx := context.Background()
	ref := projectentity.ProjectRef{UserID: alice, TeamID: 1, ProjectID: 2, Version: 1}
	_, e1 := c.SearchProjects(ctx, projectentity.SearchProjectsRequest{})
	_, e2 := c.GetProject(ctx, ref)
	_, e3 := c.CreateProject(ctx, projectentity.CreateProjectRequest{})
	_, e4 := c.UpdateProject(ctx, projectentity.UpdateProjectRequest{})
	e5 := c.DeleteProject(ctx, ref)
	_, e6 := c.CreateMilestone(ctx, ref, projectentity.MilestoneFields{})
	_, e7 := c.UpdateMilestone(ctx, ref, projectentity.MilestoneFields{})
	e8 := c.DeleteMilestone(ctx, ref)
	_, e9 := c.AddLink(ctx, projectentity.AddProjectLinkRequest{})
	e10 := c.RemoveLink(ctx, ref)
	_, e11 := c.AddWorkspace(ctx, ref)
	e12 := c.RemoveWorkspace(ctx, ref)
	for i, err := range []error{e1, e2, e3, e4, e5, e6, e7, e8, e9, e10, e11, e12} {
		if !teamErr(err, entity.TeamForbidden, "turned off") {
			t.Errorf("call %d returned %v, want projects turned off", i+1, err)
		}
	}
}

func TestProjectRefusalsFromTheRepository(t *testing.T) {
	other := errors.New("other")
	for _, c := range []struct {
		in   error
		kind entity.TeamErrorKind
		want string
	}{
		{&projectrepo.ProjectCapReached{Cap: projectrepo.CapProjects, Limit: 3}, entity.TeamThrottled, "this team has reached its limit of 3 projects: delete one first"},
		{&projectrepo.ProjectCapReached{Cap: projectrepo.CapActiveProjects, Limit: 2}, entity.TeamThrottled, "this team has reached its limit of 2 active projects: complete or archive one first"},
		{&projectrepo.ProjectCapReached{Cap: projectrepo.CapActiveProjects, Limit: 1}, entity.TeamThrottled, "limit of 1 active project:"},
		{&projectrepo.ProjectCapReached{Cap: projectrepo.CapProjectMilestones, Limit: 4}, entity.TeamThrottled, "this project has reached its limit of 4 milestones: delete one first"},
		{&projectrepo.ProjectCapReached{Cap: projectrepo.CapProjectLinks, Limit: 5}, entity.TeamThrottled, "this project has reached its limit of 5 links: remove one first"},
		{&projectrepo.ProjectCapReached{Cap: projectrepo.CapProjectLinks, Limit: 1}, entity.TeamThrottled, "limit of 1 link:"},
		{&projectrepo.ProjectCapReached{Cap: projectrepo.CapProjectWorkspaces, Limit: 6}, entity.TeamThrottled, "this project has reached its limit of 6 workspaces: take one off it first"},
		{projectrepo.ErrNoIssueKey, entity.TeamInvalid, "issue key first"},
		{base.ErrIssueKeySet, entity.TeamConflict, "never changes"},
		{projectrepo.ErrLeadNotMember, entity.TeamInvalid, "lead is a member"},
		{projectrepo.ErrProjectLinkExists, entity.TeamConflict, "has this link already"},
		{projectrepo.ErrWorkspaceTasksHidden, entity.TeamInvalid, "tasks visible"},
		{projectrepo.ErrProjectWorkspaceInUse, entity.TeamConflict, "unlink it from the issue first"},
	} {
		if got := fromRepo(c.in); !teamErr(got, c.kind, c.want) {
			t.Errorf("fromRepo(%v) = %v, want a %v saying %q", c.in, got, c.kind, c.want)
		}
	}
	var ve *entity.TeamVersionError
	if got := fromRepo(&base.TeamVersionConflict{Current: 4, Of: "milestone"}); !errors.As(got, &ve) || ve.Version != 4 || ve.Of != "milestone" {
		t.Errorf("a conflict became %v", got)
	}
	if got := fromRepo(other); got != other {
		t.Errorf("another error became %v", got)
	}
}

func TestProjectFieldsAreChecked(t *testing.T) {
	f := newFixture(t)
	long := strings.Repeat("x", 129)
	for name, c := range map[string]struct {
		rq   projectentity.CreateProjectRequest
		want string
	}{
		"no name":            {projectentity.CreateProjectRequest{}, "needs a name"},
		"an empty name":      {projectentity.CreateProjectRequest{Fields: projectentity.ProjectFields{Name: ptr("  ")}}, "1 to 128 characters"},
		"a long name":        {projectentity.CreateProjectRequest{Fields: projectentity.ProjectFields{Name: ptr(long)}}, "1 to 128 characters"},
		"two lines":          {projectentity.CreateProjectRequest{Fields: projectentity.ProjectFields{Name: ptr("a\nb")}}, "one line"},
		"a bad key":          {projectentity.CreateProjectRequest{IssueKey: "eng", Fields: projectentity.ProjectFields{Name: ptr("a")}}, "3 capital letters"},
		"a short key":        {projectentity.CreateProjectRequest{IssueKey: "EN", Fields: projectentity.ProjectFields{Name: ptr("a")}}, "3 capital letters"},
		"a key, no version":  {projectentity.CreateProjectRequest{IssueKey: "ENG", Fields: projectentity.ProjectFields{Name: ptr("a")}}, "team's version"},
		"a long summary":     {projectentity.CreateProjectRequest{Fields: projectentity.ProjectFields{Name: ptr("a"), Summary: ptr(strings.Repeat("s", 256))}}, "at most 255"},
		"a long description": {projectentity.CreateProjectRequest{Fields: projectentity.ProjectFields{Name: ptr("a"), Description: ptr(strings.Repeat("d", 64<<10+1))}}, "64 KiB"},
		"a NUL":              {projectentity.CreateProjectRequest{Fields: projectentity.ProjectFields{Name: ptr("a"), Description: ptr("a\x00b")}}, "NUL"},
		"a long icon":        {projectentity.CreateProjectRequest{Fields: projectentity.ProjectFields{Name: ptr("a"), Icon: ptr(strings.Repeat("i", 33))}}, "at most 32"},
		"a bad colour":       {projectentity.CreateProjectRequest{Fields: projectentity.ProjectFields{Name: ptr("a"), Color: ptr("green")}}, "colour"},
		"a bad status":       {projectentity.CreateProjectRequest{Fields: projectentity.ProjectFields{Name: ptr("a"), Status: ptr("done")}}, "status"},
		"a bad priority":     {projectentity.CreateProjectRequest{Fields: projectentity.ProjectFields{Name: ptr("a"), Priority: ptr("p1")}}, "priority"},
		"a bad start":        {projectentity.CreateProjectRequest{Fields: projectentity.ProjectFields{Name: ptr("a"), StartDate: ptr("tomorrow")}}, "start date is a calendar day"},
		"a bad target":       {projectentity.CreateProjectRequest{Fields: projectentity.ProjectFields{Name: ptr("a"), TargetDate: ptr("2027-13-01")}}, "target date is a calendar day"},
	} {
		c.rq.UserID, c.rq.TeamID = alice, 1
		if _, err := f.c.CreateProject(f.ctx, c.rq); !teamErr(err, entity.TeamInvalid, c.want) {
			t.Errorf("%s: %v, want %q", name, err, c.want)
		}
	}
	p := f.create(t, "P", "ongoing")
	ref := projectentity.ProjectRef{UserID: alice, TeamID: 1, ProjectID: p.Project.ID}
	if _, err := f.c.UpdateProject(f.ctx, projectentity.UpdateProjectRequest{UserID: alice, TeamID: 1, ProjectID: p.Project.ID, Fields: projectentity.ProjectFields{Name: ptr("x")}}); !teamErr(err, entity.TeamInvalid, "version") {
		t.Errorf("an update with no version: %v", err)
	}
	if _, err := f.c.UpdateProject(f.ctx, projectentity.UpdateProjectRequest{UserID: alice, TeamID: 1, ProjectID: p.Project.ID, Version: 1}); !teamErr(err, entity.TeamInvalid, "sets nothing") {
		t.Errorf("an update setting nothing: %v", err)
	}
	if _, err := f.c.UpdateProject(f.ctx, projectentity.UpdateProjectRequest{UserID: alice, TeamID: 1, ProjectID: p.Project.ID, Version: 1, Fields: projectentity.ProjectFields{Color: ptr("x")}}); !teamErr(err, entity.TeamInvalid, "colour") {
		t.Errorf("an update with a bad colour: %v", err)
	}
	if err := f.c.DeleteProject(f.ctx, ref); !teamErr(err, entity.TeamInvalid, "version") {
		t.Errorf("a delete with no version: %v", err)
	}
	for name, c := range map[string]struct {
		f    projectentity.MilestoneFields
		want string
	}{
		"no name":            {projectentity.MilestoneFields{}, "needs a name"},
		"an empty name":      {projectentity.MilestoneFields{Name: ptr("")}, "1 to 128"},
		"a long description": {projectentity.MilestoneFields{Name: ptr("m"), Description: ptr(strings.Repeat("d", 64<<10+1))}, "64 KiB"},
		"a NUL":              {projectentity.MilestoneFields{Name: ptr("m"), Description: ptr("a\x00b")}, "NUL"},
		"a bad date":         {projectentity.MilestoneFields{Name: ptr("m"), TargetDate: ptr("soon")}, "calendar day"},
	} {
		if _, err := f.c.CreateMilestone(f.ctx, ref, c.f); !teamErr(err, entity.TeamInvalid, c.want) {
			t.Errorf("milestone %s: %v, want %q", name, err, c.want)
		}
	}
	if _, err := f.c.UpdateMilestone(f.ctx, ref, projectentity.MilestoneFields{Name: ptr("m")}); !teamErr(err, entity.TeamInvalid, "version") {
		t.Errorf("a milestone update with no version: %v", err)
	}
	ref.Version = 1
	if _, err := f.c.UpdateMilestone(f.ctx, ref, projectentity.MilestoneFields{}); !teamErr(err, entity.TeamInvalid, "sets nothing") {
		t.Errorf("a milestone update setting nothing: %v", err)
	}
	if _, err := f.c.UpdateMilestone(f.ctx, ref, projectentity.MilestoneFields{Name: ptr("")}); !teamErr(err, entity.TeamInvalid, "1 to 128") {
		t.Errorf("a milestone update with no name: %v", err)
	}
	ref.Version = 0
	if err := f.c.DeleteMilestone(f.ctx, ref); !teamErr(err, entity.TeamInvalid, "version") {
		t.Errorf("a milestone delete with no version: %v", err)
	}
	for name, c := range map[string]struct {
		rq   projectentity.AddProjectLinkRequest
		want string
	}{
		"neither":               {projectentity.AddProjectLinkRequest{}, "a Pano doc or a URL"},
		"both":                  {projectentity.AddProjectLinkRequest{URL: "https://x.io", DocID: plan}, "a Pano doc or a URL"},
		"not http":              {projectentity.AddProjectLinkRequest{URL: "ftp://x.io/a"}, "http or https"},
		"a doc link with no id": {projectentity.AddProjectLinkRequest{URL: origin + "/pano/000"}, "names no Pano doc"},
		"a doc link past an id": {projectentity.AddProjectLinkRequest{URL: origin + "/pano/zzzzzzzzzzzzzzzzzzzz"}, "names no Pano doc"},
	} {
		c.rq.Ref = ref
		if _, err := f.c.AddLink(f.ctx, c.rq); !teamErr(err, entity.TeamInvalid, c.want) {
			t.Errorf("link %s: %v, want %q", name, err, c.want)
		}
	}
}

func TestProjectCreationIsThrottled(t *testing.T) {
	f := newFixture(t)
	f.c.(*controller).limiter = &limiter{n: 1}
	f.create(t, "first", "backlog")
	_, err := f.c.CreateProject(f.ctx, projectentity.CreateProjectRequest{UserID: alice, TeamID: 1, Fields: projectentity.ProjectFields{Name: ptr("second")}})
	if !teamErr(err, entity.TeamThrottled, "too many projects") {
		t.Errorf("a creation past the rate returned %v", err)
	}
}

func TestProjectLifecycle(t *testing.T) {
	f := newFixture(t)
	// An agent of Alice's workspace creates the first project, setting the
	// team's key.
	agent := entity.WithAgentWorkspace(entity.WithOrigin(f.ctx, entity.OriginMCP), backend)
	d, err := f.c.CreateProject(agent, projectentity.CreateProjectRequest{UserID: alice, TeamID: 1, IssueKey: "ENG", TeamVersion: 1, Fields: projectentity.ProjectFields{
		Name: ptr(" Launch "), Summary: ptr("ship it"), Description: ptr("# Plan"), Icon: ptr("🚀"), Color: ptr("blue"),
		Priority: ptr("high"), LeadUserID: ptr(bob), StartDate: ptr("2027-01-04"), TargetDate: ptr("2027-02-01"),
	}})
	if err != nil {
		t.Fatal(err)
	}
	p := d.Project
	if p.Name != "Launch" || p.Status != projectentity.ProjectStatusBacklog || p.Color != projectentity.ProjectColorBlue || p.Priority != projectentity.IssuePriorityHigh ||
		p.Lead == nil || p.Lead.Name != "Bob" || p.StartDate != "2027-01-04" || p.TargetDate != "2027-02-01" || p.CreatedByWorkspaceID != backend ||
		p.Description != "# Plan" || d.TeamVersion != 2 {
		t.Errorf("created %+v (team version %d)", p, d.TeamVersion)
	}
	if d.Caps != (projectentity.ProjectCaps{MaxMilestones: 3, MaxLinks: 4, MaxWorkspaces: 2, MaxIssues: 100, MaxLinksPerIssue: 7}) || len(d.Milestones)+len(d.Links)+len(d.Workspaces) != 0 {
		t.Errorf("the new project's parts: %+v", d)
	}
	if got := f.events.take(); fmt.Sprint(got) != fmt.Sprintf("[team_issue_key_set team:1 agent project_create team_project:%d agent]", p.ID) {
		t.Errorf("published %v", got)
	}

	// A second, by Alice; the key is set, so none is sent.
	f.create(t, "Docs", "completed")
	f.events.take()
	// The key the team has, sent again from a stale version, changes nothing.
	third, err := f.c.CreateProject(f.ctx, projectentity.CreateProjectRequest{UserID: alice, TeamID: 1, IssueKey: "ENG", TeamVersion: 1,
		Fields: projectentity.ProjectFields{Name: ptr("Third"), Status: ptr("archived")}})
	if err != nil || third.TeamVersion != 0 {
		t.Fatalf("the key again: team version %d, %v", third.TeamVersion, err)
	}
	if got := f.events.take(); fmt.Sprint(got) != fmt.Sprintf("[project_create team_project:%d human]", third.Project.ID) {
		t.Errorf("the key again published %v", got)
	}
	if err := f.c.DeleteProject(f.ctx, projectentity.ProjectRef{UserID: alice, TeamID: 1, ProjectID: third.Project.ID, Version: 1}); err != nil {
		t.Fatal(err)
	}
	f.events.take()

	page, err := f.c.SearchProjects(f.ctx, projectentity.SearchProjectsRequest{UserID: bob, TeamID: 1, Limit: 1})
	if err != nil || len(page.Projects) != 1 || page.Projects[0].ID != p.ID || page.Projects[0].Description != "" || page.NextCursor != p.ID {
		t.Fatalf("the first page: %+v, %v", page, err)
	}
	if page.Caps != (projectentity.ProjectTeamCaps{MaxProjects: 10, MaxActiveProjects: 5, ProjectCount: 2, ActiveProjectCount: 1}) {
		t.Errorf("caps %+v", page.Caps)
	}
	page, err = f.c.SearchProjects(f.ctx, projectentity.SearchProjectsRequest{UserID: bob, TeamID: 1, Cursor: page.NextCursor, Q: " DOC "})
	if err != nil || len(page.Projects) != 1 || page.Projects[0].Name != "Docs" || page.NextCursor != 0 {
		t.Errorf("the next page: %+v, %v", page, err)
	}
	page, err = f.c.SearchProjects(f.ctx, projectentity.SearchProjectsRequest{UserID: bob, TeamID: 1, Limit: 500, Statuses: []projectentity.ProjectStatus{projectentity.ProjectStatusArchived}})
	if err != nil || len(page.Projects) != 0 {
		t.Errorf("archived: %+v, %v", page, err)
	}
	if _, err := f.c.SearchProjects(f.ctx, projectentity.SearchProjectsRequest{UserID: carol, TeamID: 1}); !errors.Is(err, base.ErrNotFound) {
		t.Errorf("a stranger's search: %v", err)
	}

	ref := projectentity.ProjectRef{UserID: bob, TeamID: 1, ProjectID: p.ID}
	up, err := f.c.UpdateProject(f.ctx, projectentity.UpdateProjectRequest{UserID: bob, TeamID: 1, ProjectID: p.ID, Version: 1, Fields: projectentity.ProjectFields{
		Status: ptr("ongoing"), LeadUserID: ptr(int64(0)), StartDate: ptr(""), SortOrder: ptr(0.5),
	}})
	if err != nil || up.Version != 2 || up.Status != projectentity.ProjectStatusOngoing || up.Lead != nil || up.StartDate != "" || up.SortOrder != 0.5 {
		t.Fatalf("UpdateProject = %+v, %v", up, err)
	}
	var ve *entity.TeamVersionError
	if _, err := f.c.UpdateProject(f.ctx, projectentity.UpdateProjectRequest{UserID: bob, TeamID: 1, ProjectID: p.ID, Version: 1, Fields: projectentity.ProjectFields{Name: ptr("x")}}); !errors.As(err, &ve) || ve.Version != 2 || ve.Of != "project" {
		t.Errorf("a stale update: %v", err)
	}

	m, err := f.c.CreateMilestone(f.ctx, ref, projectentity.MilestoneFields{Name: ptr("Beta"), Description: ptr("first"), TargetDate: ptr("2027-01-20")})
	if err != nil || m.Name != "Beta" || m.Description != "first" || m.TargetDate != "2027-01-20" || m.Version != 1 {
		t.Fatalf("CreateMilestone = %+v, %v", m, err)
	}
	mref := ref
	mref.ID, mref.Version = m.ID, 1
	if m, err = f.c.UpdateMilestone(f.ctx, mref, projectentity.MilestoneFields{Name: ptr("Beta 1"), Description: ptr(""), TargetDate: ptr(""), SortOrder: ptr(2.0)}); err != nil || m.Name != "Beta 1" || m.TargetDate != "" {
		t.Errorf("UpdateMilestone = %+v, %v", m, err)
	}
	if _, err := f.c.UpdateMilestone(f.ctx, mref, projectentity.MilestoneFields{Name: ptr("x")}); !errors.As(err, &ve) || ve.Of != "milestone" {
		t.Errorf("a stale milestone update: %v", err)
	}

	lref := projectentity.AddProjectLinkRequest{Ref: ref}
	pr := lref
	pr.URL = "https://github.com/agentrq/agentrq/pull/12/files"
	l, err := f.c.AddLink(f.ctx, pr)
	if err != nil || l.Kind != projectentity.LinkKindPullRequest || l.Provider != projectentity.LinkProviderGitHub || l.Title != "agentrq#12" || l.AddedBy.Name != "Bob" {
		t.Errorf("a pull request: %+v, %v", l, err)
	}
	pr.URL = "https://github.com/agentrq/agentrq/pull/12"
	if _, err := f.c.AddLink(f.ctx, pr); !teamErr(err, entity.TeamConflict, "already") {
		t.Errorf("the same pull request again: %v", err)
	}
	named := lref
	named.URL, named.Title = "https://example.com/spec", "  The \x00\x1b  spec  "
	if l, err := f.c.AddLink(f.ctx, named); err != nil || l.Kind != projectentity.LinkKindExternal || l.Provider != projectentity.LinkProviderOther || l.Title != "The spec" {
		t.Errorf("a named URL: %+v, %v", l, err)
	}
	f.events.take()
	// Alice links her doc by its link on this server: it is shared with the
	// team as it is.
	doc := projectentity.AddProjectLinkRequest{Ref: projectentity.ProjectRef{UserID: alice, TeamID: 1, ProjectID: p.ID}, URL: origin + "/pano/" + monoflake.ID(plan).String()}
	l, err = f.c.AddLink(f.ctx, doc)
	if err != nil || l.Kind != projectentity.LinkKindPano || l.DocID != plan || l.Title != "plan" || l.URL != "" {
		t.Fatalf("a doc by its link: %+v, %v", l, err)
	}
	if got := f.events.take(); fmt.Sprint(got) != fmt.Sprintf("[pano_share team:1 human project_link_add team_project:%d human]", p.ID) {
		t.Errorf("published %v", got)
	}
	doc.URL, doc.DocID = "", plan
	if _, err := f.c.AddLink(f.ctx, doc); !teamErr(err, entity.TeamConflict, "already") {
		t.Errorf("the doc by its id again: %v", err)
	}
	if _, err := f.c.AddLink(f.ctx, lref); !teamErr(err, entity.TeamInvalid, "") {
		t.Errorf("an empty link: %v", err)
	}
	many := lref
	many.URL, many.Title = "https://example.com/more", strings.Repeat("é", 300)
	if l, err := f.c.AddLink(f.ctx, many); err != nil || len([]rune(l.Title)) != 255 {
		t.Errorf("a long title: %d characters, %v", len([]rune(l.Title)), err)
	}
	many.URL = "https://example.com/most"
	if _, err := f.c.AddLink(f.ctx, many); !teamErr(err, entity.TeamThrottled, "limit of 4 links") {
		t.Errorf("a link past the cap: %v", err)
	}

	w, err := f.c.AddWorkspace(f.ctx, projectentity.ProjectRef{UserID: alice, TeamID: 1, ProjectID: p.ID, ID: backend})
	if err != nil || w.WorkspaceID != backend || w.SharedName != "Backend" || w.Owner.Name != "Alice" {
		t.Fatalf("AddWorkspace = %+v, %v", w, err)
	}
	if _, err := f.c.AddWorkspace(f.ctx, projectentity.ProjectRef{UserID: bob, TeamID: 1, ProjectID: p.ID, ID: backend}); !errors.Is(err, base.ErrNotFound) {
		t.Errorf("someone else's workspace: %v", err)
	}
	// Adding it again changes nothing, and tells no one.
	f.events.take()
	if again, err := f.c.AddWorkspace(f.ctx, projectentity.ProjectRef{UserID: alice, TeamID: 1, ProjectID: p.ID, ID: backend}); err != nil || again.WorkspaceID != backend {
		t.Errorf("AddWorkspace again = %+v, %v", again, err)
	}
	if got := f.events.take(); len(got) != 0 {
		t.Errorf("adding it again published %v", got)
	}

	got, err := f.c.GetProject(f.ctx, ref)
	if err != nil || len(got.Milestones) != 1 || len(got.Links) != 4 || len(got.Workspaces) != 1 || got.Links[2].DocID != plan {
		t.Fatalf("GetProject = %+v, %v", got, err)
	}
	if _, err := f.c.GetProject(f.ctx, projectentity.ProjectRef{UserID: carol, TeamID: 1, ProjectID: p.ID}); !errors.Is(err, base.ErrNotFound) {
		t.Errorf("a stranger's GetProject: %v", err)
	}

	f.events.take()
	if err := f.c.RemoveWorkspace(f.ctx, projectentity.ProjectRef{UserID: bob, TeamID: 1, ProjectID: p.ID, ID: backend}); !errors.Is(err, base.ErrNotFound) {
		t.Errorf("someone else taking it off: %v", err)
	}
	// While a task in it works on one of the project's issues, it stays.
	busy := projectmodel.Issue{ID: 9001, TeamID: 1, ProjectID: p.ID, Number: 1, Title: "busy", MilestoneID: mref.ID, Version: 1}
	f.db.Create(&busy)
	f.db.Create(&model.Task{ID: 9002, UserID: alice, WorkspaceID: backend, Title: "t", Status: "ongoing", IssueID: busy.ID})
	if err := f.c.RemoveWorkspace(f.ctx, projectentity.ProjectRef{UserID: alice, TeamID: 1, ProjectID: p.ID, ID: backend}); !teamErr(err, entity.TeamConflict, "unlink it") {
		t.Errorf("taking off a workspace in use: %v", err)
	}
	f.db.Model(&model.Task{}).Where("id = ?", 9002).UpdateColumn("issue_id", 0)
	if err := f.c.RemoveWorkspace(f.ctx, projectentity.ProjectRef{UserID: alice, TeamID: 1, ProjectID: p.ID, ID: backend}); err != nil {
		t.Error(err)
	}
	lr := ref
	lr.ID = got.Links[0].ID
	if err := f.c.RemoveLink(f.ctx, lr); err != nil {
		t.Error(err)
	}
	if err := f.c.RemoveLink(f.ctx, lr); !errors.Is(err, base.ErrNotFound) {
		t.Errorf("removing it again: %v", err)
	}
	mref.Version = 2
	if err := f.c.DeleteMilestone(f.ctx, mref); err != nil {
		t.Error(err)
	}
	if err := f.c.DeleteMilestone(f.ctx, mref); !errors.Is(err, base.ErrNotFound) {
		t.Errorf("deleting the milestone again: %v", err)
	}
	ref.Version = 2
	if err := f.c.DeleteProject(f.ctx, ref); err != nil {
		t.Error(err)
	}
	if err := f.c.DeleteProject(f.ctx, ref); !errors.Is(err, base.ErrNotFound) {
		t.Errorf("deleting it again: %v", err)
	}
	// The milestone's issue lost it, and its page is told.
	want := fmt.Sprintf("[project_workspace_remove team_project:%[1]d human project_link_remove team_project:%[1]d human "+
		"project_milestone_delete team_project:%[1]d human issue_sync team_issue:9001 human project_delete team_project:%[1]d human]", p.ID)
	if got := f.events.take(); fmt.Sprint(got) != want {
		t.Errorf("published %v\nwant %s", got, want)
	}
}

func TestProjectCapsAreTheAdmins(t *testing.T) {
	f := newFixture(t)
	p := f.create(t, "P", "ongoing").Project
	ref := projectentity.ProjectRef{UserID: alice, TeamID: 1, ProjectID: p.ID}
	for i := 0; i < 3; i++ {
		if _, err := f.c.CreateMilestone(f.ctx, ref, projectentity.MilestoneFields{Name: ptr("m")}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := f.c.CreateMilestone(f.ctx, ref, projectentity.MilestoneFields{Name: ptr("m")}); !teamErr(err, entity.TeamThrottled, "limit of 3 milestones") {
		t.Errorf("a fourth milestone: %v", err)
	}
	for i := 0; i < 4; i++ {
		f.create(t, fmt.Sprint("active ", i), "ongoing")
	}
	_, err := f.c.CreateProject(f.ctx, projectentity.CreateProjectRequest{UserID: alice, TeamID: 1, Fields: projectentity.ProjectFields{Name: ptr("x"), Status: ptr("ongoing")}})
	if !teamErr(err, entity.TeamThrottled, "limit of 5 active projects") {
		t.Errorf("a sixth active project: %v", err)
	}
}

// Every read or write that fails in the repository returns that failure.
func TestProjectRepositoryFailures(t *testing.T) {
	ctx := context.Background()
	row := projectrepo.ProjectRow{Project: projectmodel.Project{ID: 5, TeamID: 1, Name: "P", Version: 1}}
	ref := projectentity.ProjectRef{UserID: alice, TeamID: 1, ProjectID: 5, ID: 9, Version: 1}
	any := gomock.Any()
	for name, c := range map[string]struct {
		expect func(r *MockRepository)
		call   func(c Controller) error
	}{
		"search, the member": {func(r *MockRepository) {
			r.EXPECT().GetTeamMember(any, any, any).Return(model.TeamMember{}, errDB)
		}, func(c Controller) error {
			_, err := c.SearchProjects(ctx, projectentity.SearchProjectsRequest{})
			return err
		}},
		"search, the rows": {func(r *MockRepository) {
			r.EXPECT().GetTeamMember(any, any, any).Return(model.TeamMember{}, nil)
			r.EXPECT().SearchProjects(any, any).Return(nil, errDB)
		}, func(c Controller) error {
			_, err := c.SearchProjects(ctx, projectentity.SearchProjectsRequest{})
			return err
		}},
		"search, the counts": {func(r *MockRepository) {
			r.EXPECT().GetTeamMember(any, any, any).Return(model.TeamMember{}, nil)
			r.EXPECT().SearchProjects(any, any).Return(nil, nil)
			r.EXPECT().CountTeamProjects(any, any).Return(int64(0), int64(0), errDB)
		}, func(c Controller) error {
			_, err := c.SearchProjects(ctx, projectentity.SearchProjectsRequest{})
			return err
		}},
		"get": {func(r *MockRepository) {
			r.EXPECT().GetProject(any, any, any, any).Return(projectrepo.ProjectRow{}, errDB)
		}, func(c Controller) error { _, err := c.GetProject(ctx, ref); return err }},
		"get, its milestones": {func(r *MockRepository) {
			r.EXPECT().GetProject(any, any, any, any).Return(row, nil)
			r.EXPECT().ProjectIssueCounts(any, any).Return(nil, nil)
			r.EXPECT().ProjectWorkers(any, any).Return(nil, nil)
			r.EXPECT().ListProjectMilestones(any, any).Return(nil, errDB)
		}, func(c Controller) error { _, err := c.GetProject(ctx, ref); return err }},
		"get, its links": {func(r *MockRepository) {
			r.EXPECT().GetProject(any, any, any, any).Return(row, nil)
			r.EXPECT().ProjectIssueCounts(any, any).Return(nil, nil)
			r.EXPECT().ProjectWorkers(any, any).Return(nil, nil)
			r.EXPECT().ListProjectMilestones(any, any).Return([]projectmodel.ProjectMilestone{{ID: 1}}, nil)
			r.EXPECT().ListProjectLinks(any, any, any).Return(nil, errDB)
		}, func(c Controller) error { _, err := c.GetProject(ctx, ref); return err }},
		"get, its workspaces": {func(r *MockRepository) {
			r.EXPECT().GetProject(any, any, any, any).Return(row, nil)
			r.EXPECT().ProjectIssueCounts(any, any).Return(nil, nil)
			r.EXPECT().ProjectWorkers(any, any).Return(nil, nil)
			r.EXPECT().ListProjectMilestones(any, any).Return(nil, nil)
			r.EXPECT().ListProjectLinks(any, any, any).Return([]projectrepo.ProjectLinkRow{{}}, nil)
			r.EXPECT().ListProjectWorkspaces(any, any).Return(nil, errDB)
		}, func(c Controller) error { _, err := c.GetProject(ctx, ref); return err }},
		"get, its issues counted": {func(r *MockRepository) {
			r.EXPECT().GetProject(any, any, any, any).Return(row, nil)
			r.EXPECT().ProjectIssueCounts(any, any).Return(nil, errDB)
		}, func(c Controller) error { _, err := c.GetProject(ctx, ref); return err }},
		"get, the people working on it": {func(r *MockRepository) {
			r.EXPECT().GetProject(any, any, any, any).Return(row, nil)
			r.EXPECT().ProjectIssueCounts(any, any).Return(nil, nil)
			r.EXPECT().ProjectWorkers(any, any).Return(nil, errDB)
		}, func(c Controller) error { _, err := c.GetProject(ctx, ref); return err }},
		"search, its issues counted": {func(r *MockRepository) {
			r.EXPECT().GetTeamMember(any, any, any).Return(model.TeamMember{}, nil)
			r.EXPECT().SearchProjects(any, any).Return([]projectrepo.ProjectRow{row}, nil)
			r.EXPECT().CountTeamProjects(any, any).Return(int64(1), int64(1), nil)
			r.EXPECT().ProjectIssueCounts(any, any).Return(nil, errDB)
		}, func(c Controller) error {
			_, err := c.SearchProjects(ctx, projectentity.SearchProjectsRequest{})
			return err
		}},
		"update, its issues counted": {func(r *MockRepository) {
			r.EXPECT().UpdateProject(any, any, any, any).Return(row, nil)
			r.EXPECT().ProjectIssueCounts(any, any).Return(nil, errDB)
		}, func(c Controller) error {
			_, err := c.UpdateProject(ctx, projectentity.UpdateProjectRequest{Version: 1, Fields: projectentity.ProjectFields{Name: ptr("P")}})
			return err
		}},
		"create": {func(r *MockRepository) {
			r.EXPECT().CreateProject(any, any, any, any, any, any, any).Return(projectrepo.ProjectRow{}, int64(0), errDB)
		}, func(c Controller) error {
			_, err := c.CreateProject(ctx, projectentity.CreateProjectRequest{Fields: projectentity.ProjectFields{Name: ptr("P")}})
			return err
		}},
		"create, reading it back": {func(r *MockRepository) {
			r.EXPECT().CreateProject(any, any, any, any, any, any, any).Return(row, int64(0), nil)
			r.EXPECT().ProjectIssueCounts(any, any).Return(nil, nil)
			r.EXPECT().ProjectWorkers(any, any).Return(nil, nil)
			r.EXPECT().ListProjectMilestones(any, any).Return(nil, errDB)
		}, func(c Controller) error {
			_, err := c.CreateProject(ctx, projectentity.CreateProjectRequest{Fields: projectentity.ProjectFields{Name: ptr("P")}})
			return err
		}},
		"update": {func(r *MockRepository) {
			r.EXPECT().UpdateProject(any, any, any, any).Return(projectrepo.ProjectRow{}, errDB)
		}, func(c Controller) error {
			_, err := c.UpdateProject(ctx, projectentity.UpdateProjectRequest{Version: 1, Fields: projectentity.ProjectFields{Name: ptr("P")}})
			return err
		}},
		"delete": {func(r *MockRepository) {
			r.EXPECT().DeleteProject(any, any).Return(errDB)
		}, func(c Controller) error { return c.DeleteProject(ctx, ref) }},
		"add a milestone": {func(r *MockRepository) {
			r.EXPECT().CreateProjectMilestone(any, any, any, any).Return(projectmodel.ProjectMilestone{}, errDB)
		}, func(c Controller) error {
			_, err := c.CreateMilestone(ctx, ref, projectentity.MilestoneFields{Name: ptr("m")})
			return err
		}},
		"change a milestone": {func(r *MockRepository) {
			r.EXPECT().UpdateProjectMilestone(any, any, any).Return(projectmodel.ProjectMilestone{}, errDB)
		}, func(c Controller) error {
			_, err := c.UpdateMilestone(ctx, ref, projectentity.MilestoneFields{Name: ptr("m")})
			return err
		}},
		"delete a milestone": {func(r *MockRepository) {
			r.EXPECT().DeleteProjectMilestone(any, any).Return(errDB)
		}, func(c Controller) error { return c.DeleteMilestone(ctx, ref) }},
		"add a link": {func(r *MockRepository) {
			r.EXPECT().AddProjectLink(any, any, any, any, any, any).Return(projectrepo.ProjectLinkRow{}, false, errDB)
		}, func(c Controller) error {
			_, err := c.AddLink(ctx, projectentity.AddProjectLinkRequest{Ref: ref, URL: "https://x.io"})
			return err
		}},
		"remove a link": {func(r *MockRepository) {
			r.EXPECT().RemoveProjectLink(any, any).Return(errDB)
		}, func(c Controller) error { return c.RemoveLink(ctx, ref) }},
		"add a workspace": {func(r *MockRepository) {
			r.EXPECT().AddProjectWorkspace(any, any, any).Return(projectrepo.ProjectWorkspaceRow{}, errDB)
		}, func(c Controller) error { _, err := c.AddWorkspace(ctx, ref); return err }},
		"remove a workspace": {func(r *MockRepository) {
			r.EXPECT().RemoveProjectWorkspace(any, any).Return(errDB)
		}, func(c Controller) error { return c.RemoveWorkspace(ctx, ref) }},
		"a workspace's projects": {func(r *MockRepository) {
			r.EXPECT().ListWorkspaceProjects(any, any, any).Return(nil, errDB)
		}, func(c Controller) error { _, err := c.WorkspaceProjects(ctx, alice, backend, false); return err }},
		"a workspace's projects, the team": {func(r *MockRepository) {
			r.EXPECT().ListWorkspaceProjects(any, any, any).Return([]projectrepo.WorkspaceProjectRow{{Project: row.Project}}, nil)
			r.EXPECT().CanReadTasksInTeam(any, any, any, any).Return(false, errDB)
		}, func(c Controller) error { _, err := c.WorkspaceProjects(ctx, alice, backend, false); return err }},
		"a workspace's projects, their milestones": {func(r *MockRepository) {
			r.EXPECT().ListWorkspaceProjects(any, any, any).Return([]projectrepo.WorkspaceProjectRow{{Project: row.Project}}, nil)
			r.EXPECT().CanReadTasksInTeam(any, any, any, any).Return(true, nil)
			r.EXPECT().ListProjectMilestones(any, any).Return(nil, errDB)
		}, func(c Controller) error { _, err := c.WorkspaceProjects(ctx, alice, backend, true); return err }},
		"create with a workspace": {func(r *MockRepository) {
			r.EXPECT().CreateProjectWithWorkspace(any, any, any, any, any, any, any, any, any).Return(projectrepo.ProjectRow{}, int64(0), errDB)
		}, func(c Controller) error {
			_, err := c.CreateProject(ctx, projectentity.CreateProjectRequest{UserID: alice, TeamID: 1, WorkspaceID: backend, Fields: projectentity.ProjectFields{Name: ptr("P")}})
			return err
		}},
	} {
		t.Run(name, func(t *testing.T) {
			mc := gomock.NewController(t)
			r := NewMockRepository(mc)
			c.expect(r)
			// No publisher, limiter or clock: the controller does without.
			ctrl := New(Params{Repository: r, IDGen: &sequence{}, Caps: caps()})
			if err := c.call(ctrl); !errors.Is(err, errDB) {
				t.Errorf("returned %v, want the failure", err)
			}
		})
	}
}

func actorName(a entity.Actor) string {
	if a == entity.ActorAgent {
		return "agent"
	}
	return "human"
}

func TestProjectLinkKindsAndProviders(t *testing.T) {
	f := newFixture(t)
	p := f.create(t, "P", "ongoing").Project
	ref := projectentity.ProjectRef{UserID: alice, TeamID: 1, ProjectID: p.ID}
	f.c.(*controller).caps.MaxLinksPerProject = 0
	for url, want := range map[string]string{
		"https://github.com/o/r/issues/3":           "issue github",
		"https://github.com/o/r/actions/runs/9":     "run github",
		"https://gitlab.com/g/p/-/merge_requests/4": "pullRequest gitlab",
		origin + "/workspaces/abc/tasks/def":        "task agentrq",
		origin + "/teams/abc/issues/ENG-12":         "issue agentrq",
		"https://example.com/a":                     "external other",
	} {
		l, err := f.c.AddLink(f.ctx, projectentity.AddProjectLinkRequest{Ref: ref, URL: url})
		if got := l.Kind.String() + " " + l.Provider.String(); err != nil || got != want {
			t.Errorf("%s: %q, %v; want %q", url, got, err, want)
		}
	}
}

// A project's row counts its issues by status, its progress as completed of
// all but the rejected ones, and shows three of the people working on it
// with how many there are.
func TestProjectIssuesAreCounted(t *testing.T) {
	r := NewMockRepository(gomock.NewController(t))
	r.EXPECT().ProjectIssueCounts(gomock.Any(), []int64{5, 6}).Return([]projectrepo.ProjectIssueCount{
		{ProjectID: 5, Status: projectmodel.IssueStatusCompleted, N: 2}, {ProjectID: 5, Status: projectmodel.IssueStatusOngoing, N: 3},
		{ProjectID: 5, Status: projectmodel.IssueStatusRejected, N: 1}, {ProjectID: 6, Status: projectmodel.IssueStatusBacklog, N: 4},
	}, nil)
	r.EXPECT().ProjectWorkers(gomock.Any(), []int64{5, 6}).Return([]projectrepo.ProjectWorkerRow{
		{ProjectID: 5, UserID: 1, Name: "A"}, {ProjectID: 5, UserID: 2, Name: "B"}, {ProjectID: 5, UserID: 3, Name: "C"}, {ProjectID: 5, UserID: 4, Name: "D"},
	}, nil)
	ps := []projectentity.Project{{ID: 5}, {ID: 6}}
	if err := (&controller{repo: r}).withIssues(context.Background(), ps); err != nil {
		t.Fatal(err)
	}
	five, six := ps[0], ps[1]
	if five.Counts[projectentity.IssueStatusCompleted] != 2 || five.Counts[projectentity.IssueStatusRejected] != 1 || five.Counts[projectentity.IssueStatusOngoing] != 3 {
		t.Errorf("counts %v", five.Counts)
	}
	if five.Progress != (projectentity.ProjectProgress{Completed: 2, Total: 5, Rejected: 1}) || six.Progress != (projectentity.ProjectProgress{Total: 4}) {
		t.Errorf("progress %+v and %+v, want 2 of 5 with 1 rejected, and 0 of 4", five.Progress, six.Progress)
	}
	if five.Working.Total != 4 || len(five.Working.People) != 3 || five.Working.People[2].UserID != 3 || six.Working.Total != 0 || six.Working.People == nil {
		t.Errorf("working %+v and %+v, want three of four, and nobody", five.Working, six.Working)
	}
}

// A project made from a workspace has it on; the workspace's projects are
// those its team may read, with their milestones when asked.
func TestProjectCreatedFromAWorkspace(t *testing.T) {
	f := newFixture(t)
	f.create(t, "Other", "ongoing")
	f.events.take()
	d, err := f.c.CreateProject(f.ctx, projectentity.CreateProjectRequest{UserID: alice, TeamID: 1, WorkspaceID: backend,
		Fields: projectentity.ProjectFields{Name: ptr("Launch"), Status: ptr("ongoing")}})
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Workspaces) != 1 || d.Workspaces[0].WorkspaceID != backend {
		t.Errorf("workspaces = %+v", d.Workspaces)
	}
	if got := f.events.take(); len(got) != 2 || !strings.HasPrefix(got[1], entity.ActionProjectWorkspaceAdd.String()) {
		t.Errorf("events = %v", got)
	}
	if _, err := f.c.CreateMilestone(f.ctx, projectentity.ProjectRef{UserID: alice, TeamID: 1, ProjectID: d.Project.ID},
		projectentity.MilestoneFields{Name: ptr("Beta")}); err != nil {
		t.Fatal(err)
	}
	for _, milestones := range []bool{false, true} {
		got, err := f.c.WorkspaceProjects(f.ctx, alice, backend, milestones)
		if err != nil || len(got) != 1 || got[0].Project.Name != "Launch" || got[0].TeamKey != "ENG" {
			t.Fatalf("projects = %+v, %v", got, err)
		}
		if n := len(got[0].Milestones); milestones && n != 1 || !milestones && n != 0 {
			t.Errorf("milestones %v: %+v", milestones, got[0].Milestones)
		}
	}
	// A fork's project is put on its parent, and the event names the
	// parent, as the stored row does.
	f.db.Create(&model.Workspace{ID: 199, UserID: alice, Name: "backend fork", ForkOfID: backend})
	f.events.mu.Lock()
	f.events.seen = nil
	f.events.mu.Unlock()
	if _, err := f.c.CreateProject(f.ctx, projectentity.CreateProjectRequest{UserID: alice, TeamID: 1, WorkspaceID: 199,
		Fields: projectentity.ProjectFields{Name: ptr("From the fork")}}); err != nil {
		t.Fatal(err)
	}
	f.events.mu.Lock()
	seen := f.events.seen
	f.events.mu.Unlock()
	if len(seen) != 2 || seen[1].Action != entity.ActionProjectWorkspaceAdd || seen[1].WorkspaceID != backend {
		t.Errorf("a fork's create published %+v, want the parent added", seen)
	}
	f.events.take()
	// Held back from the team, it has none.
	f.db.Model(&model.WorkspaceShare{}).Where("id = 1").UpdateColumn("hide_tasks", true)
	if got, err := f.c.WorkspaceProjects(f.ctx, alice, backend, true); err != nil || len(got) != 0 {
		t.Errorf("held back: %+v, %v", got, err)
	}
	if _, err := New(Params{}).WorkspaceProjects(f.ctx, alice, backend, false); err == nil {
		t.Error("projects turned off answered")
	}
}
