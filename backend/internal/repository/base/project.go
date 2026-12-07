// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/agentrq/agentrq/backend/internal/data/model"
)

var (
	// ErrNoIssueKey is a team with no issue key yet, which no project can be
	// created in.
	ErrNoIssueKey = errors.New("the team has no issue key yet")
	// ErrIssueKeySet is a team whose issue key is set, to another one.
	ErrIssueKeySet = errors.New("the team's issue key is set and never changes")
	// ErrLeadNotMember is a project lead who is not in the team.
	ErrLeadNotMember = errors.New("the lead is not in the team")
	// ErrProjectLinkExists is a link the project already has.
	ErrProjectLinkExists = errors.New("the project already has the link")
	// ErrWorkspaceTasksHidden is a workspace not shared with the team, or
	// shared with its tasks held back, which cannot work on its projects.
	ErrWorkspaceTasksHidden = errors.New("the workspace is not shared with the team with its tasks visible")
)

// Caps a project change is held to, as ProjectCapReached names them.
const (
	CapProjects          = "projects"
	CapActiveProjects    = "activeProjects"
	CapProjectMilestones = "milestones"
	CapProjectLinks      = "links"
	CapProjectWorkspaces = "workspaces"
)

// ProjectCapReached is a change refused by a cap: the team's projects or
// active projects, or a project's milestones, links or workspaces. Limit is
// the cap; Need is how many the change would add, when it is issues moved
// with their sub-issues, for whom one deleted may not make room.
type ProjectCapReached struct {
	Cap   string
	Limit int64
	Need  int64
}

func (e *ProjectCapReached) Error() string {
	return fmt.Sprintf("the %s cap of %d is reached", e.Cap, e.Limit)
}

// ProjectRow is a project with its lead's and creator's names and pictures,
// empty for none or an account that is gone.
type ProjectRow struct {
	model.Project
	LeadName       string
	LeadPicture    string
	CreatorName    string
	CreatorPicture string
}

// ProjectLinkRow is a project's link with the name and picture of who added
// it; a Pano doc's title is the doc's now.
type ProjectLinkRow struct {
	model.ProjectLink
	AdderName    string
	AdderPicture string
}

// ProjectWorkspaceRow is a workspace working on a project, with its name,
// the team workspace it shows in and its owner.
type ProjectWorkspaceRow struct {
	model.ProjectWorkspace
	Name            string
	TeamWorkspaceID int64
	SharedName      string
	OwnerName       string
	OwnerPicture    string
}

// ProjectFilter searches a team's projects: NameKey, lowercased, anywhere in
// their names; any of Statuses; Limit of them after the project After.
type ProjectFilter struct {
	TeamID   int64
	NameKey  string
	Statuses []model.ProjectStatus
	Limit    int
	After    int64
}

// ProjectChange is a change to a project, a milestone or a link, as a
// member, from the version they read.
type ProjectChange struct {
	TeamID    int64
	UserID    int64
	ProjectID int64
	ID        int64
	Version   int64
	At        time.Time
}

// lockTeam holds the team's row until the transaction ends, as lockUser
// holds an account's, without moving its version: a cap on the team's
// projects is counted under it, and a share made without a team version.
// ErrNotFound when the team is gone.
func lockTeam(tx *gorm.DB, teamID int64) error {
	res := tx.Exec("UPDATE teams SET id = id WHERE id = ?", teamID)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrNotFound
	}
	return nil
}

// lockProject holds the team's project until the transaction ends, so the
// caps on its milestones, links and workspaces are counted one change at a
// time. ErrNotFound when the team has no such project.
func lockProject(tx *gorm.DB, teamID, projectID int64) error {
	res := tx.Exec("UPDATE projects SET id = id WHERE id = ? AND team_id = ?", projectID, teamID)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrNotFound
	}
	return nil
}

// hasIssueKey locks the team and reports whether it has key already, which
// setting again changes nothing, the team's version included;
// ErrIssueKeySet when it has another, whatever version the caller read.
// ErrNotFound unless the caller is in the team.
func hasIssueKey(tx *gorm.DB, teamID, callerID int64, key string) (bool, error) {
	if err := lockTeam(tx, teamID); err != nil {
		return false, err
	}
	if _, err := member(tx, teamID, callerID); err != nil {
		return false, err
	}
	t, err := first[model.Team](tx.Where("id = ?", teamID))
	if err == nil && t.IssueKey != "" && t.IssueKey != key {
		err = ErrIssueKeySet
	}
	return t.IssueKey == key, err
}

// setIssueKey gives the team, which hasIssueKey found with none, its issue
// key, recording it.
func setIssueKey(tx *gorm.DB, teamID int64, key string, act model.TeamManagementActivity) error {
	if err := tx.Exec("UPDATE teams SET issue_key = ? WHERE id = ?", key, teamID).Error; err != nil {
		return err
	}
	act.TeamID, act.Action = teamID, model.TeamActivityIssueKeySet
	act.Details = TeamActivityDetails(map[string]string{"issueKey": key})
	return record(tx, act)
}

// SetTeamIssueKey sets the team's issue key from version, as a member, and
// returns the new version; 0 when the team has that key already, which
// changes nothing. ErrIssueKeySet when it has another.
func (r *repository) SetTeamIssueKey(ctx context.Context, teamID, callerID, version int64, key string, act model.TeamManagementActivity) (int64, error) {
	var next int64
	err := r.conn(ctx).Transaction(func(tx *gorm.DB) error {
		has, err := hasIssueKey(tx, teamID, callerID, key)
		if err != nil || has {
			return err
		}
		if next, err = changeTeam(tx, teamID, callerID, version, act.CreatedAt); err != nil {
			return err
		}
		act.ActorUserID = callerID
		return setIssueKey(tx, teamID, key, act)
	})
	return next, err
}

