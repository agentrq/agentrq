// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Package issue runs a team's issues: their numbers, sub-issues, history,
// and the tasks that work on them. The rules (docs/agents/projects.md):
//
//   - An issue belongs to a team's project, and every member does everything
//     to it; a team or an issue the caller cannot see is base.ErrNotFound.
//   - Its identifier, the team's key and its number (ENG-42), never changes,
//     not even when it moves to another project.
//   - It follows its task: status, worker and agent come from the task that
//     works on it, in the transaction that changed the task. While one is
//     open its status is not set by hand, and no other task starts on it.
//   - A task works on an issue from its creation ("work on it") and never by
//     linking an existing one; any member can unlink one.
//   - Every write names the version it read, as projects' do.
package issue

import (
	"context"
	"errors"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/mustafaturan/monoflake"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	mapper "github.com/agentrq/agentrq/backend/internal/mapper/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/agentrq/agentrq/backend/internal/service/idgen"
	"github.com/agentrq/agentrq/backend/internal/service/linkclass"
	"github.com/agentrq/agentrq/backend/internal/service/pubsub"
)

// Limits on an issue's text, in characters (a description in bytes), and on
// a page.
const (
	maxTitle       = 255
	maxDescription = 64 << 10
	// DefaultLimit and MaxLimit are a search or history page's size.
	DefaultLimit = 20
	MaxLimit     = 50
)

// Controller runs a team's issues for one of its members.
type Controller interface {
	SearchIssues(ctx context.Context, req entity.SearchIssuesRequest) (entity.IssuePage, error)
	// GetIssue reads an issue by its id, or by its identifier (Key, Number).
	GetIssue(ctx context.Context, ref entity.IssueRef) (entity.IssueDetail, error)
	CreateIssue(ctx context.Context, req entity.CreateIssueRequest) (entity.IssueDetail, error)
	UpdateIssue(ctx context.Context, req entity.UpdateIssueRequest) (entity.Issue, error)
	DeleteIssue(ctx context.Context, ref entity.IssueRef) error
	// WorkOnIssue starts a task on the issue in one of the caller's
	// workspaces.
	WorkOnIssue(ctx context.Context, req entity.WorkOnIssueRequest) (entity.WorkOnIssueResponse, error)
	// UnlinkTask takes the task ref.ID off the issue.
	UnlinkTask(ctx context.Context, ref entity.IssueRef) error
	// ListHistory is a page of the issue's history, oldest first.
	ListHistory(ctx context.Context, ref entity.IssueRef) (entity.IssueActivityPage, error)
	// AddLink adds a Pano doc or a URL to the issue, by hand.
	AddLink(ctx context.Context, req entity.AddIssueLinkRequest) (entity.IssueLink, error)
	// RemoveLink hides the link ref.ID for good: the next mention of it
	// does not bring it back.
	RemoveLink(ctx context.Context, ref entity.IssueRef) error
	// AddBlocker makes the issue wait on another of its team, and answers
	// the issue; RemoveBlocker stops it waiting.
	AddBlocker(ctx context.Context, req entity.IssueBlockerRequest) (entity.IssueDetail, error)
	RemoveBlocker(ctx context.Context, req entity.IssueBlockerRequest) (entity.IssueDetail, error)
	Triggers
}

// Repository is what the controller reads and writes.
type Repository interface {
	GetTeamMember(ctx context.Context, teamID, userID int64) (model.TeamMember, error)
	CreateIssue(ctx context.Context, iss model.Issue, maxIssues int64) (base.IssueRow, error)
	CreateTriggeredIssue(ctx context.Context, iss model.Issue, maxIssues int64) (base.IssueRow, error)
	ListEventIssues(ctx context.Context, userID, eventID int64) ([]base.IssueRow, error)
	GetIssue(ctx context.Context, userID, teamID, issueID int64) (base.IssueRow, error)
	GetIssueByNumber(ctx context.Context, userID, teamID, number int64) (base.IssueRow, error)
	SearchIssues(ctx context.Context, f base.IssueFilter) ([]base.IssueRow, error)
	CountSubIssues(ctx context.Context, parentIDs []int64) ([]base.SubIssueCount, error)
	ListIssueTasks(ctx context.Context, issueID int64) ([]base.IssueTaskRow, error)
	ListIssueActivities(ctx context.Context, issueID int64, limit int, after int64) ([]base.IssueActivityRow, error)
	UpdateIssue(ctx context.Context, ch base.IssueChange, u base.IssueUpdate, maxIssues int64) (base.IssueRow, error)
	DeleteIssue(ctx context.Context, ch base.IssueChange) error
	UnlinkIssueTask(ctx context.Context, ch base.IssueChange, taskID int64) error
	TeamWorkspaceInfo(ctx context.Context, workspaceID int64) (base.TeamWorkspaceRow, error)
	ListIssueLinks(ctx context.Context, issueID int64, now time.Time) ([]base.IssueLinkRow, error)
	AddIssueLink(ctx context.Context, l model.IssueLink, max int64, share model.PanoDocShare, shareAct model.TeamManagementActivity, now time.Time) (base.IssueLinkRow, bool, error)
	RemoveIssueLink(ctx context.Context, ch base.IssueChange, linkID int64) error
	AddIssueBlocker(ctx context.Context, ch base.IssueChange, blockerID, max int64) error
	RemoveIssueBlocker(ctx context.Context, ch base.IssueChange, blockerID int64) error
	ListIssueBlockers(ctx context.Context, issueID int64) ([]base.IssueBlockerRow, []base.IssueBlockerRow, error)
	CountOpenBlockers(ctx context.Context, issueIDs []int64) ([]base.OpenBlockerCount, error)
}

