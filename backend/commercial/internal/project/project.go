// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: LicenseRef-AgentRQ-Commercial

// Package project runs a team's projects, their milestones, links and the
// workspaces working on them. The rules (docs/agents/projects.md):
//
//   - A project belongs to a team, and every member does everything to it; a
//     team or a project the caller cannot see is base.ErrNotFound.
//   - Every write names the version it read and is refused with
//     entity.TeamVersionError when another landed first; membership is read
//     in the write's own transaction.
//   - The caps are the admin's: projects and active projects per team,
//     milestones, links and workspaces per project, each counted under a
//     row lock, 0 for none. With projects.enabled off, every request is
//     refused.
//   - Linking a Pano doc you own shares it with the team in the same change;
//     removing the link leaves it shared.
//   - Only a workspace's owner puts it on a project or takes it off, and
//     only one shared with the team with its tasks visible.
package project

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/commercial/internal/projectentity"
	"github.com/agentrq/agentrq/backend/commercial/internal/projectmapper"
	"github.com/agentrq/agentrq/backend/commercial/internal/projectmodel"
	"github.com/agentrq/agentrq/backend/commercial/internal/projectrepo"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/agentrq/agentrq/backend/internal/service/idgen"
	"github.com/agentrq/agentrq/backend/internal/service/linkclass"
	"github.com/agentrq/agentrq/backend/internal/service/pubsub"
)

// Limits on a project's text, in characters (a description in bytes).
const (
	maxName        = 128
	maxSummary     = 255
	maxIcon        = 32
	maxTitle       = 255
	maxDescription = 64 << 10
	// DefaultLimit and MaxLimit are a search page's size.
	DefaultLimit = 20
	MaxLimit     = 50
)

// Controller runs a team's projects for one of its members.
type Controller interface {
	// SearchProjects is a page of the team's projects, with the team's caps.
	SearchProjects(ctx context.Context, req projectentity.SearchProjectsRequest) (projectentity.ProjectPage, error)
	GetProject(ctx context.Context, ref projectentity.ProjectRef) (projectentity.ProjectDetail, error)
	// CreateProject creates a project, setting the team's issue key in the
	// same change when the request names one and the team has none.
	CreateProject(ctx context.Context, req projectentity.CreateProjectRequest) (projectentity.ProjectDetail, error)
	UpdateProject(ctx context.Context, req projectentity.UpdateProjectRequest) (projectentity.Project, error)
	DeleteProject(ctx context.Context, ref projectentity.ProjectRef) error

	CreateMilestone(ctx context.Context, ref projectentity.ProjectRef, f projectentity.MilestoneFields) (projectentity.ProjectMilestone, error)
	UpdateMilestone(ctx context.Context, ref projectentity.ProjectRef, f projectentity.MilestoneFields) (projectentity.ProjectMilestone, error)
	DeleteMilestone(ctx context.Context, ref projectentity.ProjectRef) error

	AddLink(ctx context.Context, req projectentity.AddProjectLinkRequest) (projectentity.ProjectLink, error)
	RemoveLink(ctx context.Context, ref projectentity.ProjectRef) error

	// AddWorkspace and RemoveWorkspace put ref.ID, one of the caller's
	// workspaces, on the project or take it off.
	AddWorkspace(ctx context.Context, ref projectentity.ProjectRef) (projectentity.ProjectWorkspace, error)
	RemoveWorkspace(ctx context.Context, ref projectentity.ProjectRef) error

	// WorkspaceProjects is the projects the owner's workspace is on, its
	// parent's for a fork, archived ones included, in teams that may still
	// read the workspace's tasks; with milestones, each one's milestones.
	WorkspaceProjects(ctx context.Context, userID, workspaceID int64, milestones bool) ([]projectentity.WorkspaceProject, error)
}