// projectRows selects projects with their lead's and creator's names.
func projectRows(tx *gorm.DB) *gorm.DB {
	return tx.Model(&model.Project{}).
		Select("projects.*, COALESCE(leads.name, '') AS lead_name, COALESCE(leads.picture, '') AS lead_picture, " +
			"COALESCE(creators.name, '') AS creator_name, COALESCE(creators.picture, '') AS creator_picture").
		Joins("LEFT JOIN users AS leads ON leads.id = projects.lead_user_id AND projects.lead_user_id <> 0").
		Joins("LEFT JOIN users AS creators ON creators.id = projects.created_by_user_id")
}

// countProjects counts the team's projects, and those in statuses when
// statuses are given.
func countProjects(tx *gorm.DB, teamID int64, statuses []model.ProjectStatus) (int64, error) {
	var n int64
	q := tx.Model(&model.Project{}).Where("team_id = ?", teamID)
	if statuses != nil {
		q = q.Where("status IN ?", statuses)
	}
	err := q.Count(&n).Error
	return n, err
}

// checkActiveCap refuses one more active project when the team has max of
// them; 0 is no such cap.
func checkActiveCap(tx *gorm.DB, teamID, max int64) error {
	if max <= 0 {
		return nil
	}
	n, err := countProjects(tx, teamID, model.ActiveProjectStatuses)
	if err != nil {
		return err
	}
	if n >= max {
		return &ProjectCapReached{Cap: CapActiveProjects, Limit: max}
	}
	return nil
}

func activeProject(s model.ProjectStatus) bool {
	for _, a := range model.ActiveProjectStatuses {
		if s == a {
			return true
		}
	}
	return false
}

// checkLead refuses a lead who is not in the team; 0 is no lead.
func checkLead(tx *gorm.DB, teamID, leadID int64) error {
	if leadID == 0 {
		return nil
	}
	if _, err := member(tx, teamID, leadID); err != nil {
		if errors.Is(err, ErrNotFound) {
			return ErrLeadNotMember
		}
		return err
	}
	return nil
}

// lockRow holds the row q selects until the transaction ends, so a delete or
// archive of it waits for the change that read it, or runs first and leaves
// nothing to read. ErrNotFound when q selects none.
func lockRow(q *gorm.DB) error {
	res := q.UpdateColumn("id", gorm.Expr("id"))
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrNotFound
	}
	return nil
}

// nextSortOrder is one after the last of the rows q selects, so a new row
// goes last.
func nextSortOrder(q *gorm.DB) (float64, error) {
	var last *float64
	if err := q.Select("MAX(sort_order)").Scan(&last).Error; err != nil {
		return 0, err
	}
	if last == nil {
		return 1, nil
	}
	return *last + 1, nil
}

// CreateProject creates a team's project as its creator, a member, and
// returns it. The team is locked first, so two creations cannot both pass
// the caps: the team's projects (maxProjects) and its active ones
// (maxActive), each 0 for none. With issueKey, the team's key is set in the same
// change from teamVersion, and the team's new version returned (0 when it
// has that key already, which changes nothing); without, a team with no key
// refuses it (ErrNoIssueKey).
func (r *repository) CreateProject(ctx context.Context, p model.Project, issueKey string, teamVersion int64, keyAct model.TeamManagementActivity, maxProjects, maxActive int64) (ProjectRow, int64, error) {
	var out ProjectRow
	var next int64
	err := r.conn(ctx).Transaction(func(tx *gorm.DB) error {
		var err error
		if next, err = createProject(tx, p, issueKey, teamVersion, keyAct, maxProjects, maxActive); err != nil {
			return err
		}
		out, err = first[ProjectRow](projectRows(tx).Where("projects.id = ?", p.ID))
		return err
	})
	return out, next, err
}

// CreateProjectWithWorkspace is CreateProject that also puts pw's
// workspace on the new project in the same transaction, as
// AddProjectWorkspace would with its cap maxWorkspaces: so a workspace not
// shared with the team with its tasks visible refuses the project too
// (ErrWorkspaceTasksHidden), and the project is never left without the
// workspace that made it.
func (r *repository) CreateProjectWithWorkspace(ctx context.Context, p model.Project, issueKey string, teamVersion int64, keyAct model.TeamManagementActivity, maxProjects, maxActive int64, pw model.ProjectWorkspace, maxWorkspaces int64) (ProjectRow, int64, error) {
	var out ProjectRow
	var next int64
	err := r.conn(ctx).Transaction(func(tx *gorm.DB) error {
		var err error
		if next, err = createProject(tx, p, issueKey, teamVersion, keyAct, maxProjects, maxActive); err != nil {
			return err
		}
		pw.TeamID, pw.ProjectID, pw.UserID = p.TeamID, p.ID, p.CreatedByUserID
		if _, err := addProjectWorkspace(tx, pw, maxWorkspaces); err != nil {
			return err
		}
		out, err = first[ProjectRow](projectRows(tx).Where("projects.id = ?", p.ID))
		return err
	})
	return out, next, err
}

