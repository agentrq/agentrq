// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: LicenseRef-AgentRQ-Commercial

package projectrepo

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/agentrq/agentrq/backend/commercial/internal/projectmodel"
	"github.com/agentrq/agentrq/backend/internal/data/attribution"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	base "github.com/agentrq/agentrq/backend/internal/repository/base"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var (
	// ErrProjectArchived is an issue created in, or moved into, an archived
	// project.
	ErrProjectArchived = errors.New("the project is archived")
	// ErrIssueParent is a parent an issue cannot have: not top level, in
	// another project, the issue itself, or given to an issue that has
	// sub-issues of its own.
	ErrIssueParent = errors.New("sub-issues are one level deep, in their parent's project")
	// ErrMilestoneNotInProject is a milestone of another project.
	ErrMilestoneNotInProject = errors.New("the milestone is not in the issue's project")
	// ErrAssigneeNotMember is an assignee who is not in the team.
	ErrAssigneeNotMember = errors.New("the assignee is not in the team")
	// ErrIssueTaskOpen is a status set by hand while a task works on the
	// issue.
	ErrIssueTaskOpen = errors.New("a task is working on the issue")
	// ErrIssueTasksElsewhere is an issue moved to a project one of its
	// tasks' workspaces is not on.
	ErrIssueTasksElsewhere = errors.New("a task of the issue is in a workspace not on that project")
	// ErrProjectWorkspaceInUse is a workspace taken off a project while one
	// of its tasks works on one of the project's issues.
	ErrProjectWorkspaceInUse = errors.New("a task in the workspace works on one of the project's issues")
)

// CapIssues names the cap on a project's issues, as ProjectCapReached does.
const CapIssues = "issues"

// IssueOpenTask refuses a task for an issue that has one open: who has it,
// and in which workspace, as the team sees it.
type IssueOpenTask struct {
	OwnerName     string
	WorkspaceName string
}

func (e *IssueOpenTask) Error() string {
	return "the issue already has an open task in " + e.OwnerName + "'s " + e.WorkspaceName
}

// IssueRow is an issue with what its rows show: its team's key, project and
// milestone, its assignee, worker, creator and agent, and its current task's
// workspace with the team workspace it shows in.
type IssueRow struct {
	projectmodel.Issue
	TeamKey           string
	ProjectName       string
	ProjectStatus     projectmodel.ProjectStatus
	MilestoneName     string
	AssigneeName      string
	AssigneePicture   string
	WorkerName        string
	WorkerPicture     string
	CreatorName       string
	CreatorPicture    string
	AgentName         string
	TaskWorkspaceID   int64
	TaskStatus        string
	TeamWorkspaceID   int64
	TeamWorkspaceName string
}

// IssueFilter searches a team's issues. ProjectID 0 reads every project of
// the team but archived ones. TitleKey is lowercased words of a title, and
// Number an issue's number with Key its team's key (ENG-42); with both, an
// issue matching either; AssigneeID -1 is unassigned;
// TopLevel leaves sub-issues out; Blocked, when set, keeps the issues
// waiting on an open blocker (true) or on none (false). Limit of them after
// the issue After.
type IssueFilter struct {
	TeamID    int64
	ProjectID int64
	// ProjectIDs, when ProjectID is 0, keeps only these projects' issues.
	ProjectIDs     []int64
	MilestoneID    int64
	ParentID       int64
	TopLevel       bool
	Statuses       []projectmodel.IssueStatus
	Priorities     []projectmodel.IssuePriority
	AssigneeID     int64
	WorkedByUserID int64
	TitleKey       string
	Key            string
	Number         int64
	Blocked        *bool
	Limit          int
	After          int64
}

// SubIssueCount is how many sub-issues a parent has, and how many of them
// are completed.
type SubIssueCount struct {
	ParentID  int64
	Total     int64
	Completed int64
}

// IssueTaskRow is a task working on an issue, with its owner and the team
// workspace it shows in.
type IssueTaskRow struct {
	TaskID            int64
	UserID            int64
	WorkspaceID       int64
	Title             string
	Status            string
	CreatedAt         time.Time
	UpdatedAt         time.Time
	OwnerName         string
	OwnerPicture      string
	WorkspaceName     string
	TeamWorkspaceID   int64
	TeamWorkspaceName string
	// AgentID and AgentName are the last agent that moved the task.
	AgentID   int64
	AgentName string
}

// IssueActivityRow is a row of an issue's history with names for its ids:
// the actor and agent; the members, projects or milestones it moved between
// (FromName, ToName); the parents' numbers; a linked task's title and team
// workspace; and an added or removed link's kind, title and URL.
type IssueActivityRow struct {
	projectmodel.IssueActivity
	ActorName         string
	ActorPicture      string
	AgentName         string
	FromName          string
	ToName            string
	FromNumber        int64
	ToNumber          int64
	TaskTitle         string
	TeamWorkspaceName string
	LinkKind          projectmodel.LinkKind
	LinkTitle         string
	LinkURL           string
}

// ProjectIssueCount is how many of a project's issues are in a status.
type ProjectIssueCount struct {
	ProjectID int64
	Status    projectmodel.IssueStatus
	N         int64
}

// ProjectWorkerRow is a member working on a project now: the owner of an
// open task of one of its issues; the latest active come first.
type ProjectWorkerRow struct {
	ProjectID int64
	UserID    int64
	Name      string
	Picture   string
}

// IssueChange is a change to an issue, as a member, from the version they
// read; ByWorkspaceID and AgentID when an agent made it.
type IssueChange struct {
	TeamID        int64
	UserID        int64
	IssueID       int64
	Version       int64
	ByWorkspaceID int64
	At            time.Time
}

// IssueUpdate is what an update sets; nil leaves a field as it is. DueDate
// is set when SetDueDate is, nil clearing it.
type IssueUpdate struct {
	Title          *string
	Description    *string
	Status         *projectmodel.IssueStatus
	Priority       *projectmodel.IssuePriority
	ProjectID      *int64
	MilestoneID    *int64
	ParentID       *int64
	AssigneeUserID *int64
	SetDueDate     bool
	DueDate        *time.Time
	SortOrder      *float64
}