// Repository is what the controller reads and writes.
type Repository interface {
	GetTeamMember(ctx context.Context, teamID, userID int64) (model.TeamMember, error)
	CreateProject(ctx context.Context, p projectmodel.Project, issueKey string, teamVersion int64, keyAct model.TeamManagementActivity, maxProjects, maxActive int64) (projectrepo.ProjectRow, int64, error)
	CreateProjectWithWorkspace(ctx context.Context, p projectmodel.Project, issueKey string, teamVersion int64, keyAct model.TeamManagementActivity, maxProjects, maxActive int64, pw projectmodel.ProjectWorkspace, maxWorkspaces int64) (projectrepo.ProjectRow, int64, error)
	ListWorkspaceProjects(ctx context.Context, workspaceID, userID int64) ([]projectrepo.WorkspaceProjectRow, error)
	CanReadTasksInTeam(ctx context.Context, userID, teamID, workspaceID int64) (bool, error)
	GetProject(ctx context.Context, userID, teamID, projectID int64) (projectrepo.ProjectRow, error)
	SearchProjects(ctx context.Context, f projectrepo.ProjectFilter) ([]projectrepo.ProjectRow, error)
	CountTeamProjects(ctx context.Context, teamID int64) (int64, int64, error)
	UpdateProject(ctx context.Context, ch projectrepo.ProjectChange, columns map[string]any, maxActive int64) (projectrepo.ProjectRow, error)
	DeleteProject(ctx context.Context, ch projectrepo.ProjectChange) error
	CreateProjectMilestone(ctx context.Context, m projectmodel.ProjectMilestone, userID, max int64) (projectmodel.ProjectMilestone, error)
	ListProjectMilestones(ctx context.Context, projectID int64) ([]projectmodel.ProjectMilestone, error)
	UpdateProjectMilestone(ctx context.Context, ch projectrepo.ProjectChange, columns map[string]any) (projectmodel.ProjectMilestone, error)
	DeleteProjectMilestone(ctx context.Context, ch projectrepo.ProjectChange) error
	AddProjectLink(ctx context.Context, l projectmodel.ProjectLink, max int64, share model.PanoDocShare, shareAct model.TeamManagementActivity, now time.Time) (projectrepo.ProjectLinkRow, bool, error)
	ListProjectLinks(ctx context.Context, projectID int64, now time.Time) ([]projectrepo.ProjectLinkRow, error)
	RemoveProjectLink(ctx context.Context, ch projectrepo.ProjectChange) error
	AddProjectWorkspace(ctx context.Context, pw projectmodel.ProjectWorkspace, max int64) (projectrepo.ProjectWorkspaceRow, error)
	ListProjectWorkspaces(ctx context.Context, projectID int64) ([]projectrepo.ProjectWorkspaceRow, error)
	RemoveProjectWorkspace(ctx context.Context, ch projectrepo.ProjectChange) error
	ProjectIssueCounts(ctx context.Context, projectIDs []int64) ([]projectrepo.ProjectIssueCount, error)
	ProjectWorkers(ctx context.Context, projectIDs []int64) ([]projectrepo.ProjectWorkerRow, error)
}

// Limiter holds back an account creating projects too fast.
type Limiter interface {
	AllowProject(userID int64) bool
}

// Publisher carries the events and telemetry of each change.
type Publisher interface {
	Publish(ctx context.Context, req pubsub.PublishRequest) (*pubsub.PublishResponse, error)
}

// Caps are the admin's projects settings: Enabled off turns projects off,
// and each cap's 0 is no cap. MaxIssuesPerProject, MaxLinksPerIssue and
// MaxBlockersPerIssue are enforced by issues, and shown here.
type Caps struct {
	Enabled                  bool
	MaxProjectsPerTeam       int
	MaxActiveProjectsPerTeam int
	MaxIssuesPerProject      int
	MaxMilestonesPerProject  int
	MaxLinksPerProject       int
	MaxWorkspacesPerProject  int
	MaxLinksPerIssue         int
	MaxBlockersPerIssue      int
}

// Params are a controller's dependencies.
type Params struct {
	Repository Repository
	IDGen      idgen.Service
	PubSub     Publisher
	Limiter    Limiter
	Caps       Caps
	// Origin is this server's, whose task, issue and Pano links are its own.
	Origin string
	// Now is the clock; nil is time.Now in UTC.
	Now func() time.Time
}

type controller struct {
	repo    Repository
	ids     idgen.Service
	pubsub  Publisher
	limiter Limiter
	caps    Caps
	origin  string
	now     func() time.Time
}

// New returns a projects controller.
func New(p Params) Controller {
	c := &controller{repo: p.Repository, ids: p.IDGen, pubsub: p.PubSub, limiter: p.Limiter, caps: p.Caps,
		origin: strings.TrimRight(p.Origin, "/"), now: p.Now}
	if c.now == nil {
		c.now = func() time.Time { return time.Now().UTC() }
	}
	return c
}

func invalid(msg string) error {
	return &entity.TeamError{Kind: entity.TeamInvalid, Message: msg}
}

// errOff refuses every project request while the admin has turned projects
// off.
var errOff = &entity.TeamError{Kind: entity.TeamForbidden, Message: "projects are turned off on this server"}

// enabled refuses a request while projects are off.
func (c *controller) enabled() error {
	if !c.caps.Enabled {
		return errOff
	}
	return nil
}

// fromRepo turns the repository's refusals into the person's errors.
func fromRepo(err error) error {
	var vc *base.TeamVersionConflict
	if errors.As(err, &vc) {
		return &entity.TeamVersionError{Version: vc.Current, Of: vc.Of}
	}
	var cr *projectrepo.ProjectCapReached
	if errors.As(err, &cr) {
		return &entity.TeamError{Kind: entity.TeamThrottled, Message: capMessage(cr)}
	}
	switch {
	case errors.Is(err, projectrepo.ErrNoIssueKey):
		return invalid("set the team's issue key first: 3 capital letters, like ENG")
	case errors.Is(err, base.ErrIssueKeySet):
		return &entity.TeamError{Kind: entity.TeamConflict, Message: "the team's issue key is set already and never changes"}
	case errors.Is(err, projectrepo.ErrLeadNotMember):
		return invalid("a project's lead is a member of the team")
	case errors.Is(err, projectrepo.ErrProjectLinkExists):
		return &entity.TeamError{Kind: entity.TeamConflict, Message: "the project has this link already"}
	case errors.Is(err, projectrepo.ErrWorkspaceTasksHidden):
		return invalid("share the workspace with the team, with its tasks visible, before adding it to a project")
	case errors.Is(err, projectrepo.ErrProjectWorkspaceInUse):
		return &entity.TeamError{Kind: entity.TeamConflict, Message: "a task in the workspace works on one of the project's issues: unlink it from the issue first"}
	}
	return err
}