// createProject creates p in tx, under the team's lock, as CreateProject
// describes, and returns the team's new version when it set the key.
func createProject(tx *gorm.DB, p model.Project, issueKey string, teamVersion int64, keyAct model.TeamManagementActivity, maxProjects, maxActive int64) (int64, error) {
	var next int64
	has := true // no key to set
	var err error
	if issueKey != "" {
		has, err = hasIssueKey(tx, p.TeamID, p.CreatedByUserID, issueKey)
	} else {
		if err = lockTeam(tx, p.TeamID); err == nil {
			_, err = member(tx, p.TeamID, p.CreatedByUserID)
		}
	}
	if err != nil {
		return 0, err
	}
	if !has {
		if next, err = changeTeam(tx, p.TeamID, p.CreatedByUserID, teamVersion, p.CreatedAt); err != nil {
			return 0, err
		}
		keyAct.ActorUserID = p.CreatedByUserID
		if err := setIssueKey(tx, p.TeamID, issueKey, keyAct); err != nil {
			return 0, err
		}
	}
	t, err := first[model.Team](tx.Where("id = ?", p.TeamID))
	if err != nil {
		return 0, err
	}
	if t.IssueKey == "" {
		return 0, ErrNoIssueKey
	}
	n, err := countProjects(tx, p.TeamID, nil)
	if err != nil {
		return 0, err
	}
	if maxProjects > 0 && n >= maxProjects {
		return 0, &ProjectCapReached{Cap: CapProjects, Limit: maxProjects}
	}
	if activeProject(p.Status) {
		if err := checkActiveCap(tx, p.TeamID, maxActive); err != nil {
			return 0, err
		}
	}
	if err := checkLead(tx, p.TeamID, p.LeadUserID); err != nil {
		return 0, err
	}
	if p.SortOrder, err = nextSortOrder(tx.Model(&model.Project{}).Where("team_id = ?", p.TeamID)); err != nil {
		return 0, err
	}
	p.Version = 1
	return next, tx.Create(&p).Error
}

// GetProject is a team's project, for a member; ErrNotFound when the user
// is not in the team or it has no such project.
func (r *repository) GetProject(ctx context.Context, userID, teamID, projectID int64) (ProjectRow, error) {
	return first[ProjectRow](projectRows(r.conn(ctx)).
		Joins("JOIN team_members ON team_members.team_id = projects.team_id AND team_members.user_id = ?", userID).
		Where("projects.id = ? AND projects.team_id = ?", projectID, teamID))
}

// SearchProjects returns up to Limit of a team's projects the filter
// matches, by their order on the list, after the project After; none when
// the team has no such project.
func (r *repository) SearchProjects(ctx context.Context, f ProjectFilter) ([]ProjectRow, error) {
	rows := []ProjectRow{}
	q := projectRows(r.conn(ctx)).Where("projects.team_id = ? AND projects.status IN ?", f.TeamID, f.Statuses)
	if f.NameKey != "" {
		q = q.Where(`projects.name_key LIKE ? ESCAPE '\'`, "%"+likeEscaper.Replace(f.NameKey)+"%")
	}
	if f.After != 0 {
		after, err := first[model.Project](r.conn(ctx).Where("id = ? AND team_id = ?", f.After, f.TeamID))
		if errors.Is(err, ErrNotFound) {
			return rows, nil
		}
		if err != nil {
			return nil, err
		}
		q = q.Where("(projects.sort_order > ? OR (projects.sort_order = ? AND projects.id > ?))", after.SortOrder, after.SortOrder, after.ID)
	}
	err := q.Order("projects.sort_order ASC, projects.id ASC").Limit(f.Limit).Scan(&rows).Error
	return rows, err
}

// CountTeamProjects is how many projects the team has, and how many of
// them are active.
func (r *repository) CountTeamProjects(ctx context.Context, teamID int64) (int64, int64, error) {
	all, err := countProjects(r.conn(ctx), teamID, nil)
	if err != nil {
		return 0, 0, err
	}
	active, err := countProjects(r.conn(ctx), teamID, model.ActiveProjectStatuses)
	return all, active, err
}

// versionConflict is the error of a versioned write to the row q selects
// (a project or a milestone, of) that changed nothing: ErrNotFound when the
// row is gone, else a conflict carrying its version now.
func versionConflict(q *gorm.DB, of string) error {
	var versions []int64
	if err := q.Limit(1).Pluck("version", &versions).Error; err != nil {
		return err
	}
	if len(versions) == 0 {
		return ErrNotFound
	}
	return &TeamVersionConflict{Current: versions[0], Of: of}
}

// UpdateProject sets a project's columns from ch.Version, as a member, and
// returns it. A status that makes it active again is counted against the
// team's active cap (maxActive, 0 is none) under the team's lock, taken
// first. A lead must be in the team, read under the same lock, so a removal
// cannot land between the check and the write.
func (r *repository) UpdateProject(ctx context.Context, ch ProjectChange, columns map[string]any, maxActive int64) (ProjectRow, error) {
	var out ProjectRow
	err := r.conn(ctx).Transaction(func(tx *gorm.DB) error {
		status, setsStatus := columns["status"].(model.ProjectStatus)
		reopens := setsStatus && activeProject(status)
		lead, setsLead := columns["lead_user_id"].(int64)
		if reopens || setsLead && lead != 0 {
			if err := lockTeam(tx, ch.TeamID); err != nil {
				return err
			}
		}
		if _, err := member(tx, ch.TeamID, ch.UserID); err != nil {
			return err
		}
		cur, err := first[model.Project](tx.Where("id = ? AND team_id = ?", ch.ProjectID, ch.TeamID))
		if err != nil {
			return err
		}
		if reopens && !activeProject(cur.Status) {
			if err := checkActiveCap(tx, ch.TeamID, maxActive); err != nil {
				return err
			}
		}
		if err := checkLead(tx, ch.TeamID, lead); err != nil {
			return err
		}
		set := map[string]any{"version": gorm.Expr("version + 1"), "updated_at": ch.At}
		for k, v := range columns {
			set[k] = v
		}
		res := tx.Model(&model.Project{}).Where("id = ? AND team_id = ? AND version = ?", ch.ProjectID, ch.TeamID, ch.Version).Updates(set)
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return versionConflict(tx.Model(&model.Project{}).Where("id = ? AND team_id = ?", ch.ProjectID, ch.TeamID), "project")
		}
		out, err = first[ProjectRow](projectRows(tx).Where("projects.id = ?", ch.ProjectID))
		return err
	})
	return out, err
}

