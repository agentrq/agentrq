// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: LicenseRef-AgentRQ-Commercial

package projects

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/agentrq/agentrq/backend/commercial/internal/projectconfig"
	"github.com/agentrq/agentrq/backend/commercial/internal/projectentity"
	"github.com/agentrq/agentrq/backend/commercial/internal/projectrepo"
	mcpctl "github.com/agentrq/agentrq/backend/internal/controller/mcp"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/extension"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/agentrq/agentrq/backend/internal/service/config"
	"github.com/agentrq/agentrq/backend/internal/service/eventbus"
	"github.com/agentrq/agentrq/backend/internal/service/mcp"
	"github.com/agentrq/agentrq/backend/internal/service/pubsub"
	"github.com/agentrq/agentrq/backend/internal/service/ratelimit"
)

// recorded is a publisher keeping each event it is given.
type recorded struct {
	pubsub.Service
	events []entity.CRUDEvent
}

func (r *recorded) Publish(_ context.Context, req pubsub.PublishRequest) (*pubsub.PublishResponse, error) {
	r.events = append(r.events, req.Event.(entity.CRUDEvent))
	return &pubsub.PublishResponse{}, nil
}

// configWith is a config whose projects block is yaml.
func configWith(t *testing.T, yaml string) config.Service {
	t.Helper()
	t.Setenv("ENV", "development")
	svc, err := config.NewFS(fstest.MapFS{"_config/base.yaml": {Data: []byte("app: {}\n" + yaml)}, "_config/development.yaml": {Data: []byte("{}")}})
	if err != nil {
		t.Fatal(err)
	}
	return svc
}

// core is the core a server hands the edition, on an empty database.
func core(t *testing.T, yaml string) (extension.Core, *recorded) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file:"+filepath.Join(t.TempDir(), "p.db")+"?_pragma=busy_timeout(5000)"), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	conn := e2eConn{db}
	ps := &recorded{}
	return extension.Core{Config: configWith(t, yaml), DB: conn, Repo: base.New(conn), IDs: &e2eIDs{}, PubSub: ps, Bus: eventbus.New(),
		Origin: "https://rq"}, ps
}

// The edition registers the projects' tables, block, check, hooks and
// parts under the name it is given.
func TestEdition(t *testing.T) {
	e := Edition("commercial")
	if e.Name != "commercial" || len(e.Models) != len(Models()) || len(e.Blocks) != 1 || e.Blocks[0] != projectconfig.Block ||
		e.Check == nil || e.Hooks.TaskChanged == nil || e.Build == nil {
		t.Errorf("edition %+v", e)
	}
}

// On, every part is built: the links of messages are copied, teams say
// they may have projects, and the workspace's server gets its tools.
func TestBuildWithProjectsOn(t *testing.T) {
	c, _ := core(t, "projects:\n  enabled: true\n  maxCreatesPerMinute: 2\n")
	parts, err := Build(c)
	if err != nil {
		t.Fatal(err)
	}
	if parts.Messages == nil || parts.Follower == nil || parts.Triggers == nil || !parts.TeamProjects || !parts.IssueKeys {
		t.Fatalf("parts %+v", parts)
	}
	served := parts.Served(extension.Services{})
	if served.Targets == nil || served.Live == nil || served.API.Routes == nil || served.API.EventIssues == nil ||
		served.Workspace == nil || served.CoreMCP == nil {
		t.Fatalf("served %+v", served)
	}
	if e := served.CoreMCP(nil); len(e.Tools) != 2 || e.EventIssues == nil {
		t.Errorf("the account's server gets %+v", e)
	}
	ws := mcpctl.NewWorkspaceServer(1, 0, "0ZzhYQG2qtl", "https://rq", nil, nil, nil, nil, nil, nil, nil, nil, nil, nil,
		nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, eventbus.New(), nil, nil, "", "", "", nil, nil, nil, nil)
	served.Workspace(ws)
	if !strings.Contains(fmtTools(ws), "issue") {
		t.Error("the workspace's server lists no issue tool")
	}
}

// Off, teams say they may not, no links are copied, and the agents get no
// tools; an event still lists the issues it created.
func TestBuildWithProjectsOff(t *testing.T) {
	c, _ := core(t, "projects:\n  enabled: false\n")
	parts, err := Build(c)
	if err != nil {
		t.Fatal(err)
	}
	if parts.Messages != nil || parts.TeamProjects || !parts.IssueKeys || parts.Follower == nil || parts.Triggers == nil {
		t.Fatalf("parts %+v", parts)
	}
	served := parts.Served(extension.Services{})
	if served.Workspace != nil || served.API.Routes == nil || served.Targets == nil {
		t.Fatalf("served %+v", served)
	}
	if e := served.CoreMCP(nil); len(e.Tools) != 0 || e.Instructions != "" || e.EventIssues == nil {
		t.Errorf("the account's server gets %+v", e)
	}
}

// A block the server would not start with refuses the build.
func TestBuildRefusesABadBlock(t *testing.T) {
	c, _ := core(t, "projects:\n  maxPerTeam: -1\n")
	if _, err := Build(c); err == nil || !strings.Contains(err.Error(), "projects.maxPerTeam") {
		t.Errorf("Build = %v", err)
	}
}