// IssueWork is an issue a new task works on, as its owner: the team's
// issue, and the project workspace row put in when the task's workspace is
// not on the issue's project yet (MaxWorkspaces caps those, 0 for none).
type IssueWork struct {
	TeamID        int64
	IssueID       int64
	MapID         int64
	MaxWorkspaces int64
	At            time.Time
}

// IssueWorkResult is the task working on an issue, the issue's project,
// and the workspace the task put on it, 0 for none.
type IssueWorkResult struct {
	Task            model.Task
	ProjectID       int64
	MappedWorkspace int64
}

// shareOf picks the share of a workspace (its parent's, for a fork) with
// the issue's team, by the workspace alias w.
const shareOfWorkspace = "workspace_shares.team_id = issues.team_id AND workspace_shares.workspace_id = CASE WHEN curws.fork_of_id <> 0 THEN curws.fork_of_id ELSE curws.id END"

// issueRows selects issues with what their rows show.
func issueRows(tx *gorm.DB) *gorm.DB {
	return tx.Model(&projectmodel.Issue{}).
		Select("issues.*, teams.issue_key AS team_key, projects.name AS project_name, projects.status AS project_status, " +
			"COALESCE(project_milestones.name, '') AS milestone_name, " +
			"COALESCE(assignees.name, '') AS assignee_name, COALESCE(assignees.picture, '') AS assignee_picture, " +
			"COALESCE(workers.name, '') AS worker_name, COALESCE(workers.picture, '') AS worker_picture, " +
			"COALESCE(creators.name, '') AS creator_name, COALESCE(creators.picture, '') AS creator_picture, " +
			"COALESCE(agents.name, '') AS agent_name, " +
			"COALESCE(cur.workspace_id, 0) AS task_workspace_id, COALESCE(cur.status, '') AS task_status, " +
			"COALESCE(workspace_shares.team_workspace_id, 0) AS team_workspace_id, COALESCE(team_workspaces.name, '') AS team_workspace_name").
		Joins("JOIN teams ON teams.id = issues.team_id").
		Joins("JOIN projects ON projects.id = issues.project_id").
		Joins("LEFT JOIN project_milestones ON project_milestones.id = issues.milestone_id AND issues.milestone_id <> 0").
		Joins("LEFT JOIN users AS assignees ON assignees.id = issues.assignee_user_id AND issues.assignee_user_id <> 0").
		Joins("LEFT JOIN users AS workers ON workers.id = issues.worker_user_id AND issues.worker_user_id <> 0").
		Joins("LEFT JOIN users AS creators ON creators.id = issues.creator_user_id").
		Joins("LEFT JOIN agents ON agents.id = issues.agent_id AND issues.agent_id <> 0").
		Joins("LEFT JOIN tasks AS cur ON cur.id = issues.task_id AND issues.task_id <> 0").
		Joins("LEFT JOIN workspaces AS curws ON curws.id = cur.workspace_id").
		Joins("LEFT JOIN workspace_shares ON " + shareOfWorkspace).
		Joins("LEFT JOIN team_workspaces ON team_workspaces.id = workspace_shares.team_workspace_id")
}

// nextIssueNumber is the team's next issue number: one statement, which
// holds the team's counter row until the transaction ends. A number a
// creation that rolls back took is lost: numbers can have gaps, never
// repeats.
func nextIssueNumber(tx *gorm.DB, teamID int64) (int64, error) {
	var n int64
	err := tx.Raw("INSERT INTO team_issue_counters (team_id, last_number) VALUES (?, 1) "+
		"ON CONFLICT (team_id) DO UPDATE SET last_number = team_issue_counters.last_number + 1 RETURNING last_number", teamID).
		Scan(&n).Error
	return n, err
}

// countProjectIssues is how many issues the project has.
func countProjectIssues(tx *gorm.DB, projectID int64) (int64, error) {
	var n int64
	err := tx.Model(&projectmodel.Issue{}).Where("project_id = ?", projectID).Count(&n).Error
	return n, err
}

// lockOpenProject holds a team's project, not archived, and counts n more
// issues in it against max (0 is no cap).
func lockOpenProject(tx *gorm.DB, teamID, projectID, n, max int64) error {
	if err := lockProject(tx, teamID, projectID); err != nil {
		return err
	}
	p, err := base.First[projectmodel.Project](tx.Select("id, status").Where("id = ?", projectID))
	if err != nil {
		return err
	}
	if p.Status == projectmodel.ProjectStatusArchived {
		return ErrProjectArchived
	}
	if max <= 0 {
		return nil
	}
	have, err := countProjectIssues(tx, projectID)
	if err != nil {
		return err
	}
	if have+n > max {
		return &ProjectCapReached{Cap: CapIssues, Limit: max, Need: n}
	}
	return nil
}

// checkAssignee refuses an assignee who is not in the team; 0 is none.
func checkAssignee(tx *gorm.DB, teamID, userID int64) error {
	if userID == 0 {
		return nil
	}
	if _, err := base.TeamMember(tx, teamID, userID); err != nil {
		if errors.Is(err, base.ErrNotFound) {
			return ErrAssigneeNotMember
		}
		return err
	}
	return nil
}

// checkMilestone refuses a milestone of another project; 0 is none.
func checkMilestone(tx *gorm.DB, projectID, milestoneID int64) error {
	if milestoneID == 0 {
		return nil
	}
	var n int64
	if err := tx.Model(&projectmodel.ProjectMilestone{}).Where("id = ? AND project_id = ?", milestoneID, projectID).Count(&n).Error; err != nil {
		return err
	}
	if n == 0 {
		return ErrMilestoneNotInProject
	}
	return nil
}

// checkParent refuses a parent that is not a top-level issue of the team in
// the project, or the issue itself; 0 is none.
func checkParent(parent projectmodel.Issue, issueID, teamID, projectID int64) error {
	if parent.ID == issueID || parent.TeamID != teamID || parent.ParentID != 0 || parent.ProjectID != projectID {
		return ErrIssueParent
	}
	return nil
}