// capMessage says which cap a change reached, and what frees room.
func capMessage(cr *projectrepo.ProjectCapReached) string {
	switch cr.Cap {
	case projectrepo.CapProjects:
		return "this team has reached its limit of " + limitOf(cr.Limit, "projects") + ": delete one first"
	case projectrepo.CapActiveProjects:
		return "this team has reached its limit of " + limitOf(cr.Limit, "active projects") + ": complete or archive one first"
	case projectrepo.CapProjectMilestones:
		return "this project has reached its limit of " + limitOf(cr.Limit, "milestones") + ": delete one first"
	case projectrepo.CapProjectLinks:
		return "this project has reached its limit of " + limitOf(cr.Limit, "links") + ": remove one first"
	}
	return "this project has reached its limit of " + limitOf(cr.Limit, "workspaces") + ": take one off it first"
}

// limitOf is a cap and what it counts, as said in a refusal: "1 link", not "1 links".
func limitOf(n int64, plural string) string {
	if n == 1 {
		return "1 " + strings.TrimSuffix(plural, "s")
	}
	return itoa(n) + " " + plural
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }

// emit publishes a change: the team's members are told on their account
// stream, and telemetry counts it. A change naming no project is the team's.
func (c *controller) emit(ctx context.Context, action entity.Action, userID, teamID, projectID, workspaceID int64) {
	if c.pubsub == nil {
		return
	}
	actor, origin := entity.ActorHuman, entity.GetOrigin(ctx)
	if origin == entity.OriginMCP {
		actor = entity.ActorAgent
	}
	if origin == entity.OriginInvalid {
		origin = entity.OriginAPI
	}
	resource, id := entity.ResourceTeamProject, projectID
	if projectID == 0 {
		resource, id = entity.ResourceTeam, teamID
	}
	_, _ = c.pubsub.Publish(ctx, pubsub.PublishRequest{PubSubID: entity.PubSubTopicCRUD, Event: entity.CRUDEvent{
		Action: action, UserID: userID, WorkspaceID: workspaceID, TeamID: teamID, ResourceType: resource,
		ResourceID: id, Actor: actor, Origin: origin,
	}})
}

// oneLine is s trimmed, refused unless it is at most max characters on one
// line; empty is refused when required.
func oneLine(what, s string, max int, required bool) (string, error) {
	s = strings.TrimSpace(s)
	if (required && s == "") || utf8.RuneCountInString(s) > max || strings.IndexFunc(s, unicode.IsControl) >= 0 {
		if required {
			return "", invalid("a " + what + " is 1 to " + itoa(int64(max)) + " characters on one line")
		}
		return "", invalid("a " + what + " is at most " + itoa(int64(max)) + " characters on one line")
	}
	return s, nil
}

// day is a calendar day as stored; "" clears it.
func day(what string, d projectentity.Day) (*time.Time, error) {
	if d == "" {
		return nil, nil
	}
	t := projectmapper.FromDayEntityToModel(d)
	if t == nil {
		return nil, invalid("a " + what + " is a calendar day, like 2027-01-15")
	}
	return t, nil
}

// checkDescription refuses a description over 64 KiB, or holding a NUL,
// which Postgres cannot store as text.
func checkDescription(d string) error {
	if len(d) > maxDescription {
		return invalid("a description is at most 64 KiB")
	}
	if strings.ContainsRune(d, 0) {
		return invalid("a description cannot hold a NUL character")
	}
	return nil
}

// columns are the project columns the fields set, checked.
func projectColumns(f projectentity.ProjectFields) (map[string]any, error) {
	set := map[string]any{}
	if f.Name != nil {
		name, err := oneLine("project name", *f.Name, maxName, true)
		if err != nil {
			return nil, err
		}
		set["name"], set["name_key"] = name, strings.ToLower(name)
	}
	if f.Summary != nil {
		s, err := oneLine("summary", *f.Summary, maxSummary, false)
		if err != nil {
			return nil, err
		}
		set["summary"] = s
	}
	if f.Description != nil {
		if err := checkDescription(*f.Description); err != nil {
			return nil, err
		}
		set["description"] = *f.Description
	}
	if f.Icon != nil {
		s, err := oneLine("icon", *f.Icon, maxIcon, false)
		if err != nil {
			return nil, err
		}
		set["icon"] = s
	}
	if f.Color != nil {
		col, ok := projectentity.ParseProjectColor(*f.Color)
		if !ok {
			return nil, invalid("a project's colour is gray, blue, purple, pink, red or sky")
		}
		set["color"] = projectmapper.FromProjectColorEntityToModel(col)
	}
	if f.Status != nil {
		st := projectentity.ParseProjectStatus(*f.Status)
		if st == projectentity.ProjectStatusUnknown {
			return nil, invalid("a project's status is backlog, notstarted, ongoing, blocked, completed, rejected or archived")
		}
		set["status"] = projectmapper.FromProjectStatusEntityToModel(st)
	}
	if f.Priority != nil {
		p, ok := projectentity.ParseIssuePriority(*f.Priority)
		if !ok {
			return nil, invalid("a priority is none, urgent, high, medium or low")
		}
		set["priority"] = projectmapper.FromIssuePriorityEntityToModel(p)
	}
	if f.LeadUserID != nil {
		set["lead_user_id"] = *f.LeadUserID
	}
	for col, d := range map[string]*projectentity.Day{"start_date": f.StartDate, "target_date": f.TargetDate} {
		if d == nil {
			continue
		}
		t, err := day(strings.ReplaceAll(col, "_", " "), *d)
		if err != nil {
			return nil, err
		}
		set[col] = t
	}
	if f.SortOrder != nil {
		set["sort_order"] = *f.SortOrder
	}
	return set, nil
}

