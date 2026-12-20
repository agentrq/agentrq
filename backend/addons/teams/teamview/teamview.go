// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Package teamview is team mode: what a team's members read of the
// workspaces shared with it, and the two writes it allows: cloning a
// teammate's task into a workspace of your own, and adding a teammate's
// skill to your account, as a link to it.
//
// Who may read what is decided in exactly two places, both in the team
// package:
//
//   - A read of one task (its detail, an attachment, a clone) passes
//     CanReadTasksInTeam for the task's own workspace first.
//   - A read across the team takes its workspaces from ListTeamWorkspaces,
//     which refuses anyone not in the team, and reads nothing else: tasks
//     only of those whose share lets the team read tasks, skills only of
//     those whose share lets it read skills.
//
// Past that, the owner's own read is reused, made as the owner, so a team
// sees a task, a memory or a fork exactly as its owner does. A task's reads
// go through addon.Host's (Reads), as an add-on's would. Anything the
// team cannot see answers addon.ErrNotFound, never "forbidden".
package teamview

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/addons/teams/teamentity"
	"github.com/agentrq/agentrq/backend/addons/teams/teammodel"
	"github.com/agentrq/agentrq/backend/addons/teams/teamrepo"
	"github.com/agentrq/agentrq/backend/audit"
	"github.com/mustafaturan/monoflake"
	zlog "github.com/rs/zerolog/log"
)

// Controller is team mode for the signed-in account, userID.
type Controller interface {
	ListTasks(ctx context.Context, req teamentity.ListTeamTasksRequest) ([]teamentity.TeamTask, error)
	GetTask(ctx context.Context, userID, teamID, taskID int64) (teamentity.TeamTaskDetail, error)
	GetAttachment(ctx context.Context, userID, teamID, taskID int64, attachmentID string) (addon.File, error)
	// GetStats is a workspace's analytics summed over the team's workspaces,
	// or over one team workspace's.
	GetStats(ctx context.Context, req teamentity.GetTeamStatsRequest) (json.RawMessage, error)
	// CloneTask creates a copy of a teammate's task in one of the caller's
	// workspaces, not started, through the normal task creation, noting
	// where it came from.
	CloneTask(ctx context.Context, req teamentity.CloneTeamTaskRequest) (Created, error)

	// ListPanoDocs is the Pano docs shared with the team, without their
	// markdown. GetPanoDoc is one of them, read-only: its files' links are
	// the team's route, and it carries no comments and no tasks, which name
	// the owner's workspaces. GetPanoFile is one of its files.
	ListPanoDocs(ctx context.Context, userID, teamID int64) ([]teamentity.TeamPanoDoc, error)
	GetPanoDoc(ctx context.Context, userID, teamID, docID int64) (teamentity.TeamPanoDocBody, error)
	GetPanoFile(ctx context.Context, userID, teamID, docID, fileID int64) (addon.File, error)

	// ListTeammateMemories is the teammates in the team workspace of one of
	// the caller's own workspaces, and whether its agent's memory index
	// includes each. addon.ErrNotFound for a workspace not the caller's.
	ListTeammateMemories(ctx context.Context, userID, workspaceID int64) ([]teamentity.TeammateMemory, error)
	// SetTeammateMemory includes a teammate in, or leaves them out of, that
	// index. addon.ErrNotFound for a workspace not the caller's, or someone
	// not a teammate there.
	SetTeammateMemory(ctx context.Context, userID, workspaceID, teammateID int64, included bool) (teamentity.TeammateMemory, error)
	// ListTeammateMemoryNames is the memories of one teammate's workspace in
	// that team workspace, without their content; GetTeammateMemory is one
	// of them. Read-only, as its owner reads them, whether or not the index
	// includes them. addon.ErrNotFound for a workspace not the caller's, or
	// one not a teammate's there.
	ListTeammateMemoryNames(ctx context.Context, userID, workspaceID, teammateWorkspaceID int64) (json.RawMessage, error)
	GetTeammateMemory(ctx context.Context, userID, workspaceID, teammateWorkspaceID int64, name string) (json.RawMessage, error)
}

// Teams is the team check, and the team a clone note names.
type Teams interface {
	GetTeam(ctx context.Context, userID, teamID int64) (teamentity.Team, error)
	CanReadTasksInTeam(ctx context.Context, userID, teamID, workspaceID int64) (bool, error)
	ListTeamWorkspaces(ctx context.Context, userID, teamID int64) ([]teamentity.TeamWorkspace, error)
}