// CreateIssue creates an issue in a team's project as its creator, a member:
// the project's row first, refused when archived or holding maxIssues (0 is
// no cap); then the team's counter numbers it; then its parent's row, which
// must be top level in the same project. Its history starts with it.
func (r *repository) CreateIssue(ctx context.Context, iss projectmodel.Issue, maxIssues int64) (IssueRow, error) {
	var out IssueRow
	err := r.conn(ctx).Transaction(func(tx *gorm.DB) error {
		if _, err := base.TeamMember(tx, iss.TeamID, iss.CreatorUserID); err != nil {
			return err
		}
		if err := lockOpenProject(tx, iss.TeamID, iss.ProjectID, 1, maxIssues); err != nil {
			return err
		}
		if iss.ParentID != 0 {
			parent, err := lockIssue(tx, iss.ParentID)
			if errors.Is(err, base.ErrNotFound) {
				return ErrIssueParent
			}
			if err != nil {
				return err
			}
			if err := checkParent(parent, iss.ID, iss.TeamID, iss.ProjectID); err != nil {
				return err
			}
		}
		// The counter row after the parent's: an edge between issues holds
		// their rows, then this one.
		var err error
		if iss.Number, err = nextIssueNumber(tx, iss.TeamID); err != nil {
			return err
		}
		if err := checkMilestone(tx, iss.ProjectID, iss.MilestoneID); err != nil {
			return err
		}
		if err := checkAssignee(tx, iss.TeamID, iss.AssigneeUserID); err != nil {
			return err
		}
		if iss.SortOrder, err = nextSortOrder(tx.Model(&projectmodel.Issue{}).Where("project_id = ?", iss.ProjectID)); err != nil {
			return err
		}
		iss.Version = 1
		if err := tx.Create(&iss).Error; err != nil {
			return err
		}
		who := issueActor{UserID: iss.CreatorUserID, WorkspaceID: iss.CreatedByWorkspaceID, AgentID: attribution.AgentOf(ctx).ID, At: iss.CreatedAt}
		if err := writeIssueActivity(tx, iss, who, projectmodel.IssueActionCreated, 0, 0); err != nil {
			return err
		}
		if iss.AssigneeUserID != 0 {
			if err := writeIssueActivity(tx, iss, who, projectmodel.IssueActionAssigneeChanged, 0, iss.AssigneeUserID); err != nil {
				return err
			}
		}
		out, err = base.First[IssueRow](issueRows(tx).Where("issues.id = ?", iss.ID))
		return err
	})
	return out, err
}

// GetIssue is a team's issue, for a member; ErrNotFound when the user is not
// in the team or it has no such issue.
func (r *repository) GetIssue(ctx context.Context, userID, teamID, issueID int64) (IssueRow, error) {
	return base.First[IssueRow](issueRows(r.conn(ctx)).
		Joins("JOIN team_members ON team_members.team_id = issues.team_id AND team_members.user_id = ?", userID).
		Where("issues.id = ? AND issues.team_id = ?", issueID, teamID))
}

// GetIssueByNumber is a team's issue by its number, for a member, as
// GetIssue.
func (r *repository) GetIssueByNumber(ctx context.Context, userID, teamID, number int64) (IssueRow, error) {
	return base.First[IssueRow](issueRows(r.conn(ctx)).
		Joins("JOIN team_members ON team_members.team_id = issues.team_id AND team_members.user_id = ?", userID).
		Where("issues.team_id = ? AND issues.number = ?", teamID, number))
}

// SearchIssues returns up to Limit of a team's issues the filter matches, by
// their order on the board, after the issue After; none when the team has
// no such issue. Only the team's projects are read, through the project's
// index: archived ones too only when the filter names one.
func (r *repository) SearchIssues(ctx context.Context, f IssueFilter) ([]IssueRow, error) {
	rows := []IssueRow{}
	q := issueRows(r.conn(ctx)).Where("issues.team_id = ?", f.TeamID)
	switch {
	case f.ProjectID != 0:
		q = q.Where("issues.project_id = ?", f.ProjectID)
	case len(f.ProjectIDs) > 0:
		q = q.Where("issues.project_id IN ?", f.ProjectIDs)
	default:
		open := r.conn(ctx).Model(&projectmodel.Project{}).Select("id").Where("team_id = ? AND status <> ?", f.TeamID, projectmodel.ProjectStatusArchived)
		q = q.Where("issues.project_id IN (?)", open)
	}
	if f.MilestoneID != 0 {
		q = q.Where("issues.milestone_id <> 0 AND issues.milestone_id = ?", f.MilestoneID)
	}
	switch {
	case f.ParentID != 0:
		q = q.Where("issues.parent_id <> 0 AND issues.parent_id = ?", f.ParentID)
	case f.TopLevel:
		q = q.Where("issues.parent_id = 0")
	}
	if len(f.Statuses) > 0 {
		q = q.Where("issues.status IN ?", f.Statuses)
	}
	if len(f.Priorities) > 0 {
		q = q.Where("issues.priority IN ?", f.Priorities)
	}
	switch {
	case f.AssigneeID < 0:
		q = q.Where("issues.assignee_user_id = 0")
	case f.AssigneeID > 0:
		q = q.Where("issues.assignee_user_id <> 0 AND issues.assignee_user_id = ?", f.AssigneeID)
	}
	if f.WorkedByUserID != 0 {
		worked := r.conn(ctx).Model(&model.Task{}).Select("issue_id").Where("user_id = ? AND issue_id <> 0", f.WorkedByUserID)
		q = q.Where("issues.id IN (?)", worked)
	}
	switch {
	case f.Number != 0 && f.TitleKey != "":
		// Text shaped like an identifier, "fix-2", may be title words too.
		q = q.Where(`((issues.number = ? AND teams.issue_key = ?) OR issues.title_key LIKE ? ESCAPE '\')`,
			f.Number, f.Key, "%"+base.EscapeLike(f.TitleKey)+"%")
	case f.Number != 0:
		q = q.Where("issues.number = ? AND teams.issue_key = ?", f.Number, f.Key)
	case f.TitleKey != "":
		q = q.Where(`issues.title_key LIKE ? ESCAPE '\'`, "%"+base.EscapeLike(f.TitleKey)+"%")
	}
	if f.Blocked != nil {
		if *f.Blocked {
			q = q.Where(openBlockers, projectmodel.OpenIssueStatuses)
		} else {
			q = q.Where("NOT "+openBlockers, projectmodel.OpenIssueStatuses)
		}
	}
	if f.After != 0 {
		after, err := base.First[projectmodel.Issue](r.conn(ctx).Select("id, sort_order").Where("id = ? AND team_id = ?", f.After, f.TeamID))
		if errors.Is(err, base.ErrNotFound) {
			return rows, nil
		}
		if err != nil {
			return nil, err
		}
		q = q.Where("(issues.sort_order > ? OR (issues.sort_order = ? AND issues.id > ?))", after.SortOrder, after.SortOrder, after.ID)
	}
	err := q.Order("issues.sort_order ASC, issues.id ASC").Limit(f.Limit).Scan(&rows).Error
	return rows, err
}