// The follower tells each touched issue's team, once a change is done,
// and a team's pages that its projects lost parts; the change's origin is
// the event's, an API change's by default.
func TestFollower(t *testing.T) {
	ps := &recorded{}
	f := follower{ps}
	ctx, tell := f.Follow(entity.WithOrigin(context.Background(), entity.OriginMCP))
	projectrepo.TouchIssue(ctx, 7)
	tell(ctx, 1, 10)
	f.TeamPartsDropped(context.Background(), 1, 10)
	if len(ps.events) != 2 {
		t.Fatalf("events %+v", ps.events)
	}
	if e := ps.events[0]; e.Action != entity.ActionIssueSync || e.ResourceID != 7 || e.UserID != 1 || e.TeamID != 10 ||
		e.ResourceType != entity.ResourceTeamIssue || e.Origin != entity.OriginMCP || e.Actor != entity.ActorHuman {
		t.Errorf("the issue's event %+v", e)
	}
	if e := ps.events[1]; e.Action != entity.ActionProjectPartsDrop || e.TeamID != 10 || e.ResourceType != entity.ResourceTeamProject || e.Origin != entity.OriginAPI {
		t.Errorf("the team's event %+v", e)
	}
}

func isTeamErr(err error, kind entity.TeamErrorKind, want string) bool {
	var te *entity.TeamError
	return errors.As(err, &te) && te.Kind == kind && strings.Contains(te.Message, want)
}

// A trigger into a project names no workspace too, is refused with
// projects off, and emits no event on completion.
func TestTriggersCheck(t *testing.T) {
	on, off := triggers{enabled: true}, triggers{}
	for _, c := range []struct {
		name string
		t    triggers
		tr   model.EventTrigger
		kind entity.TeamErrorKind
		want string
	}{
		{"both", on, model.EventTrigger{ProjectID: 700, WorkspaceID: 1}, entity.TeamInvalid, "name one"},
		{"neither", on, model.EventTrigger{}, entity.TeamInvalid, "name one"},
		{"projects off", off, model.EventTrigger{ProjectID: 700}, entity.TeamForbidden, "turned off"},
		{"emits", on, model.EventTrigger{ProjectID: 700, EmitEventID: 9}, entity.TeamInvalid, "emits no event"},
	} {
		if err := c.t.Check(context.Background(), c.tr); !isTeamErr(err, c.kind, c.want) {
			t.Errorf("%s: %v", c.name, err)
		}
	}
	if err := on.Check(context.Background(), model.EventTrigger{ProjectID: 700}); err != nil {
		t.Errorf("a trigger into a project: %v", err)
	}
	if err := on.Err(projectrepo.ErrProjectArchived); !isTeamErr(err, entity.TeamConflict, "archived") {
		t.Errorf("an archived project: %v", err)
	}
	other := errors.New("other")
	if err := on.Err(other); err != other {
		t.Errorf("another error became %v", err)
	}
}

// fakeTriggered records the triggered issue asked for.
type fakeTriggered struct {
	got projectentity.TriggeredIssueRequest
}

func (f *fakeTriggered) CreateTriggeredIssue(_ context.Context, req projectentity.TriggeredIssueRequest) (projectentity.Issue, error) {
	f.got = req
	return projectentity.Issue{}, nil
}

// A trigger's issue is its owner's, in its project, with the event's id.
func TestTriggeredIssues(t *testing.T) {
	f := &fakeTriggered{}
	if err := (triggeredIssues{f}).CreateTriggered(context.Background(), model.EventTrigger{UserID: 7, ProjectID: 500, EventID: 42}, "T", "B"); err != nil {
		t.Fatal(err)
	}
	if want := (projectentity.TriggeredIssueRequest{UserID: 7, ProjectID: 500, TriggerID: 42, Title: "T", Description: "B"}); f.got != want {
		t.Errorf("asked for %+v, want %+v", f.got, want)
	}
}

// fmtTools is the names of the tools ws lists to a client.
func fmtTools(ws *mcpctl.WorkspaceServer) string {
	ctx := context.Background()
	serverTransport, clientTransport := mcp.NewInMemoryTransports()
	ss, err := ws.MCPServer().Connect(ctx, serverTransport, nil)
	if err != nil {
		return err.Error()
	}
	defer ss.Close()
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "probe", Version: "1"}, nil).Connect(ctx, clientTransport, nil)
	if err != nil {
		return err.Error()
	}
	defer cs.Close()
	res, err := cs.ListTools(ctx, nil)
	if err != nil {
		return err.Error()
	}
	var names []string
	for _, tool := range res.Tools {
		names = append(names, tool.Name)
	}
	return strings.Join(names, " ")
}

// The budgets of projects and issues are apart: one spent leaves the other.
func TestCreateLimits(t *testing.T) {
	l := createLimits{projects: ratelimit.NewBudget(1), issues: ratelimit.NewBudget(1)}
	if !l.AllowProject(7) || l.AllowProject(7) || !l.AllowIssue(7) || l.AllowIssue(7) {
		t.Error("the budgets are not one a second each")
	}
}