// clearTaskIssues takes the locked tasks off their issues, which are going.
func clearTaskIssues(tx *gorm.DB, tasks []model.Task) error {
	if len(tasks) == 0 {
		return nil
	}
	ids := make([]int64, len(tasks))
	for i, t := range tasks {
		ids[i] = t.ID
	}
	return tx.Model(&model.Task{}).Where("id IN ?", ids).UpdateColumn("issue_id", 0).Error
}

// deleteProjectParts deletes a project's milestones, links, workspaces and
// event triggers, and its issues with their history and their edges to
// other issues, both ways: those after the issues, which an edge added
// meanwhile held.
func deleteProjectParts(tx *gorm.DB, projectID int64) error {
	if err := deleteProjectTriggers(tx, projectID); err != nil {
		return err
	}
	var ids []int64
	if err := tx.Model(&model.Issue{}).Where("project_id = ?", projectID).Order("id").Pluck("id", &ids).Error; err != nil {
		return err
	}
	issues := tx.Model(&model.Issue{}).Select("id").Where("project_id = ?", projectID)
	if err := tx.Where("issue_id IN (?)", issues).Delete(&model.IssueActivity{}).Error; err != nil {
		return err
	}
	if err := tx.Where("issue_id IN (?)", issues).Delete(&model.IssueLink{}).Error; err != nil {
		return err
	}
	for _, m := range []any{&model.Issue{}, &model.ProjectMilestone{}, &model.ProjectLink{}, &model.ProjectWorkspace{}} {
		if err := tx.Where("project_id = ?", projectID).Delete(m).Error; err != nil {
			return err
		}
	}
	// An issue moved out of the project meanwhile was not deleted, and keeps
	// its edges.
	var kept []int64
	if len(ids) > 0 {
		if err := tx.Model(&model.Issue{}).Where("id IN ?", ids).Pluck("id", &kept).Error; err != nil {
			return err
		}
	}
	return deleteIssueBlockers(tx, slices.DeleteFunc(ids, func(id int64) bool { return slices.Contains(kept, id) }))
}

// deleteTeamProjects deletes a team's projects with their milestones,
// links, workspaces, event triggers and issues, and takes its members' tasks
// off those issues, as the team goes; the tasks stay, they are their owners'.
// The tasks' rows are taken first, as every change to tasks and projects
// takes them. Then the projects go: a part or issue being added holds its
// project's row, so it commits before that delete and is deleted after it.
// Their event triggers go just before them, found through them; saving one
// holds the team's row, which the team's delete holds already.
func deleteTeamProjects(tx *gorm.DB, teamID int64) error {
	onIssues := func() *gorm.DB {
		return tx.Model(&model.Task{}).Where("issue_id <> 0 AND issue_id IN (?)", teamIssues(tx, teamID))
	}
	if _, err := lockTasks(onIssues()); err != nil {
		return err
	}
	if err := deleteTeamProjectTriggers(tx, teamID, 0); err != nil {
		return err
	}
	if err := tx.Where("team_id = ?", teamID).Delete(&model.Project{}).Error; err != nil {
		return err
	}
	if err := onIssues().UpdateColumn("issue_id", 0).Error; err != nil {
		return err
	}
	for _, m := range []any{&model.IssueActivity{}, &model.IssueLink{}, &model.Issue{}, &model.IssueBlocker{}, &model.TeamIssueCounter{}, &model.ProjectMilestone{},
		&model.ProjectLink{}, &model.ProjectWorkspace{}} {
		if err := tx.Where("team_id = ?", teamID).Delete(m).Error; err != nil {
			return err
		}
	}
	return nil
}

// DeleteProject deletes a team's project from ch.Version, as a member, with
// its milestones, links, workspaces and issues: the rows of the tasks
// working on its issues first, which are unlinked; then the project's, and
// any task a change holding it started on one of them meanwhile.
func (r *repository) DeleteProject(ctx context.Context, ch ProjectChange) error {
	return r.conn(ctx).Transaction(func(tx *gorm.DB) error {
		if _, err := member(tx, ch.TeamID, ch.UserID); err != nil {
			return err
		}
		issues := tx.Model(&model.Issue{}).Select("id").Where("project_id = ? AND team_id = ?", ch.ProjectID, ch.TeamID)
		if _, err := lockTasks(tx.Model(&model.Task{}).Where("issue_id <> 0 AND issue_id IN (?)", issues)); err != nil {
			return err
		}
		res := tx.Where("id = ? AND team_id = ? AND version = ?", ch.ProjectID, ch.TeamID, ch.Version).Delete(&model.Project{})
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return versionConflict(tx.Model(&model.Project{}).Where("id = ? AND team_id = ?", ch.ProjectID, ch.TeamID), "project")
		}
		// Read again: a task started on one of its issues meanwhile held the
		// project's row, so it is in now, and leaves the issue too.
		tasks, err := lockTasks(tx.Model(&model.Task{}).Where("issue_id <> 0 AND issue_id IN (?)", issues))
		if err != nil {
			return err
		}
		if err := clearTaskIssues(tx, tasks); err != nil {
			return err
		}
		return deleteProjectParts(tx, ch.ProjectID)
	})
}

// ── Milestones ───────────────────────────────────────────────────────────────