func projectEntity(r projectrepo.ProjectRow) projectentity.Project {
	return projectmapper.FromProjectModelToProjectEntity(r.Project, r.LeadName, r.LeadPicture, r.CreatorName, r.CreatorPicture)
}

// maxWorking is how many of the people working on a project its row shows.
const maxWorking = 3

// withIssues fills in what the projects' rows show of their issues: the
// count of each status, progress (completed out of all but rejected), and
// the people working on them now, the latest active first.
func (c *controller) withIssues(ctx context.Context, ps []projectentity.Project) error {
	ids := make([]int64, len(ps))
	at := make(map[int64]int, len(ps))
	for i := range ps {
		ids[i], at[ps[i].ID] = ps[i].ID, i
		ps[i].Counts = map[projectentity.IssueStatus]int64{}
		ps[i].Working = projectentity.ProjectPeople{People: []entity.TeamOwner{}}
	}
	counts, err := c.repo.ProjectIssueCounts(ctx, ids)
	if err != nil {
		return err
	}
	for _, n := range counts {
		p := &ps[at[n.ProjectID]]
		st := projectmapper.FromIssueStatusModelToEntity(n.Status)
		p.Counts[st] += n.N
		switch st {
		case projectentity.IssueStatusRejected:
			p.Progress.Rejected += n.N
			continue
		case projectentity.IssueStatusCompleted:
			p.Progress.Completed += n.N
		}
		p.Progress.Total += n.N
	}
	workers, err := c.repo.ProjectWorkers(ctx, ids)
	if err != nil {
		return err
	}
	for _, w := range workers {
		p := &ps[at[w.ProjectID]]
		if p.Working.Total++; p.Working.Total <= maxWorking {
			p.Working.People = append(p.Working.People, entity.TeamOwner{UserID: w.UserID, Name: w.Name, Picture: w.Picture})
		}
	}
	return nil
}

func (c *controller) projectCaps() projectentity.ProjectCaps {
	return projectentity.ProjectCaps{
		MaxMilestones: int64(c.caps.MaxMilestonesPerProject), MaxLinks: int64(c.caps.MaxLinksPerProject),
		MaxWorkspaces: int64(c.caps.MaxWorkspacesPerProject), MaxIssues: int64(c.caps.MaxIssuesPerProject),
		MaxLinksPerIssue: int64(c.caps.MaxLinksPerIssue), MaxBlockersPerIssue: int64(c.caps.MaxBlockersPerIssue),
	}
}

func (c *controller) SearchProjects(ctx context.Context, req projectentity.SearchProjectsRequest) (projectentity.ProjectPage, error) {
	if err := c.enabled(); err != nil {
		return projectentity.ProjectPage{}, err
	}
	if _, err := c.repo.GetTeamMember(ctx, req.TeamID, req.UserID); err != nil {
		return projectentity.ProjectPage{}, err
	}
	statuses := req.Statuses
	if len(statuses) == 0 {
		// Archived projects show only when asked for.
		statuses = []projectentity.ProjectStatus{projectentity.ProjectStatusBacklog, projectentity.ProjectStatusNotStarted, projectentity.ProjectStatusOngoing,
			projectentity.ProjectStatusBlocked, projectentity.ProjectStatusCompleted, projectentity.ProjectStatusRejected}
	}
	limit := req.Limit
	if limit <= 0 {
		limit = DefaultLimit
	}
	limit = min(limit, MaxLimit)
	rows, err := c.repo.SearchProjects(ctx, projectrepo.ProjectFilter{
		TeamID: req.TeamID, NameKey: strings.ToLower(strings.TrimSpace(req.Q)),
		Statuses: projectmapper.FromProjectStatusEntitiesToModels(statuses), Limit: limit + 1, After: req.Cursor,
	})
	if err != nil {
		return projectentity.ProjectPage{}, err
	}
	all, active, err := c.repo.CountTeamProjects(ctx, req.TeamID)
	if err != nil {
		return projectentity.ProjectPage{}, err
	}
	out := projectentity.ProjectPage{Projects: []projectentity.Project{}, Caps: projectentity.ProjectTeamCaps{
		MaxProjects: int64(c.caps.MaxProjectsPerTeam), MaxActiveProjects: int64(c.caps.MaxActiveProjectsPerTeam),
		ProjectCount: all, ActiveProjectCount: active,
	}}
	if len(rows) > limit {
		rows = rows[:limit]
		out.NextCursor = rows[limit-1].ID
	}
	for _, r := range rows {
		p := projectEntity(r)
		p.Description = ""
		out.Projects = append(out.Projects, p)
	}
	if err := c.withIssues(ctx, out.Projects); err != nil {
		return projectentity.ProjectPage{}, err
	}
	return out, nil
}