// Tasks create a task in the caller's workspace as addon.Host's CreateTask
// does, answering the server's own create response.
type Tasks interface {
	NewTask(ctx context.Context, t addon.NewTask) (Created, error)
}

// Created is a task Tasks created, as the server answers its creation: the
// clone's route answers it as it is.
type Created interface {
	CreatedTaskID() int64
}

// Reads are addon.Host's reads, which a teammate's tasks, memories and
// Pano docs are read through: as the owner, each answering the REST API's body.
type Reads interface {
	Tasks(ctx context.Context, q addon.TaskQuery) ([]json.RawMessage, error)
	Task(ctx context.Context, workspaceID, taskID int64) (json.RawMessage, error)
	TaskPlan(ctx context.Context, workspaceID, taskID int64) (json.RawMessage, error)
	Attachment(ctx context.Context, workspaceID, taskID int64, attachmentID string) (addon.File, error)
	TaskStats(ctx context.Context, q addon.StatsQuery) (json.RawMessage, error)
	Memories(ctx context.Context, workspaceID int64) (json.RawMessage, error)
	Memory(ctx context.Context, workspaceID int64, name string) (json.RawMessage, error)
	PanoDoc(ctx context.Context, userID, docID int64) (json.RawMessage, error)
	PanoFile(ctx context.Context, userID, docID, fileID int64) (addon.File, error)
}

// fromHost is a host read's error as team mode answers it: what is not
// there, addon.ErrNotFound.
func fromHost(err error) error {
	if errors.Is(err, addon.ErrNotFound) {
		return addon.ErrNotFound
	}
	return err
}

// Repository is what team mode reads and writes itself.
type Repository interface {
	GetTask(ctx context.Context, id int64) (teamrepo.Task, error)
	TeamWorkspaceInfo(ctx context.Context, workspaceID int64) (teamrepo.TeamWorkspaceRow, error)
	OwnWorkspace(ctx context.Context, id, userID int64) (teamrepo.Workspace, error)
	ListTeamPeerWorkspaces(ctx context.Context, workspaceID int64) ([]teamrepo.TeamWorkspacePeer, error)
	ListMemoryExclusions(ctx context.Context, userID, workspaceID int64) ([]int64, error)
	CanReadWorkspaceInTeam(ctx context.Context, userID, teamID, workspaceID int64) (bool, error)
	ExcludeTeammateMemory(ctx context.Context, e teammodel.MemoryExclusion) error
	IncludeTeammateMemory(ctx context.Context, userID, workspaceID, teammateID int64) error
	MemoryUpdates(ctx context.Context, workspaceIDs []int64) (map[int64]time.Time, error)
	ListTeamPanoDocs(ctx context.Context, teamID int64, now time.Time) ([]teamrepo.TeamPanoDocRow, error)
	PanoDocOwnerInTeam(ctx context.Context, userID, teamID, docID int64) (teamrepo.PanoDocOwner, error)
}

// Params are a controller's dependencies.
type Params struct {
	Teams      Teams
	Tasks      Tasks
	Reads      Reads
	Repository Repository
	// Count counts one of the team telemetry actions, as addon.Host's
	// Count does; nil counts nothing.
	Count func(ctx context.Context, c addon.Count)
}

type controller struct {
	teams Teams
	tasks Tasks
	reads Reads
	repo  Repository
	count func(ctx context.Context, c addon.Count)
}

// New returns team mode over p.
func New(p Params) Controller {
	return &controller{teams: p.Teams, tasks: p.Tasks, reads: p.Reads, repo: p.Repository, count: p.Count}
}

func invalid(format string, args ...any) error {
	return &teamentity.TeamError{Kind: teamentity.TeamInvalid, Message: fmt.Sprintf(format, args...)}
}

// emit counts one of the team telemetry actions a person took.
func (c *controller) emit(ctx context.Context, action string, userID, workspaceID int64) {
	if c.count == nil {
		return
	}
	c.count(ctx, addon.Count{Action: action, UserID: userID, WorkspaceID: workspaceID, Actor: "human"})
}

// readable is the workspace, with its owner and shared name, when the
// user reads its tasks there; addon.ErrNotFound when not. Every read of one
// task starts here.
func (c *controller) readable(ctx context.Context, userID, teamID, workspaceID int64) (teamentity.TeamWorkspace, error) {
	ok, err := c.teams.CanReadTasksInTeam(ctx, userID, teamID, workspaceID)
	if err != nil {
		return teamentity.TeamWorkspace{}, err
	}
	if !ok {
		return teamentity.TeamWorkspace{}, addon.ErrNotFound
	}
	w, err := c.repo.TeamWorkspaceInfo(ctx, workspaceID)
	if err != nil {
		return teamentity.TeamWorkspace{}, err
	}
	return teamentity.TeamWorkspace{
		ID: w.ID, Name: w.Name, ForkOfID: w.ForkOfID, SharedName: w.SharedName,
		OwnerID: w.UserID, OwnerName: w.OwnerName, OwnerPicture: w.OwnerPicture,
	}, nil
}