// Tasks creates the task that works on an issue, as any task is created:
// the task limit, the workspace's checks and its defaults.
type Tasks interface {
	CreateTask(ctx context.Context, req entity.CreateTaskRequest) (*entity.CreateTaskResponse, error)
}

// Limiter holds back an account creating issues too fast.
type Limiter interface {
	AllowIssue(userID int64) bool
}

// Publisher carries the events and telemetry of each change.
type Publisher interface {
	Publish(ctx context.Context, req pubsub.PublishRequest) (*pubsub.PublishResponse, error)
}

// Caps are the admin's settings that issues meet: Enabled off turns
// projects, and so issues, off; each cap's 0 is no cap.
type Caps struct {
	Enabled                 bool
	MaxIssuesPerProject     int
	MaxWorkspacesPerProject int
	MaxLinksPerIssue        int
	MaxBlockersPerIssue     int
}

// Params are a controller's dependencies.
type Params struct {
	Repository Repository
	// Agents names the agents the rows record; nil leaves the rows' names.
	Agents  Agents
	Tasks   Tasks
	IDGen   idgen.Service
	PubSub  Publisher
	Limiter Limiter
	Caps    Caps
	// Origin is this server's, which a task's link to its issue names.
	Origin string
	// Now is the clock; nil is time.Now in UTC.
	Now func() time.Time
}

type controller struct {
	repo    Repository
	tasks   Tasks
	ids     idgen.Service
	pubsub  Publisher
	limiter Limiter
	caps    Caps
	origin  string
	now     func() time.Time
}

// New returns an issues controller.
func New(p Params) Controller {
	c := &controller{repo: p.Repository, tasks: p.Tasks, ids: p.IDGen, pubsub: p.PubSub, limiter: p.Limiter, caps: p.Caps,
		origin: strings.TrimRight(p.Origin, "/"), now: p.Now}
	if c.now == nil {
		c.now = func() time.Time { return time.Now().UTC() }
	}
	if p.Agents != nil {
		c.repo = namedRepository{Repository: p.Repository, agents: p.Agents}
	}
	return c
}

func invalid(msg string) error {
	return &entity.TeamError{Kind: entity.TeamInvalid, Message: msg}
}

func conflict(msg string) error {
	return &entity.TeamError{Kind: entity.TeamConflict, Message: msg}
}

// errOff refuses every issue request while the admin has turned projects
// off.
var errOff = &entity.TeamError{Kind: entity.TeamForbidden, Message: "projects are turned off on this server"}

func (c *controller) enabled() error {
	if !c.caps.Enabled {
		return errOff
	}
	return nil
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }

// limitOf is a cap and what it counts, as said in a refusal: "1 link", not "1 links".
func limitOf(n int64, plural string) string {
	if n == 1 {
		return "1 " + strings.TrimSuffix(plural, "s")
	}
	return itoa(n) + " " + plural
}

// fromRepo turns the repository's refusals into the person's errors. An
// issue whose open task blocks the change names it: "ENG-6 already has an
// open task in Ada's agentrq-code".
func fromRepo(err error, identifier string) error {
	var vc *base.TeamVersionConflict
	if errors.As(err, &vc) {
		return &entity.TeamVersionError{Version: vc.Current, Of: vc.Of}
	}
	var cr *base.ProjectCapReached
	if errors.As(err, &cr) {
		// Each says what frees room; removing a link frees none, since the
		// links removed from an issue count too.
		switch cr.Cap {
		case base.CapIssues:
			if cr.Need > 1 {
				// One deleted may not make room for an issue and its sub-issues.
				return &entity.TeamError{Kind: entity.TeamThrottled, Message: "this project's limit of " + limitOf(cr.Limit, "issues") + " leaves too little room for this issue and its " + limitOf(cr.Need-1, "sub-issues") + ": delete some, or move some to another project, first"}
			}
			return &entity.TeamError{Kind: entity.TeamThrottled, Message: "this project has reached its limit of " + limitOf(cr.Limit, "issues") + ": delete one, or move one to another project, first"}
		case base.CapIssueLinks:
			return &entity.TeamError{Kind: entity.TeamThrottled, Message: "this issue has reached its limit of " + limitOf(cr.Limit, "links") + ", and the links removed from it count too"}
		case base.CapIssueBlockers:
			return &entity.TeamError{Kind: entity.TeamThrottled, Message: "this issue already waits on its limit of " + limitOf(cr.Limit, "issues") + ": remove one of its blockers first"}
		}
		return &entity.TeamError{Kind: entity.TeamThrottled, Message: "this project has reached its limit of " + limitOf(cr.Limit, "workspaces") + ": take one off it first"}
	}
	var open *base.IssueOpenTask
	if errors.As(err, &open) {
		return conflict(identifier + " already has an open task in " + open.OwnerName + "'s " + open.WorkspaceName)
	}
	switch {
	case errors.Is(err, base.ErrAssigneeNotMember):
		return entity.ErrNotFound
	case errors.Is(err, base.ErrProjectArchived):
		return conflict("the project is archived: unarchive it first")
	case errors.Is(err, base.ErrIssueParent):
		return invalid("a sub-issue's parent is a top-level issue in the same project, and sub-issues have none of their own")
	case errors.Is(err, base.ErrMilestoneNotInProject):
		return invalid("the milestone is not in the issue's project")
	case errors.Is(err, base.ErrIssueTaskOpen):
		return conflict("a task is working on the issue: its status follows the task")
	case errors.Is(err, base.ErrIssueTasksElsewhere):
		return conflict("a task of the issue is in a workspace not on that project: add the workspace to it first")
	case errors.Is(err, base.ErrWorkspaceTasksHidden):
		return invalid("share the workspace with the team, with its tasks visible, before working on an issue in it")
	case errors.Is(err, entity.ErrIssueTaskStatus):
		return invalid(entity.ErrIssueTaskStatus.Error())
	case errors.Is(err, base.ErrIssueLinkExists):
		return conflict("the issue has this link already")
	case errors.Is(err, base.ErrIssueBlockerExists):
		return conflict("the issue already waits on that one")
	case errors.Is(err, base.ErrIssueBlockerSelf):
		return invalid("an issue can't wait on itself")
	case errors.Is(err, base.ErrIssueBlockerTeam):
		return invalid("an issue waits only on issues of its own team")
	}
	return err
}