// CountSubIssues counts the sub-issues of each parent, and the completed
// ones.
func (r *repository) CountSubIssues(ctx context.Context, parentIDs []int64) ([]SubIssueCount, error) {
	rows := []SubIssueCount{}
	if len(parentIDs) == 0 {
		return rows, nil
	}
	err := r.conn(ctx).Model(&projectmodel.Issue{}).
		Select("parent_id, COUNT(*) AS total, SUM(CASE WHEN status = ? THEN 1 ELSE 0 END) AS completed", projectmodel.IssueStatusCompleted).
		Where("parent_id <> 0 AND parent_id IN ?", parentIDs).Group("parent_id").Scan(&rows).Error
	return rows, err
}

// ListIssueTasks is the tasks working on an issue, newest first, with their
// owners and the team workspaces they show in.
func (r *repository) ListIssueTasks(ctx context.Context, issueID int64) ([]IssueTaskRow, error) {
	rows := []IssueTaskRow{}
	err := r.conn(ctx).Model(&model.Task{}).
		Select("tasks.id AS task_id, tasks.user_id, tasks.workspace_id, tasks.title, tasks.status, "+
			"tasks.created_at, tasks.updated_at, COALESCE(users.name, '') AS owner_name, COALESCE(users.picture, '') AS owner_picture, "+
			"COALESCE(curws.name, '') AS workspace_name, COALESCE(workspace_shares.team_workspace_id, 0) AS team_workspace_id, "+
			"COALESCE(team_workspaces.name, '') AS team_workspace_name, "+
			// The name is the last mover's, read from the same transition as its
			// id: a name its table lacks yet is left empty for the controller.
			"COALESCE((SELECT agents.name FROM agents WHERE agents.id = (SELECT tst.agent_id FROM task_state_transitions AS tst "+
			"WHERE tst.task_id = tasks.id AND tst.agent_id <> 0 ORDER BY tst.id DESC LIMIT 1)), '') AS agent_name, "+
			"COALESCE((SELECT tst.agent_id FROM task_state_transitions AS tst WHERE tst.task_id = tasks.id AND tst.agent_id <> 0 "+
			"ORDER BY tst.id DESC LIMIT 1), 0) AS agent_id").
		Joins("JOIN issues ON issues.id = tasks.issue_id").
		Joins("LEFT JOIN users ON users.id = tasks.user_id").
		Joins("LEFT JOIN workspaces AS curws ON curws.id = tasks.workspace_id").
		Joins("LEFT JOIN workspace_shares ON "+shareOfWorkspace).
		Joins("LEFT JOIN team_workspaces ON team_workspaces.id = workspace_shares.team_workspace_id").
		Where("tasks.issue_id <> 0 AND tasks.issue_id = ?", issueID).
		Order("tasks.created_at DESC, tasks.id DESC").Scan(&rows).Error
	return rows, err
}

// ListIssueActivities returns up to limit rows of an issue's history,
// oldest first, after the row After. A task's title is read only while the
// task still works on the issue: one taken off it, as its share ended or
// hid its tasks or its owner left, is no longer the team's to read.
func (r *repository) ListIssueActivities(ctx context.Context, issueID int64, limit int, after int64) ([]IssueActivityRow, error) {
	rows := []IssueActivityRow{}
	member, linked, unlinked := projectmodel.IssueActionAssigneeChanged, projectmodel.IssueActionTaskLinked, projectmodel.IssueActionTaskUnlinked
	err := r.conn(ctx).Model(&projectmodel.IssueActivity{}).
		Select("issue_activities.*, COALESCE(actors.name, '') AS actor_name, COALESCE(actors.picture, '') AS actor_picture, "+
			"COALESCE(agents.name, '') AS agent_name, "+
			"COALESCE(fu.name, fp.name, fm.name, '') AS from_name, COALESCE(tu.name, tp.name, tm.name, '') AS to_name, "+
			"COALESCE(fi.number, 0) AS from_number, COALESCE(ti.number, 0) AS to_number, "+
			"CASE WHEN lt.issue_id = issue_activities.issue_id THEN lt.title ELSE '' END AS task_title, "+
			"COALESCE(team_workspaces.name, '') AS team_workspace_name, "+
			"COALESCE(li.kind, 0) AS link_kind, COALESCE(li.title, '') AS link_title, COALESCE(li.url, '') AS link_url").
		Joins("JOIN issues ON issues.id = issue_activities.issue_id").
		Joins("LEFT JOIN users AS actors ON actors.id = issue_activities.actor_user_id").
		Joins("LEFT JOIN agents ON agents.id = issue_activities.agent_id AND issue_activities.agent_id <> 0").
		Joins("LEFT JOIN users AS fu ON fu.id = issue_activities.from_value AND issue_activities.action = ?", member).
		Joins("LEFT JOIN users AS tu ON tu.id = issue_activities.to_value AND issue_activities.action = ?", member).
		Joins("LEFT JOIN projects AS fp ON fp.id = issue_activities.from_value AND issue_activities.action = ?", projectmodel.IssueActionProjectChanged).
		Joins("LEFT JOIN projects AS tp ON tp.id = issue_activities.to_value AND issue_activities.action = ?", projectmodel.IssueActionProjectChanged).
		Joins("LEFT JOIN project_milestones AS fm ON fm.id = issue_activities.from_value AND issue_activities.action = ?", projectmodel.IssueActionMilestoneChanged).
		Joins("LEFT JOIN project_milestones AS tm ON tm.id = issue_activities.to_value AND issue_activities.action = ?", projectmodel.IssueActionMilestoneChanged).
		Joins("LEFT JOIN issues AS fi ON fi.id = issue_activities.from_value AND issue_activities.action IN ?", issueValueActions).
		Joins("LEFT JOIN issues AS ti ON ti.id = issue_activities.to_value AND issue_activities.action IN ?", issueValueActions).
		Joins("LEFT JOIN tasks AS lt ON (lt.id = issue_activities.to_value AND issue_activities.action = ?) "+
			"OR (lt.id = issue_activities.from_value AND issue_activities.action = ?)", linked, unlinked).
		Joins("LEFT JOIN issue_links AS li ON li.issue_id = issue_activities.issue_id AND ((li.id = issue_activities.to_value AND issue_activities.action = ?) "+
			"OR (li.id = issue_activities.from_value AND issue_activities.action = ?))", projectmodel.IssueActionLinkAdded, projectmodel.IssueActionLinkRemoved).
		Joins("LEFT JOIN workspaces AS curws ON curws.id = lt.workspace_id").
		Joins("LEFT JOIN workspace_shares ON "+shareOfWorkspace).
		Joins("LEFT JOIN team_workspaces ON team_workspaces.id = workspace_shares.team_workspace_id").
		Where("issue_activities.issue_id = ? AND issue_activities.id > ?", issueID, after).
		Order("issue_activities.id ASC").Limit(limit).Scan(&rows).Error
	return rows, err
}