// readableTask is a task the user reads in the team, and its workspace.
func (c *controller) readableTask(ctx context.Context, userID, teamID, taskID int64) (teamrepo.Task, teamentity.TeamWorkspace, error) {
	t, err := c.repo.GetTask(ctx, taskID)
	if err != nil {
		return teamrepo.Task{}, teamentity.TeamWorkspace{}, err
	}
	w, err := c.readable(ctx, userID, teamID, t.WorkspaceID)
	return t, w, err
}

// WorkspaceKey is the key a team workspace is matched by: its shared name,
// ignoring case and surrounding spaces.
func WorkspaceKey(name string) string {
	return strings.ToLower(strings.TrimSpace(name))
}

// inTeamWorkspace reports whether a visible workspace is in the team
// workspace named name, as WorkspaceKey matches it; every one is when name
// is empty. The name picks the team workspace, and its id decides: a
// workspace renamed since it was shared stays in it.
func inTeamWorkspace(visible []teamentity.TeamWorkspace, name string) func(teamentity.TeamWorkspace) bool {
	if name == "" {
		return func(teamentity.TeamWorkspace) bool { return true }
	}
	id := int64(-1)
	for _, w := range visible {
		if WorkspaceKey(w.SharedName) == WorkspaceKey(name) {
			id = w.TeamWorkspaceID
			break
		}
	}
	return func(w teamentity.TeamWorkspace) bool { return w.TeamWorkspaceID == id }
}

func (c *controller) ListTasks(ctx context.Context, req teamentity.ListTeamTasksRequest) ([]teamentity.TeamTask, error) {
	visible, err := c.teams.ListTeamWorkspaces(ctx, req.UserID, req.TeamID)
	if err != nil {
		return nil, err
	}
	byID := make(map[int64]teamentity.TeamWorkspace, len(visible))
	ids := make([]int64, 0, len(visible))
	in := inTeamWorkspace(visible, req.Workspace)
	for _, w := range visible {
		if !w.Tasks || !in(w) {
			continue
		}
		if req.Member != 0 && w.OwnerID != req.Member {
			continue
		}
		byID[w.ID] = w
		ids = append(ids, w.ID)
	}
	out := []teamentity.TeamTask{}
	if len(ids) == 0 {
		return out, nil
	}
	ts, err := c.reads.Tasks(ctx, addon.TaskQuery{WorkspaceIDs: ids, Status: req.Status, Limit: req.Limit, Offset: req.Offset})
	if err != nil {
		return nil, fromHost(err)
	}
	for _, t := range ts {
		var in struct {
			WorkspaceID string `json:"workspaceId"`
		}
		if err := json.Unmarshal(t, &in); err != nil {
			return nil, err
		}
		out = append(out, teamentity.TeamTask{Task: t, Workspace: byID[monoflake.IDFromBase62(in.WorkspaceID).Int64()]})
	}
	return out, nil
}

func (c *controller) GetStats(ctx context.Context, req teamentity.GetTeamStatsRequest) (json.RawMessage, error) {
	visible, err := c.teams.ListTeamWorkspaces(ctx, req.UserID, req.TeamID)
	if err != nil {
		return nil, err
	}
	ids := []int64{}
	in := inTeamWorkspace(visible, req.Workspace)
	for _, w := range visible {
		if w.Tasks && in(w) {
			ids = append(ids, w.ID)
		}
	}
	rs, err := c.reads.TaskStats(ctx, addon.StatsQuery{WorkspaceIDs: ids, Range: req.Range, From: req.From, To: req.To})
	return rs, fromHost(err)
}

func (c *controller) GetTask(ctx context.Context, userID, teamID, taskID int64) (teamentity.TeamTaskDetail, error) {
	t, w, err := c.readableTask(ctx, userID, teamID, taskID)
	if err != nil {
		return teamentity.TeamTaskDetail{}, err
	}
	rs, err := c.reads.Task(ctx, t.WorkspaceID, t.ID)
	if err != nil {
		return teamentity.TeamTaskDetail{}, fromHost(err)
	}
	// The owner's Pano is theirs alone: a teammate sees no doc of it.
	var detail map[string]json.RawMessage
	if err := json.Unmarshal(rs, &detail); err != nil {
		return teamentity.TeamTaskDetail{}, err
	}
	delete(detail, "panoDocs")
	if rs, err = json.Marshal(detail); err != nil {
		return teamentity.TeamTaskDetail{}, err
	}
	out := teamentity.TeamTaskDetail{Detail: rs, Workspace: w}
	switch p, err := c.reads.TaskPlan(ctx, t.WorkspaceID, t.ID); {
	case err == nil:
		out.Plan = p
	case !errors.Is(err, addon.ErrNotFound):
		return teamentity.TeamTaskDetail{}, err
	}
	return out, nil
}