// emit publishes a change to an issue: the team's members are told on
// their account stream, and telemetry counts it.
func (c *controller) emit(ctx context.Context, action entity.Action, userID, teamID, issueID, workspaceID int64) {
	c.publish(ctx, action, entity.ResourceTeamIssue, userID, teamID, issueID, workspaceID)
}

// publish publishes a change to a team's resource id.
func (c *controller) publish(ctx context.Context, action entity.Action, resource entity.ResourceType, userID, teamID, id, workspaceID int64) {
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
	_, _ = c.pubsub.Publish(ctx, pubsub.PublishRequest{PubSubID: entity.PubSubTopicCRUD, Event: entity.CRUDEvent{
		Action: action, UserID: userID, WorkspaceID: workspaceID, TeamID: teamID, ResourceType: resource,
		ResourceID: id, Actor: actor, Origin: origin,
	}})
}

// title is an issue's title, trimmed: 1 to 255 characters on one line.
func title(s string) (string, error) {
	s = strings.TrimSpace(s)
	if s == "" || utf8.RuneCountInString(s) > maxTitle || strings.IndexFunc(s, unicode.IsControl) >= 0 {
		return "", invalid("an issue's title is 1 to 255 characters on one line")
	}
	return s, nil
}

// update is the change the fields make, checked.
func update(f entity.IssueFields) (base.IssueUpdate, error) {
	var u base.IssueUpdate
	if f.Title != nil {
		t, err := title(*f.Title)
		if err != nil {
			return u, err
		}
		u.Title = &t
	}
	if f.Description != nil {
		if len(*f.Description) > maxDescription {
			return u, invalid("a description is at most 64 KiB")
		}
		u.Description = f.Description
	}
	if f.Status != nil {
		st := entity.ParseIssueStatus(*f.Status)
		if st == entity.IssueStatusUnknown {
			return u, invalid("an issue's status is backlog, notstarted, ongoing, blocked, completed or rejected")
		}
		m := mapper.FromIssueStatusEntityToModel(st)
		u.Status = &m
	}
	if f.Priority != nil {
		p, ok := entity.ParseIssuePriority(*f.Priority)
		if !ok {
			return u, invalid("a priority is none, urgent, high, medium or low")
		}
		m := mapper.FromIssuePriorityEntityToModel(p)
		u.Priority = &m
	}
	u.ProjectID, u.MilestoneID, u.ParentID, u.AssigneeUserID, u.SortOrder = f.ProjectID, f.MilestoneID, f.ParentID, f.AssigneeUserID, f.SortOrder
	if f.ProjectID != nil && *f.ProjectID == 0 {
		return u, invalid("an issue is always in a project")
	}
	if f.DueDate != nil {
		u.SetDueDate = true
		if *f.DueDate != "" {
			if u.DueDate = mapper.FromDayEntityToModel(*f.DueDate); u.DueDate == nil {
				return u, invalid("a due date is a calendar day, like 2027-01-15")
			}
		}
	}
	return u, nil
}

// issueEntity is a row as its members see it.
func issueEntity(r base.IssueRow) entity.Issue {
	out := mapper.FromIssueModelToIssueEntity(r.Issue, r.TeamKey)
	out.ProjectName, out.MilestoneName, out.Agent = r.ProjectName, r.MilestoneName, r.AgentName
	out.CreatedBy.Name, out.CreatedBy.Picture = r.CreatorName, r.CreatorPicture
	out.TaskStatus = r.TaskStatus
	if r.AssigneeUserID != 0 {
		out.Assignee = &entity.TeamOwner{UserID: r.AssigneeUserID, Name: r.AssigneeName, Picture: r.AssigneePicture}
	}
	if r.WorkerUserID != 0 {
		out.Worker = &entity.TeamOwner{UserID: r.WorkerUserID, Name: r.WorkerName, Picture: r.WorkerPicture}
	}
	if r.TaskWorkspaceID != 0 {
		out.Workspace = &entity.IssueWorkspace{WorkspaceID: r.TaskWorkspaceID, TeamWorkspaceID: r.TeamWorkspaceID, Name: r.TeamWorkspaceName}
	}
	return out
}