// CreateProjectMilestone adds a milestone to a team's project as a member,
// last, unless the project has max of them (0 is no cap), counted under
// the project's lock.
func (r *repository) CreateProjectMilestone(ctx context.Context, m model.ProjectMilestone, userID, max int64) (model.ProjectMilestone, error) {
	err := r.conn(ctx).Transaction(func(tx *gorm.DB) error {
		if _, err := member(tx, m.TeamID, userID); err != nil {
			return err
		}
		if err := lockProject(tx, m.TeamID, m.ProjectID); err != nil {
			return err
		}
		if max > 0 {
			var n int64
			if err := tx.Model(&model.ProjectMilestone{}).Where("project_id = ?", m.ProjectID).Count(&n).Error; err != nil {
				return err
			}
			if n >= max {
				return &ProjectCapReached{Cap: CapProjectMilestones, Limit: max}
			}
		}
		var err error
		if m.SortOrder, err = nextSortOrder(tx.Model(&model.ProjectMilestone{}).Where("project_id = ?", m.ProjectID)); err != nil {
			return err
		}
		m.Version = 1
		return tx.Create(&m).Error
	})
	return m, err
}

// ListProjectMilestones is a project's milestones, in their order.
func (r *repository) ListProjectMilestones(ctx context.Context, projectID int64) ([]model.ProjectMilestone, error) {
	rows := []model.ProjectMilestone{}
	err := r.conn(ctx).Where("project_id = ?", projectID).Order("sort_order ASC, id ASC").Find(&rows).Error
	return rows, err
}

// UpdateProjectMilestone sets a milestone's columns from ch.Version, as a
// member, and returns it.
func (r *repository) UpdateProjectMilestone(ctx context.Context, ch ProjectChange, columns map[string]any) (model.ProjectMilestone, error) {
	var out model.ProjectMilestone
	err := r.conn(ctx).Transaction(func(tx *gorm.DB) error {
		if _, err := member(tx, ch.TeamID, ch.UserID); err != nil {
			return err
		}
		set := map[string]any{"version": gorm.Expr("version + 1"), "updated_at": ch.At}
		for k, v := range columns {
			set[k] = v
		}
		res := tx.Model(&model.ProjectMilestone{}).
			Where("id = ? AND project_id = ? AND team_id = ? AND version = ?", ch.ID, ch.ProjectID, ch.TeamID, ch.Version).Updates(set)
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return versionConflict(tx.Model(&model.ProjectMilestone{}).Where("id = ? AND project_id = ? AND team_id = ?", ch.ID, ch.ProjectID, ch.TeamID), "milestone")
		}
		var err error
		out, err = first[model.ProjectMilestone](tx.Where("id = ?", ch.ID))
		return err
	})
	return out, err
}

// DeleteProjectMilestone deletes a milestone from ch.Version, as a member.
func (r *repository) DeleteProjectMilestone(ctx context.Context, ch ProjectChange) error {
	return r.conn(ctx).Transaction(func(tx *gorm.DB) error {
		if _, err := member(tx, ch.TeamID, ch.UserID); err != nil {
			return err
		}
		res := tx.Where("id = ? AND project_id = ? AND team_id = ? AND version = ?", ch.ID, ch.ProjectID, ch.TeamID, ch.Version).Delete(&model.ProjectMilestone{})
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return versionConflict(tx.Model(&model.ProjectMilestone{}).Where("id = ? AND project_id = ? AND team_id = ?", ch.ID, ch.ProjectID, ch.TeamID), "milestone")
		}
		// Its issues keep their project and lose the milestone, their rows
		// taken in id order.
		var ids []int64
		if err := tx.Model(&model.Issue{}).Where("milestone_id <> 0 AND milestone_id = ?", ch.ID).Order("id").Pluck("id", &ids).Error; err != nil {
			return err
		}
		for _, id := range ids {
			if err := updateIssue(tx, id, map[string]any{"milestone_id": int64(0)}, ch.At); err != nil {
				return err
			}
		}
		return nil
	})
}

// ── Links ────────────────────────────────────────────────────────────────────

// projectLinkRows selects a project's links with who added them, a Pano
// doc's title as the doc has it now, and no doc that is gone or expired.
func projectLinkRows(tx *gorm.DB, now time.Time) *gorm.DB {
	return tx.Model(&model.ProjectLink{}).
		Select("project_links.id, project_links.team_id, project_links.project_id, project_links.kind, project_links.provider, "+
			"project_links.url, project_links.target_id, project_links.key_hash, "+
			"COALESCE(pano_docs.title, project_links.title) AS title, project_links.user_id, project_links.by_workspace_id, "+
			"project_links.sort_order, project_links.created_at, "+
			"COALESCE(users.name, '') AS adder_name, COALESCE(users.picture, '') AS adder_picture").
		Joins("LEFT JOIN pano_docs ON pano_docs.id = project_links.target_id AND project_links.kind = ?", model.LinkKindPano).
		Joins("LEFT JOIN users ON users.id = project_links.user_id").
		Where("(project_links.kind <> ? OR pano_docs.expires_at > ?)", model.LinkKindPano, now)
}

// linkPanoDoc readies a member's link to a Pano doc in a team, under the
// team's lock and the doc's, so an unshare or a delete cannot leave the
// link behind: the doc must not have expired at now, and be userID's own or
// shared with the team. Their own doc is shared with the team here, recorded
// with shareAct; shared reports a share made. It returns the doc's title.
func linkPanoDoc(tx *gorm.DB, teamID, userID, docID int64, now time.Time, share model.PanoDocShare, shareAct model.TeamManagementActivity) (title string, shared bool, err error) {
	if err := lockTeam(tx, teamID); err != nil {
		return "", false, err
	}
	if err := lockRow(tx.Model(&model.PanoDoc{}).Where("id = ? AND expires_at > ?", docID, now)); err != nil {
		return "", false, err
	}
	d, err := first[model.PanoDoc](tx.Select("id, user_id, title").Where("id = ?", docID))
	if err != nil {
		return "", false, err
	}
	if _, err := member(tx, teamID, userID); err != nil {
		return "", false, err
	}
	if d.UserID != userID {
		_, err := first[model.PanoDocShare](tx.Where("team_id = ? AND doc_id = ?", teamID, docID))
		return d.Title, false, err
	}
	share.TeamID, share.DocID, share.UserID = teamID, docID, userID
	res := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&share)
	if res.Error != nil {
		return "", false, res.Error
	}
	if res.RowsAffected > 0 {
		shareAct.TeamID, shareAct.ActorUserID, shareAct.Action = teamID, userID, model.TeamActivityPanoShared
		if err := record(tx, shareAct); err != nil {
			return "", false, err
		}
	}
	return d.Title, res.RowsAffected > 0, nil
}