func (c *controller) GetAttachment(ctx context.Context, userID, teamID, taskID int64, attachmentID string) (addon.File, error) {
	t, _, err := c.readableTask(ctx, userID, teamID, taskID)
	if err != nil {
		return addon.File{}, err
	}
	f, err := c.reads.Attachment(ctx, t.WorkspaceID, t.ID, attachmentID)
	if err != nil {
		return addon.File{}, fromHost(err)
	}
	return f, nil
}

// cloneAssignees are who a clone may be for; empty is a human.
var cloneAssignees = map[string]bool{"human": true, "agent": true}

func (c *controller) CloneTask(ctx context.Context, req teamentity.CloneTeamTaskRequest) (Created, error) {
	t, w, err := c.readableTask(ctx, req.UserID, req.TeamID, req.TaskID)
	if err != nil {
		return nil, err
	}
	assignee := req.Assignee
	if assignee == "" {
		assignee = "human"
	}
	if !cloneAssignees[assignee] {
		return nil, invalid("a clone is for a human or an agent, not %q", req.Assignee)
	}
	team, err := c.teams.GetTeam(ctx, req.UserID, req.TeamID)
	if err != nil {
		return nil, err
	}
	rs, err := c.tasks.NewTask(ctx, addon.NewTask{
		UserID:      req.UserID,
		WorkspaceID: req.WorkspaceID,
		Title:       t.Title,
		Body:        cloneBody(t, w, team),
		Assignee:    assignee,
		Attachments: c.cloneAttachments(ctx, t),
	})
	if err != nil {
		return nil, err
	}
	// The clone itself is audited as a task.create; this line ties it to
	// the teammate's task it copies.
	audit.SuccessFromContext(ctx, audit.TaskClone).Str("team_id", monoflake.ID(req.TeamID).String()).
		Str("source_workspace_id", monoflake.ID(t.WorkspaceID).String()).Str("source_task_id", monoflake.ID(t.ID).String()).
		Str("workspace_id", monoflake.ID(req.WorkspaceID).String()).Str("task_id", monoflake.ID(rs.CreatedTaskID()).String()).Msg("team task cloned")
	c.emit(ctx, teamentity.CountTeamTaskClone, req.UserID, req.WorkspaceID)
	return rs, nil
}

// cloneBody is the task's body, with a note of where the clone came from
// that links back to the original in team mode.
func cloneBody(t teamrepo.Task, w teamentity.TeamWorkspace, team teamentity.Team) string {
	link := "/teams/" + monoflake.ID(team.ID).String() + "/workspaces/" + monoflake.ID(t.WorkspaceID).String() +
		"/tasks/" + monoflake.ID(t.ID).String()
	note := fmt.Sprintf("Cloned from [%s / %s / %s](%s)", team.Name, w.OwnerName, w.Name, link)
	if strings.TrimSpace(t.Body) == "" {
		return note
	}
	return t.Body + "\n\n---\n" + note
}

// cloneAttachments reads the files attached to the task itself, as its
// owner, for the clone to store as its own. A file that can no longer be read — attachments are cleaned up after a
// while — is left out rather than failing the clone, as a fork does.
func (c *controller) cloneAttachments(ctx context.Context, t teamrepo.Task) []addon.File {
	var atts []struct {
		ID       string `json:"id"`
		Filename string `json:"filename"`
		MimeType string `json:"mimeType"`
	}
	if len(t.Attachments) == 0 || json.Unmarshal(t.Attachments, &atts) != nil {
		return nil
	}
	out := make([]addon.File, 0, len(atts))
	for _, a := range atts {
		f, err := c.reads.Attachment(ctx, t.WorkspaceID, t.ID, a.ID)
		if err != nil {
			zlog.Warn().Err(err).Str("attachmentID", a.ID).Msg("[teams] clone: attachment file missing, skipped")
			continue
		}
		out = append(out, addon.File{Filename: a.Filename, MimeType: a.MimeType, Data: f.Data})
	}
	return out
}