// withSubIssues counts the sub-issues of the issues.
func (c *controller) withSubIssues(ctx context.Context, issues []entity.Issue) error {
	ids := make([]int64, len(issues))
	for i, iss := range issues {
		ids[i] = iss.ID
	}
	counts, err := c.repo.CountSubIssues(ctx, ids)
	if err != nil {
		return err
	}
	by := make(map[int64]base.SubIssueCount, len(counts))
	for _, n := range counts {
		by[n.ParentID] = n
	}
	for i := range issues {
		n := by[issues[i].ID]
		issues[i].SubIssues, issues[i].SubIssuesCompleted = n.Total, n.Completed
	}
	return nil
}

// withCounts counts the issues' sub-issues and the open issues each waits
// on: one grouped query each for the whole page.
func (c *controller) withCounts(ctx context.Context, issues []entity.Issue) error {
	if err := c.withSubIssues(ctx, issues); err != nil {
		return err
	}
	return c.withOpenBlockers(ctx, issues)
}

// withOpenBlockers counts the open issues each of the issues waits on, and
// names the first of them: one grouped query for them all, none for none.
func (c *controller) withOpenBlockers(ctx context.Context, issues []entity.Issue) error {
	if len(issues) == 0 {
		return nil
	}
	ids := make([]int64, len(issues))
	for i, iss := range issues {
		ids[i] = iss.ID
	}
	counts, err := c.repo.CountOpenBlockers(ctx, ids)
	if err != nil {
		return err
	}
	by := make(map[int64]base.OpenBlockerCount, len(counts))
	for _, n := range counts {
		by[n.IssueID] = n
	}
	for i := range issues {
		open := by[issues[i].ID]
		key, _, _ := strings.Cut(issues[i].Identifier, "-")
		issues[i].BlockedByOpen, issues[i].OpenBlockers = open.N, nil
		for _, n := range open.Numbers {
			issues[i].OpenBlockers = append(issues[i].OpenBlockers, mapper.IssueIdentifier(key, n))
		}
	}
	return nil
}

// identifierPattern is an identifier as a search's text: ENG-42, any case.
var identifierPattern = regexp.MustCompile(`^([A-Za-z]{3})-([0-9]{1,18})$`)

// parseIdentifier reads an identifier, ENG-42; ok is false for other text.
func parseIdentifier(s string) (string, int64, bool) {
	m := identifierPattern.FindStringSubmatch(strings.TrimSpace(s))
	if m == nil {
		return "", 0, false
	}
	n, err := strconv.ParseInt(m[2], 10, 64)
	if err != nil || n <= 0 {
		return "", 0, false
	}
	return strings.ToUpper(m[1]), n, true
}

func pageLimit(n int) int {
	if n <= 0 {
		return DefaultLimit
	}
	return min(n, MaxLimit)
}

func (c *controller) SearchIssues(ctx context.Context, req entity.SearchIssuesRequest) (entity.IssuePage, error) {
	if err := c.enabled(); err != nil {
		return entity.IssuePage{}, err
	}
	if _, err := c.repo.GetTeamMember(ctx, req.TeamID, req.UserID); err != nil {
		return entity.IssuePage{}, err
	}
	limit := pageLimit(req.Limit)
	f := base.IssueFilter{
		TeamID: req.TeamID, ProjectID: req.ProjectID, ProjectIDs: req.ProjectIDs, MilestoneID: req.MilestoneID, ParentID: req.ParentID, TopLevel: req.TopLevel,
		Blocked:  req.Blocked,
		Statuses: mapper.FromIssueStatusEntitiesToModels(req.Statuses), Priorities: mapper.FromIssuePriorityEntitiesToModels(req.Priorities),
		AssigneeID: req.Assignee.UserID, WorkedByUserID: req.WorkedBy, Limit: limit + 1, After: req.Cursor,
	}
	if req.Assignee.Unassigned {
		f.AssigneeID = -1
	}
	// An identifier finds its issue, and any title holding the same text.
	if key, n, ok := parseIdentifier(req.Q); ok {
		f.Key, f.Number = key, n
	}
	f.TitleKey = strings.ToLower(strings.TrimSpace(req.Q))
	rows, err := c.repo.SearchIssues(ctx, f)
	if err != nil {
		return entity.IssuePage{}, err
	}
	out := entity.IssuePage{Issues: []entity.Issue{}}
	if len(rows) > limit {
		rows = rows[:limit]
		out.NextCursor = rows[limit-1].ID
	}
	for _, r := range rows {
		iss := issueEntity(r)
		iss.Description = ""
		out.Issues = append(out.Issues, iss)
	}
	if err := c.withCounts(ctx, out.Issues); err != nil {
		return entity.IssuePage{}, err
	}
	return out, nil
}