// issueValueActions are the history actions whose values are issues.
var issueValueActions = []projectmodel.IssueAction{projectmodel.IssueActionParentChanged, projectmodel.IssueActionBlockedByAdded,
	projectmodel.IssueActionBlockedByRemoved, projectmodel.IssueActionBlocksAdded, projectmodel.IssueActionBlocksRemoved}

// ProjectIssueCounts counts the projects' issues by status.
func (r *repository) ProjectIssueCounts(ctx context.Context, projectIDs []int64) ([]ProjectIssueCount, error) {
	rows := []ProjectIssueCount{}
	if len(projectIDs) == 0 {
		return rows, nil
	}
	err := r.conn(ctx).Model(&projectmodel.Issue{}).Select("project_id, status, COUNT(*) AS n").
		Where("project_id IN ?", projectIDs).Group("project_id, status").Scan(&rows).Error
	return rows, err
}

// ProjectWorkers are the owners of the open tasks of the projects' issues,
// the latest active first in each project.
func (r *repository) ProjectWorkers(ctx context.Context, projectIDs []int64) ([]ProjectWorkerRow, error) {
	rows := []ProjectWorkerRow{}
	if len(projectIDs) == 0 {
		return rows, nil
	}
	err := r.conn(ctx).Model(&projectmodel.Issue{}).
		Select("issues.project_id, tasks.user_id, COALESCE(users.name, '') AS name, COALESCE(users.picture, '') AS picture, "+
			"MAX(tasks.updated_at) AS last_at").
		Joins("JOIN tasks ON tasks.issue_id = issues.id AND tasks.issue_id <> 0").
		Joins("LEFT JOIN users ON users.id = tasks.user_id").
		Where("issues.project_id IN ? AND tasks.status IN ?", projectIDs, projectmodel.OpenTaskStatuses).
		Group("issues.project_id, tasks.user_id, users.name, users.picture").
		Order("issues.project_id ASC, last_at DESC, tasks.user_id ASC").Scan(&rows).Error
	return rows, err
}

// openTaskOf is the issue's open task with its owner and team workspace;
// ErrNotFound when it has none.
func openTaskOf(tx *gorm.DB, issueID int64) (IssueTaskRow, error) {
	return base.First[IssueTaskRow](tx.Model(&model.Task{}).
		Select("tasks.id AS task_id, tasks.user_id, COALESCE(users.name, '') AS owner_name, COALESCE(curws.name, '') AS workspace_name, "+
			"COALESCE(team_workspaces.name, '') AS team_workspace_name").
		Joins("JOIN issues ON issues.id = tasks.issue_id").
		Joins("LEFT JOIN users ON users.id = tasks.user_id").
		Joins("LEFT JOIN workspaces AS curws ON curws.id = tasks.workspace_id").
		Joins("LEFT JOIN workspace_shares ON "+shareOfWorkspace).
		Joins("LEFT JOIN team_workspaces ON team_workspaces.id = workspace_shares.team_workspace_id").
		Where("tasks.issue_id <> 0 AND tasks.issue_id = ? AND tasks.status IN ?", issueID, projectmodel.OpenTaskStatuses).
		Order("tasks.id ASC"))
}

// issueRef is an issue's id, parent and project, read unlocked to work out
// which rows a change locks.
type issueRef struct {
	ID        int64
	ParentID  int64
	ProjectID int64
}

// subIssueIDs are the issue's sub-issues.
func subIssueIDs(tx *gorm.DB, issueID int64) ([]int64, error) {
	var ids []int64
	err := tx.Model(&projectmodel.Issue{}).Where("parent_id <> 0 AND parent_id = ?", issueID).Order("id").Pluck("id", &ids).Error
	return ids, err
}

// sameSubIssues refuses a change worked out from sub-issues read before the
// issue's row was held, when they are no longer its sub-issues: one added
// meanwhile under the issue, which holds its parent's row, would be left in
// the old project, or two levels down.
func sameSubIssues(tx *gorm.DB, iss projectmodel.Issue, read []int64) error {
	now, err := subIssueIDs(tx, iss.ID)
	if err != nil {
		return err
	}
	if !slices.Equal(now, read) {
		return &base.TeamVersionConflict{Current: iss.Version, Of: "issue"}
	}
	return nil
}

// lockIssues holds the issues' rows, in id order, and returns them by id.
func lockIssues(tx *gorm.DB, ids []int64) (map[int64]projectmodel.Issue, error) {
	var rows []projectmodel.Issue
	if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id IN ?", ids).Order("id").Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make(map[int64]projectmodel.Issue, len(rows))
	for _, row := range rows {
		out[row.ID] = row
	}
	return out, nil
}

// tasksOutsideProject counts the tasks of the issues in workspaces not on
// the project (a fork counts as its parent).
func tasksOutsideProject(tx *gorm.DB, issueIDs []int64, projectID int64) (int64, error) {
	onProject := tx.Model(&projectmodel.ProjectWorkspace{}).Select("workspace_id").Where("project_id = ?", projectID)
	var n int64
	err := tx.Model(&model.Task{}).
		Joins("JOIN workspaces AS curws ON curws.id = tasks.workspace_id").
		Where("tasks.issue_id <> 0 AND tasks.issue_id IN ?", issueIDs).
		Where("(CASE WHEN curws.fork_of_id <> 0 THEN curws.fork_of_id ELSE curws.id END) NOT IN (?)", onProject).
		Count(&n).Error
	return n, err
}