// detail is a project with its milestones, links and workspaces.
func (c *controller) detail(ctx context.Context, r projectrepo.ProjectRow) (projectentity.ProjectDetail, error) {
	out := projectentity.ProjectDetail{Project: projectEntity(r), Caps: c.projectCaps(),
		Milestones: []projectentity.ProjectMilestone{}, Links: []projectentity.ProjectLink{}, Workspaces: []projectentity.ProjectWorkspace{}}
	one := []projectentity.Project{out.Project}
	if err := c.withIssues(ctx, one); err != nil {
		return projectentity.ProjectDetail{}, err
	}
	out.Project = one[0]
	ms, err := c.repo.ListProjectMilestones(ctx, r.ID)
	if err != nil {
		return projectentity.ProjectDetail{}, err
	}
	for _, m := range ms {
		out.Milestones = append(out.Milestones, projectmapper.FromProjectMilestoneModelToEntity(m))
	}
	links, err := c.repo.ListProjectLinks(ctx, r.ID, c.now())
	if err != nil {
		return projectentity.ProjectDetail{}, err
	}
	for _, l := range links {
		out.Links = append(out.Links, projectmapper.FromProjectLinkModelToEntity(l.ProjectLink, l.AdderName, l.AdderPicture))
	}
	ws, err := c.repo.ListProjectWorkspaces(ctx, r.ID)
	if err != nil {
		return projectentity.ProjectDetail{}, err
	}
	for _, w := range ws {
		out.Workspaces = append(out.Workspaces, projectmapper.FromProjectWorkspaceModelToEntity(w.ProjectWorkspace, w.Name, w.TeamWorkspaceID, w.SharedName, w.OwnerName, w.OwnerPicture))
	}
	return out, nil
}

func (c *controller) GetProject(ctx context.Context, ref projectentity.ProjectRef) (projectentity.ProjectDetail, error) {
	if err := c.enabled(); err != nil {
		return projectentity.ProjectDetail{}, err
	}
	r, err := c.repo.GetProject(ctx, ref.UserID, ref.TeamID, ref.ProjectID)
	if err != nil {
		return projectentity.ProjectDetail{}, err
	}
	return c.detail(ctx, r)
}

// validKey is a team's issue key: exactly 3 capital letters.
func validKey(k string) bool {
	if len(k) != 3 {
		return false
	}
	for _, r := range k {
		if r < 'A' || r > 'Z' {
			return false
		}
	}
	return true
}

func (c *controller) CreateProject(ctx context.Context, req projectentity.CreateProjectRequest) (projectentity.ProjectDetail, error) {
	if err := c.enabled(); err != nil {
		return projectentity.ProjectDetail{}, err
	}
	if req.Fields.Name == nil {
		return projectentity.ProjectDetail{}, invalid("a project needs a name")
	}
	if req.IssueKey != "" && !validKey(req.IssueKey) {
		return projectentity.ProjectDetail{}, invalid("an issue key is exactly 3 capital letters, like ENG")
	}
	if req.IssueKey != "" && req.TeamVersion < 1 {
		return projectentity.ProjectDetail{}, invalid("setting the team's issue key needs the team's version")
	}
	set, err := projectColumns(req.Fields)
	if err != nil {
		return projectentity.ProjectDetail{}, err
	}
	if c.limiter != nil && !c.limiter.AllowProject(req.UserID) {
		return projectentity.ProjectDetail{}, &entity.TeamError{Kind: entity.TeamThrottled, Message: "too many projects created at once: wait a minute and try again"}
	}
	now := c.now()
	p := projectmodel.Project{
		ID: c.ids.NextID(), TeamID: req.TeamID, Status: projectmodel.ProjectStatusBacklog,
		CreatedByUserID: req.UserID, CreatedByWorkspaceID: entity.GetAgentWorkspace(ctx), CreatedAt: now, UpdatedAt: now,
	}
	applyProjectColumns(&p, set)
	act := model.TeamManagementActivity{ID: c.ids.NextID(), CreatedAt: now}
	var row projectrepo.ProjectRow
	var next int64
	if req.WorkspaceID != 0 {
		pw := projectmodel.ProjectWorkspace{ID: c.ids.NextID(), WorkspaceID: req.WorkspaceID, CreatedAt: now}
		row, next, err = c.repo.CreateProjectWithWorkspace(ctx, p, req.IssueKey, req.TeamVersion, act,
			int64(c.caps.MaxProjectsPerTeam), int64(c.caps.MaxActiveProjectsPerTeam), pw, int64(c.caps.MaxWorkspacesPerProject))
	} else {
		row, next, err = c.repo.CreateProject(ctx, p, req.IssueKey, req.TeamVersion, act,
			int64(c.caps.MaxProjectsPerTeam), int64(c.caps.MaxActiveProjectsPerTeam))
	}
	if err != nil {
		return projectentity.ProjectDetail{}, fromRepo(err)
	}
	if next != 0 {
		c.emit(ctx, entity.ActionTeamIssueKeySet, req.UserID, req.TeamID, 0, 0)
	}
	c.emit(ctx, entity.ActionProjectCreate, req.UserID, req.TeamID, p.ID, 0)
	out, err := c.detail(ctx, row)
	if err != nil {
		return projectentity.ProjectDetail{}, err
	}
	// The workspace put on it, a fork's parent for a fork, as AddWorkspace
	// names the stored one.
	for _, w := range out.Workspaces {
		c.emit(ctx, entity.ActionProjectWorkspaceAdd, req.UserID, req.TeamID, p.ID, w.WorkspaceID)
	}
	out.TeamVersion = next
	return out, nil
}