// AddProjectLink adds a link to a team's project as its adder, a member,
// last, unless the project has it (ErrProjectLinkExists) or max links (0 is
// no cap), counted under the project's lock. A Pano doc is linked only if it
// has not expired at now, and is the adder's own or shared with the team,
// read under the team's lock and the doc's, so an unshare or a delete cannot
// leave the link behind. The adder's own doc is shared with the team in the
// same change, recorded with shareAct; shared reports a share made.
func (r *repository) AddProjectLink(ctx context.Context, l model.ProjectLink, max int64, share model.PanoDocShare, shareAct model.TeamManagementActivity, now time.Time) (out ProjectLinkRow, shared bool, err error) {
	err = r.conn(ctx).Transaction(func(tx *gorm.DB) error {
		if l.Kind == model.LinkKindPano {
			title, made, err := linkPanoDoc(tx, l.TeamID, l.UserID, l.TargetID, now, share, shareAct)
			if err != nil {
				return err
			}
			if l.Title == "" {
				l.Title = title
			}
			shared = made
		} else if _, err := member(tx, l.TeamID, l.UserID); err != nil {
			return err
		}
		if err := lockProject(tx, l.TeamID, l.ProjectID); err != nil {
			return err
		}
		// One the project has is that, not a cap reached.
		var n int64
		if err := tx.Model(&model.ProjectLink{}).Where("project_id = ? AND key_hash = ?", l.ProjectID, l.KeyHash).Count(&n).Error; err != nil {
			return err
		}
		if n > 0 {
			return ErrProjectLinkExists
		}
		if max > 0 {
			if err := tx.Model(&model.ProjectLink{}).Where("project_id = ?", l.ProjectID).Count(&n).Error; err != nil {
				return err
			}
			if n >= max {
				return &ProjectCapReached{Cap: CapProjectLinks, Limit: max}
			}
		}
		var err error
		if l.SortOrder, err = nextSortOrder(tx.Model(&model.ProjectLink{}).Where("project_id = ?", l.ProjectID)); err != nil {
			return err
		}
		if err := tx.Create(&l).Error; err != nil {
			return err
		}
		out, err = first[ProjectLinkRow](projectLinkRows(tx, now).Where("project_links.id = ?", l.ID))
		return err
	})
	if err != nil {
		return ProjectLinkRow{}, false, err
	}
	return out, shared, nil
}

// ListProjectLinks is a project's links, in their order, without docs gone
// or expired by now.
func (r *repository) ListProjectLinks(ctx context.Context, projectID int64, now time.Time) ([]ProjectLinkRow, error) {
	rows := []ProjectLinkRow{}
	err := projectLinkRows(r.conn(ctx), now).Where("project_links.project_id = ?", projectID).
		Order("project_links.sort_order ASC, project_links.id ASC").Scan(&rows).Error
	return rows, err
}

// RemoveProjectLink removes a link from a team's project, as a member. A
// Pano doc it shared stays shared.
func (r *repository) RemoveProjectLink(ctx context.Context, ch ProjectChange) error {
	return r.conn(ctx).Transaction(func(tx *gorm.DB) error {
		if _, err := member(tx, ch.TeamID, ch.UserID); err != nil {
			return err
		}
		res := tx.Where("id = ? AND project_id = ? AND team_id = ?", ch.ID, ch.ProjectID, ch.TeamID).Delete(&model.ProjectLink{})
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return ErrNotFound
		}
		return nil
	})
}

// ── Workspaces ───────────────────────────────────────────────────────────────

// projectWorkspaceRows selects the workspaces working on projects, with
// their team workspace and owner.
func projectWorkspaceRows(tx *gorm.DB) *gorm.DB {
	return tx.Model(&model.ProjectWorkspace{}).
		Select("project_workspaces.*, workspaces.name, workspace_shares.team_workspace_id, " +
			"COALESCE(team_workspaces.name, '') AS shared_name, " +
			"COALESCE(users.name, '') AS owner_name, COALESCE(users.picture, '') AS owner_picture").
		Joins("JOIN workspaces ON workspaces.id = project_workspaces.workspace_id").
		Joins("JOIN workspace_shares ON workspace_shares.team_id = project_workspaces.team_id AND workspace_shares.workspace_id = project_workspaces.workspace_id").
		Joins("LEFT JOIN team_workspaces ON team_workspaces.id = workspace_shares.team_workspace_id").
		Joins("LEFT JOIN users ON users.id = project_workspaces.user_id")
}

// AddProjectWorkspace puts one of its owner's workspaces to work on a
// team's project, the parent for a fork, unless the project has max of them
// (0 is no cap). The workspace must be the owner's, not archived, and shared
// with the team with its tasks visible (ErrWorkspaceTasksHidden), read under
// the team's lock and the workspace's, so a share ending, or the workspace
// archived or deleted, meanwhile cannot leave the row behind; then the
// project's lock for the cap. Adding it again changes nothing.
func (r *repository) AddProjectWorkspace(ctx context.Context, pw model.ProjectWorkspace, max int64) (ProjectWorkspaceRow, error) {
	var out ProjectWorkspaceRow
	err := r.conn(ctx).Transaction(func(tx *gorm.DB) error {
		var err error
		out, err = addProjectWorkspace(tx, pw, max)
		return err
	})
	return out, err
}