// get reads the issue ref names, by id or identifier.
func (c *controller) get(ctx context.Context, ref entity.IssueRef) (base.IssueRow, error) {
	if ref.IssueID != 0 {
		return c.repo.GetIssue(ctx, ref.UserID, ref.TeamID, ref.IssueID)
	}
	r, err := c.repo.GetIssueByNumber(ctx, ref.UserID, ref.TeamID, ref.Number)
	if err != nil {
		return base.IssueRow{}, err
	}
	if !strings.EqualFold(r.TeamKey, ref.Key) {
		return base.IssueRow{}, entity.ErrNotFound
	}
	return r, nil
}

// detail is an issue with its parent, sub-issues and tasks.
func (c *controller) detail(ctx context.Context, userID int64, r base.IssueRow) (entity.IssueDetail, error) {
	out := entity.IssueDetail{Issue: issueEntity(r), SubIssues: []entity.Issue{}, Tasks: []entity.IssueTask{}}
	if r.ParentID != 0 {
		p, err := c.repo.GetIssue(ctx, userID, r.TeamID, r.ParentID)
		if err != nil && !errors.Is(err, base.ErrNotFound) {
			return entity.IssueDetail{}, err
		}
		if err == nil {
			parent := issueEntity(p)
			parent.Description = ""
			out.Parent = &parent
		}
	}
	subs, err := c.repo.SearchIssues(ctx, base.IssueFilter{TeamID: r.TeamID, ProjectID: r.ProjectID, ParentID: r.ID, Limit: MaxLimit})
	if err != nil {
		return entity.IssueDetail{}, err
	}
	for _, s := range subs {
		sub := issueEntity(s)
		sub.Description = ""
		out.SubIssues = append(out.SubIssues, sub)
	}
	issue := []entity.Issue{out.Issue}
	if err := c.withSubIssues(ctx, issue); err != nil {
		return entity.IssueDetail{}, err
	}
	out.Issue = issue[0]
	// A blocked sub-issue shows its mark on its parent's page.
	if err := c.withOpenBlockers(ctx, out.SubIssues); err != nil {
		return entity.IssueDetail{}, err
	}
	if out.BlockedBy, out.Blocks, err = c.blockers(ctx, r); err != nil {
		return entity.IssueDetail{}, err
	}
	// Open ones come first, by number, as a search row names them.
	for _, b := range out.BlockedBy {
		if b.Open() {
			out.Issue.BlockedByOpen++
			if len(out.Issue.OpenBlockers) < base.MaxOpenBlockerNumbers {
				out.Issue.OpenBlockers = append(out.Issue.OpenBlockers, b.Identifier)
			}
		}
	}
	tasks, err := c.repo.ListIssueTasks(ctx, r.ID)
	if err != nil {
		return entity.IssueDetail{}, err
	}
	for _, t := range tasks {
		out.Tasks = append(out.Tasks, entity.IssueTask{
			TaskID: t.TaskID, Title: t.Title, Status: t.Status, Owner: entity.TeamOwner{UserID: t.UserID, Name: t.OwnerName, Picture: t.OwnerPicture},
			Workspace: entity.IssueWorkspace{WorkspaceID: t.WorkspaceID, TeamWorkspaceID: t.TeamWorkspaceID, Name: t.ShownIn()},
			Agent:     t.AgentName, CreatedAt: t.CreatedAt, UpdatedAt: t.UpdatedAt,
		})
	}
	links, err := c.repo.ListIssueLinks(ctx, r.ID, c.now())
	if err != nil {
		return entity.IssueDetail{}, err
	}
	out.Links = make([]entity.IssueLink, len(links))
	for i, l := range links {
		out.Links[i] = issueLinkEntity(l)
	}
	return out, nil
}

func issueLinkEntity(l base.IssueLinkRow) entity.IssueLink {
	return mapper.FromIssueLinkModelToEntity(l.IssueLink, l.AdderName, l.AdderPicture, l.AgentName, l.WorkspaceName, l.FromTaskTitle)
}

func (c *controller) GetIssue(ctx context.Context, ref entity.IssueRef) (entity.IssueDetail, error) {
	if err := c.enabled(); err != nil {
		return entity.IssueDetail{}, err
	}
	r, err := c.get(ctx, ref)
	if err != nil {
		return entity.IssueDetail{}, err
	}
	return c.detail(ctx, ref.UserID, r)
}