// applyProjectColumns writes checked columns into a new project.
func applyProjectColumns(p *projectmodel.Project, set map[string]any) {
	for k, v := range set {
		switch k {
		case "name":
			p.Name = v.(string)
		case "name_key":
			p.NameKey = v.(string)
		case "summary":
			p.Summary = v.(string)
		case "description":
			p.Description = v.(string)
		case "icon":
			p.Icon = v.(string)
		case "color":
			p.Color = v.(projectmodel.ProjectColor)
		case "status":
			p.Status = v.(projectmodel.ProjectStatus)
		case "priority":
			p.Priority = v.(projectmodel.IssuePriority)
		case "lead_user_id":
			p.LeadUserID = v.(int64)
		case "start_date":
			p.StartDate = v.(*time.Time)
		case "target_date":
			p.TargetDate = v.(*time.Time)
		}
	}
}

func change(ref projectentity.ProjectRef, at time.Time) projectrepo.ProjectChange {
	return projectrepo.ProjectChange{TeamID: ref.TeamID, UserID: ref.UserID, ProjectID: ref.ProjectID, ID: ref.ID, Version: ref.Version, At: at}
}

func (c *controller) UpdateProject(ctx context.Context, req projectentity.UpdateProjectRequest) (projectentity.Project, error) {
	if err := c.enabled(); err != nil {
		return projectentity.Project{}, err
	}
	if req.Version < 1 {
		return projectentity.Project{}, invalid("a change sends the project's version it was made from")
	}
	set, err := projectColumns(req.Fields)
	if err != nil {
		return projectentity.Project{}, err
	}
	if len(set) == 0 {
		return projectentity.Project{}, invalid("the change sets nothing")
	}
	ref := projectentity.ProjectRef{UserID: req.UserID, TeamID: req.TeamID, ProjectID: req.ProjectID, Version: req.Version}
	row, err := c.repo.UpdateProject(ctx, change(ref, c.now()), set, int64(c.caps.MaxActiveProjectsPerTeam))
	if err != nil {
		return projectentity.Project{}, fromRepo(err)
	}
	c.emit(ctx, entity.ActionProjectUpdate, req.UserID, req.TeamID, req.ProjectID, 0)
	out := []projectentity.Project{projectEntity(row)}
	if err := c.withIssues(ctx, out); err != nil {
		return projectentity.Project{}, err
	}
	return out[0], nil
}

func (c *controller) DeleteProject(ctx context.Context, ref projectentity.ProjectRef) error {
	if err := c.enabled(); err != nil {
		return err
	}
	if ref.Version < 1 {
		return invalid("a delete sends the project's version it was made from")
	}
	tctx, touched := projectrepo.WithTouchedIssues(ctx)
	if err := c.repo.DeleteProject(tctx, change(ref, c.now())); err != nil {
		return fromRepo(err)
	}
	c.emit(ctx, entity.ActionProjectDelete, ref.UserID, ref.TeamID, ref.ProjectID, 0)
	// Issues of other projects that waited on its issues, or that its issues
	// waited on, lost them.
	c.syncIssues(ctx, ref, touched.IDs())
	return nil
}

// milestoneColumns are the milestone columns the fields set, checked.
func milestoneColumns(f projectentity.MilestoneFields) (map[string]any, error) {
	set := map[string]any{}
	if f.Name != nil {
		name, err := oneLine("milestone name", *f.Name, maxName, true)
		if err != nil {
			return nil, err
		}
		set["name"] = name
	}
	if f.Description != nil {
		if err := checkDescription(*f.Description); err != nil {
			return nil, err
		}
		set["description"] = *f.Description
	}
	if f.TargetDate != nil {
		t, err := day("target date", *f.TargetDate)
		if err != nil {
			return nil, err
		}
		set["target_date"] = t
	}
	if f.SortOrder != nil {
		set["sort_order"] = *f.SortOrder
	}
	return set, nil
}