// UpdateIssue changes a team's issue from ch.Version, as a member, writing
// a history row for each change. Moving it to another project takes the
// rows of its and its sub-issues' tasks first, refusing the move while one
// is in a workspace not on that project; then the new project's row, which
// counts them against maxIssues; then the issues' rows, in id order. Its
// sub-issues move with it, and a milestone outside the new project is
// cleared. A status is set by hand only while no task is open on it.
func (r *repository) UpdateIssue(ctx context.Context, ch IssueChange, u IssueUpdate, maxIssues int64) (IssueRow, error) {
	var out IssueRow
	err := r.conn(ctx).Transaction(func(tx *gorm.DB) error {
		if _, err := base.TeamMember(tx, ch.TeamID, ch.UserID); err != nil {
			return err
		}
		ref, err := base.First[issueRef](tx.Model(&projectmodel.Issue{}).Select("id, parent_id, project_id").Where("id = ? AND team_id = ?", ch.IssueID, ch.TeamID))
		if err != nil {
			return err
		}
		project := ref.ProjectID
		if u.ProjectID != nil {
			project = *u.ProjectID
		}
		moving := project != ref.ProjectID
		subs, err := subIssueIDs(tx, ch.IssueID)
		if err != nil {
			return err
		}
		ids := []int64{ch.IssueID}
		if moving {
			ids = append(ids, subs...)
			if _, err := lockTasks(tx.Model(&model.Task{}).Where("issue_id <> 0 AND issue_id IN ?", ids)); err != nil {
				return err
			}
			n, err := tasksOutsideProject(tx, ids, project)
			if err != nil {
				return err
			}
			if n > 0 {
				return ErrIssueTasksElsewhere
			}
			if err := lockOpenProject(tx, ch.TeamID, project, int64(len(ids)), maxIssues); err != nil {
				return err
			}
		}
		lock := slices.Clone(ids)
		parent := ref.ParentID
		if u.ParentID != nil {
			parent = *u.ParentID
		}
		if parent != 0 && (parent != ref.ParentID || moving) {
			lock = append(lock, parent)
		}
		slices.Sort(lock)
		locked, err := lockIssues(tx, slices.Compact(lock))
		if err != nil {
			return err
		}
		iss := locked[ch.IssueID]
		if iss.Version != ch.Version {
			return &base.TeamVersionConflict{Current: iss.Version, Of: "issue"}
		}
		if err := sameSubIssues(tx, iss, subs); err != nil {
			return err
		}
		who := issueActor{UserID: ch.UserID, WorkspaceID: ch.ByWorkspaceID, AgentID: attribution.AgentOf(ctx).ID, At: ch.At}
		set, history, err := issueChanges(tx, iss, u, project, len(subs) > 0, locked)
		if err != nil {
			return err
		}
		if moving {
			if err := moveSubIssues(tx, subs, locked, project, who); err != nil {
				return err
			}
		}
		if len(set) > 0 {
			if err := updateIssue(tx, iss.ID, set, ch.At); err != nil {
				return err
			}
		}
		for _, h := range history {
			if err := writeIssueActivity(tx, iss, who, h.action, h.from, h.to); err != nil {
				return err
			}
		}
		out, err = base.First[IssueRow](issueRows(tx).Where("issues.id = ?", iss.ID))
		return err
	})
	return out, err
}

type issueHistory struct {
	action   projectmodel.IssueAction
	from, to int64
}

// issueChanges are the columns and history rows of an update to the locked
// issue, checked, for an issue in project after the change; hasSubs is
// whether it has sub-issues, and locked holds its new parent.
func issueChanges(tx *gorm.DB, iss projectmodel.Issue, u IssueUpdate, project int64, hasSubs bool, locked map[int64]projectmodel.Issue) (map[string]any, []issueHistory, error) {
	set := map[string]any{}
	var history []issueHistory
	edited := false
	if u.Title != nil && *u.Title != iss.Title {
		set["title"], set["title_key"], edited = *u.Title, strings.ToLower(*u.Title), true
	}
	if u.Description != nil && *u.Description != iss.Description {
		set["description"], edited = *u.Description, true
	}
	if u.SetDueDate && !sameDay(u.DueDate, iss.DueDate) {
		set["due_date"], edited = u.DueDate, true
	}
	if edited {
		history = append(history, issueHistory{action: projectmodel.IssueActionEdited})
	}
	if u.SortOrder != nil {
		set["sort_order"] = *u.SortOrder
	}
	if u.Priority != nil && *u.Priority != iss.Priority {
		set["priority"] = *u.Priority
		history = append(history, issueHistory{projectmodel.IssueActionPriorityChanged, int64(iss.Priority), int64(*u.Priority)})
	}
	if u.Status != nil && *u.Status != iss.Status {
		if _, err := openTaskOf(tx, iss.ID); !errors.Is(err, base.ErrNotFound) {
			if err == nil {
				err = ErrIssueTaskOpen
			}
			return nil, nil, err
		}
		setIssueStatus(set, iss, *u.Status, time.Now().UTC())
		history = append(history, issueHistory{projectmodel.IssueActionStatusChanged, int64(iss.Status), int64(*u.Status)})
	}
	if u.AssigneeUserID != nil && *u.AssigneeUserID != iss.AssigneeUserID {
		if err := checkAssignee(tx, iss.TeamID, *u.AssigneeUserID); err != nil {
			return nil, nil, err
		}
		set["assignee_user_id"] = *u.AssigneeUserID
		history = append(history, issueHistory{projectmodel.IssueActionAssigneeChanged, iss.AssigneeUserID, *u.AssigneeUserID})
	}
	parent := iss.ParentID
	if u.ParentID != nil {
		parent = *u.ParentID
	}
	if parent != 0 && (parent != iss.ParentID || project != iss.ProjectID) {
		p, ok := locked[parent]
		if !ok || hasSubs {
			return nil, nil, ErrIssueParent
		}
		if err := checkParent(p, iss.ID, iss.TeamID, project); err != nil {
			return nil, nil, err
		}
	}
	if parent != iss.ParentID {
		set["parent_id"] = parent
		history = append(history, issueHistory{projectmodel.IssueActionParentChanged, iss.ParentID, parent})
	}
	if project != iss.ProjectID {
		set["project_id"] = project
		history = append(history, issueHistory{projectmodel.IssueActionProjectChanged, iss.ProjectID, project})
	}
	milestone := iss.MilestoneID
	if u.MilestoneID != nil {
		milestone = *u.MilestoneID
	}
	if err := checkMilestone(tx, project, milestone); err != nil {
		if u.MilestoneID != nil || !errors.Is(err, ErrMilestoneNotInProject) {
			return nil, nil, err
		}
		// Moved out of its milestone's project, it leaves the milestone.
		milestone = 0
	}
	if milestone != iss.MilestoneID {
		set["milestone_id"] = milestone
		history = append(history, issueHistory{projectmodel.IssueActionMilestoneChanged, iss.MilestoneID, milestone})
	}
	return set, history, nil
}