func (c *controller) CreateIssue(ctx context.Context, req entity.CreateIssueRequest) (entity.IssueDetail, error) {
	if err := c.enabled(); err != nil {
		return entity.IssueDetail{}, err
	}
	if req.Fields.Title == nil {
		return entity.IssueDetail{}, invalid("an issue needs a title")
	}
	if req.Fields.ProjectID == nil {
		return entity.IssueDetail{}, invalid("an issue is created in a project")
	}
	u, err := update(req.Fields)
	if err != nil {
		return entity.IssueDetail{}, err
	}
	if c.limiter != nil && !c.limiter.AllowIssue(req.UserID) {
		return entity.IssueDetail{}, &entity.TeamError{Kind: entity.TeamThrottled, Message: "too many issues created at once: wait a minute and try again"}
	}
	now := c.now()
	iss := model.Issue{
		ID: c.ids.NextID(), TeamID: req.TeamID, ProjectID: *u.ProjectID, Title: *u.Title, TitleKey: strings.ToLower(*u.Title),
		Status: model.IssueStatusBacklog, CreatorUserID: req.UserID, CreatedByWorkspaceID: entity.GetAgentWorkspace(ctx),
		DueDate: u.DueDate, CreatedAt: now, UpdatedAt: now,
	}
	if u.Description != nil {
		iss.Description = *u.Description
	}
	if u.Status != nil {
		iss.Status = *u.Status
	}
	if u.Priority != nil {
		iss.Priority = *u.Priority
	}
	if u.MilestoneID != nil {
		iss.MilestoneID = *u.MilestoneID
	}
	if u.ParentID != nil {
		iss.ParentID = *u.ParentID
	}
	if u.AssigneeUserID != nil {
		iss.AssigneeUserID = *u.AssigneeUserID
	}
	switch iss.Status {
	case model.IssueStatusOngoing:
		iss.StartedAt = &now
	case model.IssueStatusCompleted:
		iss.CompletedAt = &now
	}
	row, err := c.repo.CreateIssue(ctx, iss, int64(c.caps.MaxIssuesPerProject))
	if err != nil {
		return entity.IssueDetail{}, fromRepo(err, "")
	}
	c.emit(ctx, entity.ActionIssueCreate, req.UserID, req.TeamID, iss.ID, 0)
	return c.detail(ctx, req.UserID, row)
}

func (c *controller) change(ctx context.Context, userID, teamID, issueID, version int64) base.IssueChange {
	return base.IssueChange{TeamID: teamID, UserID: userID, IssueID: issueID, Version: version, ByWorkspaceID: entity.GetAgentWorkspace(ctx), At: c.now()}
}

func (c *controller) UpdateIssue(ctx context.Context, req entity.UpdateIssueRequest) (entity.Issue, error) {
	if err := c.enabled(); err != nil {
		return entity.Issue{}, err
	}
	if req.Version < 1 {
		return entity.Issue{}, invalid("a change sends the issue's version it was made from")
	}
	u, err := update(req.Fields)
	if err != nil {
		return entity.Issue{}, err
	}
	if u == (base.IssueUpdate{}) {
		return entity.Issue{}, invalid("the change sets nothing")
	}
	row, err := c.repo.UpdateIssue(ctx, c.change(ctx, req.UserID, req.TeamID, req.IssueID, req.Version), u, int64(c.caps.MaxIssuesPerProject))
	if err != nil {
		return entity.Issue{}, fromRepo(err, "")
	}
	c.emit(ctx, entity.ActionIssueUpdate, req.UserID, req.TeamID, req.IssueID, 0)
	out := []entity.Issue{issueEntity(row)}
	if err := c.withCounts(ctx, out); err != nil {
		return entity.Issue{}, err
	}
	return out[0], nil
}

func (c *controller) DeleteIssue(ctx context.Context, ref entity.IssueRef) error {
	if err := c.enabled(); err != nil {
		return err
	}
	if ref.Version < 1 {
		return invalid("a delete sends the issue's version it was made from")
	}
	tctx, touched := base.WithTouchedIssues(ctx)
	if err := c.repo.DeleteIssue(tctx, c.change(ctx, ref.UserID, ref.TeamID, ref.IssueID, ref.Version)); err != nil {
		return fromRepo(err, "")
	}
	c.emit(ctx, entity.ActionIssueDelete, ref.UserID, ref.TeamID, ref.IssueID, 0)
	// The issues it waited on, or that waited on it, lost it.
	for _, id := range touched.IDs() {
		c.emit(ctx, entity.ActionIssueSync, ref.UserID, ref.TeamID, id, 0)
	}
	return nil
}

// taskBody is the body of a task working on an issue: its identifier, a
// link to its page, and its description.
func (c *controller) taskBody(teamID int64, iss entity.Issue) string {
	var b strings.Builder
	b.WriteString(iss.Identifier + ": " + iss.Title + "\n\n")
	b.WriteString(c.origin + "/teams/" + monoflake.ID(teamID).String() + "/issues/" + iss.Identifier + "\n")
	if d := strings.TrimSpace(iss.Description); d != "" {
		b.WriteString("\n" + d + "\n")
	}
	return b.String()
}