func (c *controller) CreateMilestone(ctx context.Context, ref projectentity.ProjectRef, f projectentity.MilestoneFields) (projectentity.ProjectMilestone, error) {
	if err := c.enabled(); err != nil {
		return projectentity.ProjectMilestone{}, err
	}
	if f.Name == nil {
		return projectentity.ProjectMilestone{}, invalid("a milestone needs a name")
	}
	set, err := milestoneColumns(f)
	if err != nil {
		return projectentity.ProjectMilestone{}, err
	}
	now := c.now()
	m := projectmodel.ProjectMilestone{ID: c.ids.NextID(), TeamID: ref.TeamID, ProjectID: ref.ProjectID, Name: set["name"].(string), CreatedAt: now, UpdatedAt: now}
	if d, ok := set["description"].(string); ok {
		m.Description = d
	}
	if t, ok := set["target_date"].(*time.Time); ok {
		m.TargetDate = t
	}
	m, err = c.repo.CreateProjectMilestone(ctx, m, ref.UserID, int64(c.caps.MaxMilestonesPerProject))
	if err != nil {
		return projectentity.ProjectMilestone{}, fromRepo(err)
	}
	c.emit(ctx, entity.ActionProjectMilestoneCreate, ref.UserID, ref.TeamID, ref.ProjectID, 0)
	return projectmapper.FromProjectMilestoneModelToEntity(m), nil
}

func (c *controller) UpdateMilestone(ctx context.Context, ref projectentity.ProjectRef, f projectentity.MilestoneFields) (projectentity.ProjectMilestone, error) {
	if err := c.enabled(); err != nil {
		return projectentity.ProjectMilestone{}, err
	}
	if ref.Version < 1 {
		return projectentity.ProjectMilestone{}, invalid("a change sends the milestone's version it was made from")
	}
	set, err := milestoneColumns(f)
	if err != nil {
		return projectentity.ProjectMilestone{}, err
	}
	if len(set) == 0 {
		return projectentity.ProjectMilestone{}, invalid("the change sets nothing")
	}
	m, err := c.repo.UpdateProjectMilestone(ctx, change(ref, c.now()), set)
	if err != nil {
		return projectentity.ProjectMilestone{}, fromRepo(err)
	}
	c.emit(ctx, entity.ActionProjectMilestoneUpdate, ref.UserID, ref.TeamID, ref.ProjectID, 0)
	return projectmapper.FromProjectMilestoneModelToEntity(m), nil
}

func (c *controller) DeleteMilestone(ctx context.Context, ref projectentity.ProjectRef) error {
	if err := c.enabled(); err != nil {
		return err
	}
	if ref.Version < 1 {
		return invalid("a delete sends the milestone's version it was made from")
	}
	tctx, touched := projectrepo.WithTouchedIssues(ctx)
	if err := c.repo.DeleteProjectMilestone(tctx, change(ref, c.now())); err != nil {
		return fromRepo(err)
	}
	c.emit(ctx, entity.ActionProjectMilestoneDelete, ref.UserID, ref.TeamID, ref.ProjectID, 0)
	// Its issues lost it.
	c.syncIssues(ctx, ref, touched.IDs())
	return nil
}

// syncIssues tells the team the issues changed, so their pages read them
// again. Not counted by telemetry.
func (c *controller) syncIssues(ctx context.Context, ref projectentity.ProjectRef, ids []int64) {
	if c.pubsub == nil {
		return
	}
	for _, id := range ids {
		_, _ = c.pubsub.Publish(ctx, pubsub.PublishRequest{PubSubID: entity.PubSubTopicCRUD, Event: entity.CRUDEvent{
			Action: entity.ActionIssueSync, UserID: ref.UserID, TeamID: ref.TeamID, ResourceType: entity.ResourceTeamIssue,
			ResourceID: id, Actor: entity.ActorHuman, Origin: entity.OriginAPI,
		}})
	}
}

// cut is s at most n characters.
func cut(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n])
}

// oneLineTitle is a link's title on one line: every run of spaces and
// control characters is one space.
func oneLineTitle(s string) string {
	return strings.Join(strings.FieldsFunc(s, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }), " ")
}

// linkModel is the link a request adds: a Pano doc, by its id or by its
// link on this server, or a URL, classified as the Links panel does.
func (c *controller) linkModel(req projectentity.AddProjectLinkRequest) (projectmodel.ProjectLink, error) {
	l := projectmodel.ProjectLink{ID: c.ids.NextID(), TeamID: req.Ref.TeamID, ProjectID: req.Ref.ProjectID, UserID: req.Ref.UserID,
		Title: cut(oneLineTitle(req.Title), maxTitle)}
	docID := req.DocID
	switch {
	case (req.URL == "") == (docID == 0):
		return l, invalid("a link is a Pano doc or a URL")
	case req.URL != "":
		if !linkclass.Valid(req.URL) {
			return l, invalid("a link is an http or https URL of at most 2048 characters")
		}
		found, _ := linkclass.Classify(req.URL, req.Title, c.origin)
		if found.Kind != linkclass.KindPano {
			l.Kind, l.Provider = projectmapper.FromLinkClassKindToLinkKindModel(found.Kind), projectmapper.FromLinkClassProviderToLinkProviderModel(found.Provider)
			l.URL, l.KeyHash = req.URL, linkclass.KeyHash(found.Key)
			if l.Title == "" {
				l.Title = cut(found.Label, maxTitle)
			}
			return l, nil
		}
		// A link to one of this server's Pano docs links the doc.
		if docID = monoflake.IDFromBase62(found.ID).Int64(); docID <= 0 {
			return l, invalid("the link names no Pano doc")
		}
	}
	l.Kind, l.Provider, l.TargetID = projectmodel.LinkKindPano, projectmodel.LinkProviderAgentRQ, docID
	l.KeyHash = linkclass.KeyHash(monoflake.ID(docID).String())
	return l, nil
}