// addProjectWorkspace puts pw's workspace on its project in tx, under the
// locks AddProjectWorkspace describes.
func addProjectWorkspace(tx *gorm.DB, pw model.ProjectWorkspace, max int64) (ProjectWorkspaceRow, error) {
	var out ProjectWorkspaceRow
	if err := lockTeam(tx, pw.TeamID); err != nil {
		return out, err
	}
	if _, err := member(tx, pw.TeamID, pw.UserID); err != nil {
		return out, err
	}
	ws, err := first[model.Workspace](tx.Where("id = ? AND user_id = ? AND archived_at IS NULL", pw.WorkspaceID, pw.UserID))
	if err != nil {
		return out, err
	}
	if ws.ForkOfID != 0 {
		pw.WorkspaceID = ws.ForkOfID
	}
	if err := lockRow(tx.Model(&model.Workspace{}).Where("id = ? AND user_id = ? AND archived_at IS NULL", pw.WorkspaceID, pw.UserID)); err != nil {
		return out, err
	}
	var n int64
	if err := tx.Model(&model.WorkspaceShare{}).
		Joins("JOIN workspaces ON workspaces.id = workspace_shares.workspace_id AND workspaces.archived_at IS NULL").
		Where("workspace_shares.team_id = ? AND workspace_shares.workspace_id = ? AND workspace_shares.user_id = ? AND workspace_shares.hide_tasks = ?",
			pw.TeamID, pw.WorkspaceID, pw.UserID, false).
		Count(&n).Error; err != nil {
		return out, err
	}
	if n == 0 {
		return out, ErrWorkspaceTasksHidden
	}
	if err := lockProject(tx, pw.TeamID, pw.ProjectID); err != nil {
		return out, err
	}
	read := projectWorkspaceRows(tx).Where("project_workspaces.project_id = ? AND project_workspaces.workspace_id = ?", pw.ProjectID, pw.WorkspaceID)
	if out, err = first[ProjectWorkspaceRow](read); !errors.Is(err, ErrNotFound) {
		// Already on it, or a failed read.
		return out, err
	}
	if max > 0 {
		if err := tx.Model(&model.ProjectWorkspace{}).Where("project_id = ?", pw.ProjectID).Count(&n).Error; err != nil {
			return out, err
		}
		if n >= max {
			return out, &ProjectCapReached{Cap: CapProjectWorkspaces, Limit: max}
		}
	}
	if err := tx.Create(&pw).Error; err != nil {
		return out, err
	}
	return first[ProjectWorkspaceRow](projectWorkspaceRows(tx).
		Where("project_workspaces.project_id = ? AND project_workspaces.workspace_id = ?", pw.ProjectID, pw.WorkspaceID))
}

// WorkspaceProjectRow is a project a workspace works on, with its team's
// issue key.
type WorkspaceProjectRow struct {
	model.Project
	TeamKey string
}

// ListWorkspaceProjects is the projects the owner's workspace is on, its
// parent's for a fork, archived ones included, by team and then their order
// on the team's list. It reads the mapping rows only: whether the team may
// still read the workspace's tasks is the caller's to check.
func (r *repository) ListWorkspaceProjects(ctx context.Context, workspaceID, userID int64) ([]WorkspaceProjectRow, error) {
	rows := []WorkspaceProjectRow{}
	on := r.conn(ctx).Model(&model.Workspace{}).
		Select("CASE WHEN fork_of_id <> 0 THEN fork_of_id ELSE id END").
		Where("id = ? AND user_id = ?", workspaceID, userID)
	err := r.conn(ctx).Model(&model.Project{}).
		Select("projects.*, teams.issue_key AS team_key").
		Joins("JOIN project_workspaces ON project_workspaces.project_id = projects.id").
		Joins("JOIN teams ON teams.id = projects.team_id").
		Where("project_workspaces.workspace_id IN (?) AND project_workspaces.user_id = ?", on, userID).
		Order("projects.team_id ASC, projects.sort_order ASC, projects.id ASC").
		Scan(&rows).Error
	return rows, err
}

// ListProjectWorkspaces is the workspaces working on a project, by their
// team workspace's name, then name.
func (r *repository) ListProjectWorkspaces(ctx context.Context, projectID int64) ([]ProjectWorkspaceRow, error) {
	rows := []ProjectWorkspaceRow{}
	err := projectWorkspaceRows(r.conn(ctx)).Where("project_workspaces.project_id = ?", projectID).
		Order("team_workspaces.name_key ASC, workspaces.name ASC, project_workspaces.id ASC").Scan(&rows).Error
	return rows, err
}

// RemoveProjectWorkspace takes a workspace off a team's project, as its
// owner, the one who added it; a fork names its parent. ErrNotFound for
// anyone else, as for a workspace not on it.
func (r *repository) RemoveProjectWorkspace(ctx context.Context, ch ProjectChange) error {
	return r.conn(ctx).Transaction(func(tx *gorm.DB) error {
		if _, err := member(tx, ch.TeamID, ch.UserID); err != nil {
			return err
		}
		workspaceID := ch.ID
		ws, err := first[model.Workspace](tx.Where("id = ? AND user_id = ?", ch.ID, ch.UserID))
		switch {
		case err == nil && ws.ForkOfID != 0:
			workspaceID = ws.ForkOfID
		case err != nil && !errors.Is(err, ErrNotFound):
			return err
		}
		// The row first: a task being started in the workspace holds it, so
		// it is counted once in.
		row := tx.Model(&model.ProjectWorkspace{}).Where("project_id = ? AND team_id = ? AND workspace_id = ? AND user_id = ?",
			ch.ProjectID, ch.TeamID, workspaceID, ch.UserID)
		if err := lockRow(row); err != nil {
			return err
		}
		var linked int64
		if err := tx.Model(&model.Task{}).
			Where("issue_id <> 0 AND issue_id IN (?)", tx.Model(&model.Issue{}).Select("id").Where("project_id = ?", ch.ProjectID)).
			Where("workspace_id IN (?)", workspaceAndForks(tx, workspaceID)).Count(&linked).Error; err != nil {
			return err
		}
		if linked > 0 {
			return ErrProjectWorkspaceInUse
		}
		return tx.Where("project_id = ? AND team_id = ? AND workspace_id = ? AND user_id = ?", ch.ProjectID, ch.TeamID, workspaceID, ch.UserID).
			Delete(&model.ProjectWorkspace{}).Error
	})
}