// moveSubIssues moves the locked sub-issues to project with their parent,
// each leaving a milestone of another project.
func moveSubIssues(tx *gorm.DB, subs []int64, locked map[int64]projectmodel.Issue, project int64, who issueActor) error {
	for _, id := range subs {
		sub := locked[id]
		set := map[string]any{"project_id": project}
		if sub.MilestoneID != 0 {
			set["milestone_id"] = int64(0)
		}
		if err := updateIssue(tx, id, set, who.At); err != nil {
			return err
		}
		if err := writeIssueActivity(tx, sub, who, projectmodel.IssueActionProjectChanged, sub.ProjectID, project); err != nil {
			return err
		}
		if sub.MilestoneID != 0 {
			if err := writeIssueActivity(tx, sub, who, projectmodel.IssueActionMilestoneChanged, sub.MilestoneID, 0); err != nil {
				return err
			}
		}
	}
	return nil
}

// sameDay reports whether two optional days are the same.
func sameDay(a, b *time.Time) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return a.UTC().Format(time.DateOnly) == b.UTC().Format(time.DateOnly)
}

// DeleteIssue deletes a team's issue from ch.Version, as a member: the rows
// of its tasks first, which are unlinked; then its own. Its sub-issues
// become top level in the same project; its history and its edges to other
// issues, both ways, go with it.
func (r *repository) DeleteIssue(ctx context.Context, ch IssueChange) error {
	return r.conn(ctx).Transaction(func(tx *gorm.DB) error {
		if _, err := base.TeamMember(tx, ch.TeamID, ch.UserID); err != nil {
			return err
		}
		if _, err := base.First[issueRef](tx.Model(&projectmodel.Issue{}).Select("id").Where("id = ? AND team_id = ?", ch.IssueID, ch.TeamID)); err != nil {
			return err
		}
		tasks, err := lockTasks(tx.Model(&model.Task{}).Where("issue_id <> 0 AND issue_id = ?", ch.IssueID))
		if err != nil {
			return err
		}
		subs, err := subIssueIDs(tx, ch.IssueID)
		if err != nil {
			return err
		}
		// The issue's row and its sub-issues', in id order, as every change
		// to several issues takes them.
		locked, err := lockIssues(tx, slices.Sorted(slices.Values(append([]int64{ch.IssueID}, subs...))))
		if err != nil {
			return err
		}
		iss, ok := locked[ch.IssueID]
		if !ok {
			return base.ErrNotFound
		}
		if iss.Version != ch.Version {
			return &base.TeamVersionConflict{Current: iss.Version, Of: "issue"}
		}
		if err := sameSubIssues(tx, iss, subs); err != nil {
			return err
		}
		if len(tasks) > 0 {
			if err := tx.Model(&model.Task{}).Where("issue_id <> 0 AND issue_id = ?", iss.ID).UpdateColumn("issue_id", 0).Error; err != nil {
				return err
			}
		}
		who := issueActor{UserID: ch.UserID, WorkspaceID: ch.ByWorkspaceID, AgentID: attribution.AgentOf(ctx).ID, At: ch.At}
		for _, id := range subs {
			if err := updateIssue(tx, id, map[string]any{"parent_id": int64(0)}, ch.At); err != nil {
				return err
			}
			if err := writeIssueActivity(tx, projectmodel.Issue{ID: id, TeamID: iss.TeamID}, who, projectmodel.IssueActionParentChanged, iss.ID, 0); err != nil {
				return err
			}
		}
		if err := tx.Where("issue_id = ?", iss.ID).Delete(&projectmodel.IssueActivity{}).Error; err != nil {
			return err
		}
		if err := tx.Where("issue_id = ?", iss.ID).Delete(&projectmodel.IssueLink{}).Error; err != nil {
			return err
		}
		if err := tx.Where("id = ?", iss.ID).Delete(&projectmodel.Issue{}).Error; err != nil {
			return err
		}
		return deleteIssueBlockers(tx, []int64{iss.ID})
	})
}

// projectWorkspaceOf is the workspace a task in workspaceID works for on a
// project: its parent, for a fork.
func projectWorkspaceOf(tx *gorm.DB, workspaceID int64) (int64, error) {
	ws, err := base.First[model.Workspace](tx.Select("id, fork_of_id").Where("id = ?", workspaceID))
	if err != nil {
		return 0, err
	}
	if ws.ForkOfID != 0 {
		return ws.ForkOfID, nil
	}
	return ws.ID, nil
}