func (c *controller) WorkOnIssue(ctx context.Context, req entity.WorkOnIssueRequest) (entity.WorkOnIssueResponse, error) {
	if err := c.enabled(); err != nil {
		return entity.WorkOnIssueResponse{}, err
	}
	if req.WorkspaceID == 0 {
		return entity.WorkOnIssueResponse{}, invalid("name the workspace the task works in")
	}
	r, err := c.get(ctx, req.Ref)
	if err != nil {
		return entity.WorkOnIssueResponse{}, err
	}
	iss := issueEntity(r)
	t := req.Task
	t.WorkspaceID, t.Title, t.Body, t.Status, t.CronSchedule = req.WorkspaceID, iss.Title, c.taskBody(req.Ref.TeamID, iss), "notstarted", ""
	if strings.TrimSpace(req.Title) != "" {
		if t.Title, err = title(req.Title); err != nil {
			return entity.WorkOnIssueResponse{}, invalid("a task's title is 1 to 255 characters on one line")
		}
	}
	if req.Body != nil && strings.TrimSpace(*req.Body) != "" {
		t.Body = *req.Body
	}
	t.CreatedBy = "human"
	if entity.GetOrigin(ctx) == entity.OriginMCP {
		t.CreatedBy = "agent"
	}
	if t.Assignee == "" {
		t.Assignee = "agent"
	}
	work := &entity.IssueWork{TeamID: req.Ref.TeamID, IssueID: iss.ID, MaxWorkspaces: int64(c.caps.MaxWorkspacesPerProject)}
	created, err := c.tasks.CreateTask(ctx, entity.CreateTaskRequest{UserID: monoflake.ID(req.Ref.UserID).String(), Task: t, Issue: work,
		BySupervisor: req.BySupervisor})
	if err != nil {
		return entity.WorkOnIssueResponse{}, fromRepo(err, iss.Identifier)
	}
	if work.MappedWorkspace != 0 {
		c.publish(ctx, entity.ActionProjectWorkspaceAdd, entity.ResourceTeamProject, req.Ref.UserID, req.Ref.TeamID, work.ProjectID, work.MappedWorkspace)
	}
	c.emit(ctx, entity.ActionIssueWorkOn, req.Ref.UserID, req.Ref.TeamID, iss.ID, req.WorkspaceID)
	out := entity.WorkOnIssueResponse{Task: created.Task, MappedWorkspace: work.MappedWorkspace}
	w, err := c.repo.TeamWorkspaceInfo(ctx, req.WorkspaceID)
	if err != nil {
		return entity.WorkOnIssueResponse{}, err
	}
	out.Workspace = entity.TeamWorkspace{ID: w.ID, Name: w.Name, ForkOfID: w.ForkOfID, SharedName: w.SharedName,
		OwnerID: w.UserID, OwnerName: w.OwnerName, OwnerPicture: w.OwnerPicture, Tasks: true}
	r, err = c.repo.GetIssue(ctx, req.Ref.UserID, req.Ref.TeamID, iss.ID)
	if err != nil {
		return entity.WorkOnIssueResponse{}, err
	}
	if out.Issue, err = c.detail(ctx, req.Ref.UserID, r); err != nil {
		return entity.WorkOnIssueResponse{}, err
	}
	return out, nil
}

func (c *controller) UnlinkTask(ctx context.Context, ref entity.IssueRef) error {
	if err := c.enabled(); err != nil {
		return err
	}
	if err := c.repo.UnlinkIssueTask(ctx, c.change(ctx, ref.UserID, ref.TeamID, ref.IssueID, 0), ref.ID); err != nil {
		return fromRepo(err, "")
	}
	c.emit(ctx, entity.ActionIssueTaskUnlink, ref.UserID, ref.TeamID, ref.IssueID, 0)
	return nil
}

func (c *controller) ListHistory(ctx context.Context, ref entity.IssueRef) (entity.IssueActivityPage, error) {
	if err := c.enabled(); err != nil {
		return entity.IssueActivityPage{}, err
	}
	r, err := c.get(ctx, ref)
	if err != nil {
		return entity.IssueActivityPage{}, err
	}
	limit := pageLimit(ref.Limit)
	rows, err := c.repo.ListIssueActivities(ctx, r.ID, limit+1, ref.Cursor)
	if err != nil {
		return entity.IssueActivityPage{}, err
	}
	out := entity.IssueActivityPage{Activities: []entity.IssueActivity{}}
	if len(rows) > limit {
		rows = rows[:limit]
		out.NextCursor = rows[limit-1].ID
	}
	for _, a := range rows {
		out.Activities = append(out.Activities, activityEntity(r.TeamKey, a))
	}
	return out, nil
}

// activityEntity is a history row, its values by name.
func activityEntity(key string, a base.IssueActivityRow) entity.IssueActivity {
	out := entity.IssueActivity{
		ID: a.ID, IssueID: a.IssueID, Action: mapper.FromIssueActionModelToEntity(a.Action),
		Actor:         entity.TeamOwner{UserID: a.ActorUserID, Name: a.ActorName, Picture: a.ActorPicture},
		ByWorkspaceID: a.ByWorkspaceID, Agent: a.AgentName, FromID: a.FromValue, ToID: a.ToValue,
		From: a.FromName, To: a.ToName, CreatedAt: a.CreatedAt,
	}
	switch a.Action {
	case model.IssueActionStatusChanged:
		out.From = mapper.FromIssueStatusModelToEntity(model.IssueStatus(a.FromValue)).String()
		out.To = mapper.FromIssueStatusModelToEntity(model.IssueStatus(a.ToValue)).String()
	case model.IssueActionPriorityChanged:
		out.From = mapper.FromIssuePriorityModelToEntity(model.IssuePriority(a.FromValue)).String()
		out.To = mapper.FromIssuePriorityModelToEntity(model.IssuePriority(a.ToValue)).String()
	case model.IssueActionParentChanged, model.IssueActionBlockedByAdded, model.IssueActionBlockedByRemoved,
		model.IssueActionBlocksAdded, model.IssueActionBlocksRemoved:
		// The other issue, by its identifier: a deleted one names none.
		out.From, out.To = "", ""
		if a.FromNumber != 0 {
			out.From = mapper.IssueIdentifier(key, a.FromNumber)
		}
		if a.ToNumber != 0 {
			out.To = mapper.IssueIdentifier(key, a.ToNumber)
		}
	case model.IssueActionTaskLinked, model.IssueActionTaskUnlinked:
		out.TaskID, out.TaskTitle, out.Workspace = a.ToValue, a.TaskTitle, a.TeamWorkspaceName
		if a.Action == model.IssueActionTaskUnlinked {
			out.TaskID = a.FromValue
		}
	case model.IssueActionLinkAdded, model.IssueActionLinkRemoved:
		out.LinkID, out.LinkTitle, out.LinkURL = a.ToValue, a.LinkTitle, a.LinkURL
		out.LinkKind = mapper.FromLinkKindModelToEntity(a.LinkKind)
		if a.Action == model.IssueActionLinkRemoved {
			out.LinkID = a.FromValue
		}
	}
	return out
}