// ── Clean-up ─────────────────────────────────────────────────────────────────

// dropMemberProjects clears what a member leaving the team held on its
// projects: their tasks on its issues (unlinked, put down to callerID), their
// assignments and their being an issue's worker, their lead, their
// workspaces, their event triggers into its projects, and the links to their
// Pano docs shared with it. Run it before their shares go. The rows go in the
// one order: the tasks', the projects', then every issue's it changes, in id
// order.
func dropMemberProjects(tx *gorm.DB, teamID, callerID, userID int64, at time.Time) error {
	mine := func() *gorm.DB {
		return tx.Model(&model.Task{}).Where("user_id = ? AND issue_id <> 0 AND issue_id IN (?)", userID, teamIssues(tx, teamID))
	}
	tasks, err := lockTasks(mine())
	if err != nil {
		return err
	}
	if err := tx.Model(&model.Project{}).Where("team_id = ? AND lead_user_id = ?", teamID, userID).
		Updates(map[string]any{"lead_user_id": 0, "version": gorm.Expr("version + 1"), "updated_at": at}).Error; err != nil {
		return err
	}
	var assigned, worked []int64
	if err := tx.Model(&model.Issue{}).Where("team_id = ? AND assignee_user_id <> 0 AND assignee_user_id = ?", teamID, userID).
		Order("id").Pluck("id", &assigned).Error; err != nil {
		return err
	}
	workedOn := func() error {
		worked = nil
		return tx.Model(&model.Issue{}).Where("team_id = ? AND worker_user_id = ?", teamID, userID).Order("id").Pluck("id", &worked).Error
	}
	if err := workedOn(); err != nil {
		return err
	}
	lock := append(slices.Clone(assigned), worked...)
	for _, t := range tasks {
		lock = append(lock, t.IssueID)
	}
	slices.Sort(lock)
	if _, err := lockIssues(tx, slices.Compact(lock)); err != nil {
		return err
	}
	if _, err := unlinkTasks(tx, mine(), issueActor{UserID: callerID, At: at}); err != nil {
		return err
	}
	// Still their issues once their tasks are off them, which keep their
	// last worker when no task is left.
	if err := workedOn(); err != nil {
		return err
	}
	for _, id := range slices.Compact(slices.Sorted(slices.Values(append(slices.Clone(assigned), worked...)))) {
		set := map[string]any{}
		if slices.Contains(assigned, id) {
			set["assignee_user_id"] = int64(0)
		}
		if slices.Contains(worked, id) {
			set["worker_user_id"] = int64(0)
		}
		if err := updateIssue(tx, id, set, at); err != nil {
			return err
		}
		if !slices.Contains(assigned, id) {
			continue
		}
		if err := writeIssueActivity(tx, model.Issue{ID: id, TeamID: teamID}, issueActor{UserID: callerID, At: at},
			model.IssueActionAssigneeChanged, userID, 0); err != nil {
			return err
		}
	}
	if err := tx.Where("team_id = ? AND user_id = ?", teamID, userID).Delete(&model.ProjectWorkspace{}).Error; err != nil {
		return err
	}
	if err := deleteTeamProjectTriggers(tx, teamID, userID); err != nil {
		return err
	}
	docs := tx.Model(&model.PanoDocShare{}).Select("doc_id").Where("team_id = ? AND user_id = ?", teamID, userID)
	if err := tx.Where("team_id = ? AND kind = ? AND target_id IN (?)", teamID, model.LinkKindPano, docs).Delete(&model.ProjectLink{}).Error; err != nil {
		return err
	}
	return tx.Where("target_id <> 0 AND team_id = ? AND kind = ? AND target_id IN (?)", teamID, model.LinkKindPano, docs).Delete(&model.IssueLink{}).Error
}

// dropWorkspaceProjects takes a workspace off the team's projects, when its
// share ends or starts holding its tasks back, and its tasks and its forks'
// off the team's issues, put down to its owner, userID.
func dropWorkspaceProjects(tx *gorm.DB, teamID, workspaceID, userID int64, at time.Time) error {
	if err := unlinkWorkspaceTasks(tx, workspaceID, teamID, issueActor{UserID: userID, At: at}); err != nil {
		return err
	}
	return tx.Where("team_id = ? AND workspace_id = ?", teamID, workspaceID).Delete(&model.ProjectWorkspace{}).Error
}

// dropPanoDocLinks removes the project and issue links to a Pano doc, in
// one team when teamID is set (an unshare), or in every team (the doc
// deleted).
func dropPanoDocLinks(tx *gorm.DB, teamID, docID int64) error {
	for _, m := range []any{&model.ProjectLink{}, &model.IssueLink{}} {
		q := tx.Where("target_id <> 0 AND target_id = ? AND kind = ?", docID, model.LinkKindPano)
		if teamID != 0 {
			q = q.Where("team_id = ?", teamID)
		}
		if err := q.Delete(m).Error; err != nil {
			return err
		}
	}
	return nil
}