// CreateIssueTask creates t, a task working on a team's issue, as its
// owner, a member. It holds, in this order, the team's row (as
// AddProjectWorkspace does, so a member leaving, a share ending or hiding its
// tasks, or the team going waits for it), the workspace's (an archive
// waits), the project's (a delete waits) and the workspace's row on the
// project (taking it off waits). A workspace not on the project yet is put
// on it, as AddProjectWorkspace puts one: the share with its tasks visible,
// and the project's cap. Then the issue's row, refused while it has an open
// task or once it has moved to another project; its owner becomes the
// assignee when it has none; and the issue follows the task from its first
// status.
func (r *repository) CreateIssueTask(ctx context.Context, t model.Task, w IssueWork) (IssueWorkResult, error) {
	var out IssueWorkResult
	err := r.conn(ctx).Transaction(func(tx *gorm.DB) error {
		if err := base.LockTeam(tx, w.TeamID); err != nil {
			return err
		}
		if _, err := base.TeamMember(tx, w.TeamID, t.UserID); err != nil {
			return err
		}
		ref, err := base.First[issueRef](tx.Model(&projectmodel.Issue{}).Select("id, project_id").Where("id = ? AND team_id = ?", w.IssueID, w.TeamID))
		if err != nil {
			return err
		}
		out.ProjectID = ref.ProjectID
		mapID, err := projectWorkspaceOf(tx, t.WorkspaceID)
		if err != nil {
			return err
		}
		if err := lockRow(tx.Model(&model.Workspace{}).Where("id = ? AND archived_at IS NULL", mapID)); err != nil {
			if errors.Is(err, base.ErrNotFound) {
				return ErrWorkspaceTasksHidden
			}
			return err
		}
		if err := lockProject(tx, w.TeamID, ref.ProjectID); err != nil {
			return err
		}
		err = lockRow(tx.Model(&projectmodel.ProjectWorkspace{}).Where("project_id = ? AND workspace_id = ?", ref.ProjectID, mapID))
		if errors.Is(err, base.ErrNotFound) {
			err = mapProjectWorkspace(tx, projectmodel.ProjectWorkspace{ID: w.MapID, TeamID: w.TeamID, ProjectID: ref.ProjectID,
				WorkspaceID: mapID, UserID: t.UserID, CreatedAt: w.At}, w.MaxWorkspaces)
			out.MappedWorkspace = mapID
		}
		if err != nil {
			return err
		}
		iss, err := lockIssue(tx, w.IssueID)
		if err != nil {
			return err
		}
		if iss.ProjectID != ref.ProjectID {
			// Moved to another project meanwhile, which this workspace
			// may not be on.
			return &base.TeamVersionConflict{Current: iss.Version, Of: "issue"}
		}
		if open, err := openTaskOf(tx, iss.ID); !errors.Is(err, base.ErrNotFound) {
			if err == nil {
				err = &IssueOpenTask{OwnerName: open.OwnerName, WorkspaceName: open.ShownIn()}
			}
			return err
		}
		who := issueActor{UserID: t.UserID, WorkspaceID: t.CreatedByWorkspaceID, AgentID: attribution.AgentOf(ctx).ID, At: w.At}
		if iss.AssigneeUserID == 0 {
			if err := updateIssue(tx, iss.ID, map[string]any{"assignee_user_id": t.UserID}, w.At); err != nil {
				return err
			}
			if err := writeIssueActivity(tx, iss, who, projectmodel.IssueActionAssigneeChanged, 0, t.UserID); err != nil {
				return err
			}
		}
		if err := writeIssueActivity(tx, iss, who, projectmodel.IssueActionTaskLinked, 0, t.ID); err != nil {
			return err
		}
		t.IssueID = iss.ID
		if err := tx.Omit(clause.Associations).Create(&t).Error; err != nil {
			return err
		}
		out.Task = t
		return base.RecordTaskStateTransition(tx, t, model.TaskStateNone, model.TaskStateFromStatus(t.Status))
	})
	return out, err
}

// ShownIn names where a task works: its team workspace, else its own.
func (t IssueTaskRow) ShownIn() string {
	if t.TeamWorkspaceName != "" {
		return t.TeamWorkspaceName
	}
	return t.WorkspaceName
}

// mapProjectWorkspace puts a workspace on a project as AddProjectWorkspace
// does, in the caller's transaction, which holds the team's row and the
// project's: the share with its tasks visible, then the project's cap (max,
// 0 for none).
func mapProjectWorkspace(tx *gorm.DB, pw projectmodel.ProjectWorkspace, max int64) error {
	var n int64
	if err := tx.Model(&model.WorkspaceShare{}).
		Joins("JOIN workspaces ON workspaces.id = workspace_shares.workspace_id AND workspaces.archived_at IS NULL").
		Where("workspace_shares.team_id = ? AND workspace_shares.workspace_id = ? AND workspace_shares.user_id = ? AND workspace_shares.hide_tasks = ?",
			pw.TeamID, pw.WorkspaceID, pw.UserID, false).
		Count(&n).Error; err != nil {
		return err
	}
	if n == 0 {
		return ErrWorkspaceTasksHidden
	}
	if max > 0 {
		if err := tx.Model(&projectmodel.ProjectWorkspace{}).Where("project_id = ?", pw.ProjectID).Count(&n).Error; err != nil {
			return err
		}
		if n >= max {
			return &ProjectCapReached{Cap: CapProjectWorkspaces, Limit: max}
		}
	}
	return tx.Create(&pw).Error
}

// UnlinkIssueTask takes a task off a team's issue, as a member: the task's
// row, then the issue's. The issue is worked out from the tasks left, and
// keeps its status, worker and agent when none is.
func (r *repository) UnlinkIssueTask(ctx context.Context, ch IssueChange, taskID int64) error {
	return r.conn(ctx).Transaction(func(tx *gorm.DB) error {
		if _, err := base.TeamMember(tx, ch.TeamID, ch.UserID); err != nil {
			return err
		}
		if _, err := base.First[issueRef](tx.Model(&projectmodel.Issue{}).Select("id").Where("id = ? AND team_id = ?", ch.IssueID, ch.TeamID)); err != nil {
			return err
		}
		issues, err := unlinkTasks(tx, tx.Model(&model.Task{}).Where("id = ? AND issue_id = ?", taskID, ch.IssueID),
			issueActor{UserID: ch.UserID, WorkspaceID: ch.ByWorkspaceID, AgentID: attribution.AgentOf(ctx).ID, At: ch.At})
		if err != nil {
			return err
		}
		if len(issues) == 0 {
			return base.ErrNotFound
		}
		return nil
	})
}

// ListIssueTeams is the issues with their teams, for the live stream; an
// issue gone is left out.
func (r *repository) ListIssueTeams(ctx context.Context, issueIDs []int64) ([]projectmodel.Issue, error) {
	var rows []projectmodel.Issue
	err := r.conn(ctx).Select("id, team_id").Where("id IN ?", issueIDs).Order("id").Find(&rows).Error
	return rows, err
}