// maxLinkTitle is the longest title a link is stored with, in characters.
const maxLinkTitle = 255

// linkTitle is a link's title on one line, at most maxLinkTitle characters:
// every run of spaces and control characters is one space.
func linkTitle(s string) string {
	s = strings.Join(strings.FieldsFunc(s, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }), " ")
	if utf8.RuneCountInString(s) > maxLinkTitle {
		s = string([]rune(s)[:maxLinkTitle])
	}
	return s
}

// linkModel is the link a request adds to issue r: a Pano doc, by its id or
// by its link on this server, or a URL, classified as the Links panel does.
// A link to the issue itself is refused.
func (c *controller) linkModel(req entity.AddIssueLinkRequest, r base.IssueRow) (model.IssueLink, error) {
	l := model.IssueLink{ID: c.ids.NextID(), TeamID: r.TeamID, IssueID: r.ID, AddedByUserID: req.Ref.UserID, Title: linkTitle(req.Title)}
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
			own := linkclass.IssueKey(monoflake.ID(r.TeamID).String(), mapper.IssueIdentifier(r.TeamKey, r.Number))
			if found.Kind == linkclass.KindIssue && found.Key == own {
				return l, invalid("an issue does not link to itself")
			}
			l.Kind, l.Provider = mapper.FromLinkClassKindToLinkKindModel(found.Kind), mapper.FromLinkClassProviderToLinkProviderModel(found.Provider)
			l.URL, l.KeyHash = req.URL, linkclass.KeyHash(found.Key)
			if l.Title == "" {
				l.Title = linkTitle(found.Label)
			}
			if found.Kind == linkclass.KindTask {
				if id := monoflake.IDFromBase62(found.ID).Int64(); id > 0 {
					l.TargetID = id
				}
			}
			return l, nil
		}
		// A link to one of this server's Pano docs links the doc.
		if docID = monoflake.IDFromBase62(found.ID).Int64(); docID <= 0 {
			return l, invalid("the link names no Pano doc")
		}
	}
	l.Kind, l.Provider, l.TargetID = model.LinkKindPano, model.LinkProviderAgentRQ, docID
	l.KeyHash = linkclass.KeyHash(monoflake.ID(docID).String())
	return l, nil
}

func (c *controller) AddLink(ctx context.Context, req entity.AddIssueLinkRequest) (entity.IssueLink, error) {
	if err := c.enabled(); err != nil {
		return entity.IssueLink{}, err
	}
	r, err := c.get(ctx, req.Ref)
	if err != nil {
		return entity.IssueLink{}, err
	}
	l, err := c.linkModel(req, r)
	if err != nil {
		return entity.IssueLink{}, err
	}
	now := c.now()
	l.ByWorkspaceID = entity.GetAgentWorkspace(ctx)
	share := model.PanoDocShare{ID: c.ids.NextID(), CreatedAt: now}
	act := model.TeamManagementActivity{ID: c.ids.NextID(), CreatedAt: now}
	row, shared, err := c.repo.AddIssueLink(ctx, l, int64(c.caps.MaxLinksPerIssue), share, act, now)
	if err != nil {
		return entity.IssueLink{}, fromRepo(err, "")
	}
	if shared {
		c.publish(ctx, entity.ActionPanoShare, entity.ResourceTeamProject, req.Ref.UserID, req.Ref.TeamID, 0, 0)
	}
	c.emit(ctx, entity.ActionIssueLinkAdd, req.Ref.UserID, req.Ref.TeamID, r.ID, 0)
	return issueLinkEntity(row), nil
}

func (c *controller) RemoveLink(ctx context.Context, ref entity.IssueRef) error {
	if err := c.enabled(); err != nil {
		return err
	}
	if err := c.repo.RemoveIssueLink(ctx, c.change(ctx, ref.UserID, ref.TeamID, ref.IssueID, 0), ref.ID); err != nil {
		return err
	}
	c.emit(ctx, entity.ActionIssueLinkRemove, ref.UserID, ref.TeamID, ref.IssueID, 0)
	return nil
}