func (c *controller) AddLink(ctx context.Context, req projectentity.AddProjectLinkRequest) (projectentity.ProjectLink, error) {
	if err := c.enabled(); err != nil {
		return projectentity.ProjectLink{}, err
	}
	l, err := c.linkModel(req)
	if err != nil {
		return projectentity.ProjectLink{}, err
	}
	now := c.now()
	l.CreatedAt, l.ByWorkspaceID = now, entity.GetAgentWorkspace(ctx)
	share := model.PanoDocShare{ID: c.ids.NextID(), CreatedAt: now}
	act := model.TeamManagementActivity{ID: c.ids.NextID(), CreatedAt: now}
	row, shared, err := c.repo.AddProjectLink(ctx, l, int64(c.caps.MaxLinksPerProject), share, act, now)
	if err != nil {
		return projectentity.ProjectLink{}, fromRepo(err)
	}
	if shared {
		c.emit(ctx, entity.ActionPanoShare, req.Ref.UserID, req.Ref.TeamID, 0, 0)
	}
	c.emit(ctx, entity.ActionProjectLinkAdd, req.Ref.UserID, req.Ref.TeamID, req.Ref.ProjectID, 0)
	return projectmapper.FromProjectLinkModelToEntity(row.ProjectLink, row.AdderName, row.AdderPicture), nil
}

func (c *controller) RemoveLink(ctx context.Context, ref projectentity.ProjectRef) error {
	if err := c.enabled(); err != nil {
		return err
	}
	if err := c.repo.RemoveProjectLink(ctx, change(ref, c.now())); err != nil {
		return err
	}
	c.emit(ctx, entity.ActionProjectLinkRemove, ref.UserID, ref.TeamID, ref.ProjectID, 0)
	return nil
}

func (c *controller) AddWorkspace(ctx context.Context, ref projectentity.ProjectRef) (projectentity.ProjectWorkspace, error) {
	if err := c.enabled(); err != nil {
		return projectentity.ProjectWorkspace{}, err
	}
	id := c.ids.NextID()
	row, err := c.repo.AddProjectWorkspace(ctx, projectmodel.ProjectWorkspace{
		ID: id, TeamID: ref.TeamID, ProjectID: ref.ProjectID, WorkspaceID: ref.ID, UserID: ref.UserID, CreatedAt: c.now(),
	}, int64(c.caps.MaxWorkspacesPerProject))
	if err != nil {
		return projectentity.ProjectWorkspace{}, fromRepo(err)
	}
	if row.ID == id {
		// Not when it was on the project already: nothing changed.
		c.emit(ctx, entity.ActionProjectWorkspaceAdd, ref.UserID, ref.TeamID, ref.ProjectID, row.WorkspaceID)
	}
	return projectmapper.FromProjectWorkspaceModelToEntity(row.ProjectWorkspace, row.Name, row.TeamWorkspaceID, row.SharedName, row.OwnerName, row.OwnerPicture), nil
}

func (c *controller) RemoveWorkspace(ctx context.Context, ref projectentity.ProjectRef) error {
	if err := c.enabled(); err != nil {
		return err
	}
	if err := c.repo.RemoveProjectWorkspace(ctx, change(ref, c.now())); err != nil {
		return fromRepo(err)
	}
	c.emit(ctx, entity.ActionProjectWorkspaceRemove, ref.UserID, ref.TeamID, ref.ProjectID, ref.ID)
	return nil
}

func (c *controller) WorkspaceProjects(ctx context.Context, userID, workspaceID int64, milestones bool) ([]projectentity.WorkspaceProject, error) {
	if err := c.enabled(); err != nil {
		return nil, err
	}
	rows, err := c.repo.ListWorkspaceProjects(ctx, workspaceID, userID)
	if err != nil {
		return nil, err
	}
	readable := map[int64]bool{}
	out := []projectentity.WorkspaceProject{}
	for _, r := range rows {
		ok, seen := readable[r.TeamID]
		if !seen {
			if ok, err = c.repo.CanReadTasksInTeam(ctx, userID, r.TeamID, workspaceID); err != nil {
				return nil, err
			}
			readable[r.TeamID] = ok
		}
		if !ok {
			continue
		}
		wp := projectentity.WorkspaceProject{Project: projectEntity(projectrepo.ProjectRow{Project: r.Project}), TeamKey: r.TeamKey}
		if milestones {
			ms, err := c.repo.ListProjectMilestones(ctx, r.ID)
			if err != nil {
				return nil, err
			}
			wp.Milestones = make([]projectentity.ProjectMilestone, len(ms))
			for i, m := range ms {
				wp.Milestones[i] = projectmapper.FromProjectMilestoneModelToEntity(m)
			}
		}
		out = append(out, wp)
	}
	return out, nil
}
