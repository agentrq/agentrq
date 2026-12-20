// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Package teamview is team mode: what a team's members read of the
// workspaces shared with it, and the two writes it allows: cloning a
// teammate's task into a workspace of your own, and adding a teammate's
// skill to your account, as a link to it.
//
// Who may read what is decided in exactly two places, both in
// controller/team:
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
// team cannot see answers base.ErrNotFound, never "forbidden".
package teamview

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/audit"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/agentrq/agentrq/backend/internal/service/pubsub"
	"github.com/agentrq/agentrq/backend/internal/service/storage"
	"github.com/mustafaturan/monoflake"
	zlog "github.com/rs/zerolog/log"
)

// Controller is team mode for the signed-in account, userID.
type Controller interface {
	ListTasks(ctx context.Context, req entity.ListTeamTasksRequest) ([]entity.TeamTask, error)
	GetTask(ctx context.Context, userID, teamID, taskID int64) (entity.TeamTaskDetail, error)
	GetAttachment(ctx context.Context, userID, teamID, taskID int64, attachmentID string) (*entity.GetAttachmentResponse, error)
	// GetStats is a workspace's analytics summed over the team's workspaces,
	// or over one team workspace's.
	GetStats(ctx context.Context, req entity.GetTeamStatsRequest) (json.RawMessage, error)
	// CloneTask creates a copy of a teammate's task in one of the caller's
	// workspaces, not started, through the normal task creation, noting
	// where it came from.
	CloneTask(ctx context.Context, req entity.CloneTeamTaskRequest) (*entity.CreateTaskResponse, error)

	// ListPanoDocs is the Pano docs shared with the team, without their
	// markdown. GetPanoDoc is one of them, read-only: its files' links are
	// the team's route, and it carries no comments and no tasks, which name
	// the owner's workspaces. GetPanoFile is one of its files.
	ListPanoDocs(ctx context.Context, userID, teamID int64) ([]entity.TeamPanoDoc, error)
	GetPanoDoc(ctx context.Context, userID, teamID, docID int64) (entity.TeamPanoDocBody, error)
	GetPanoFile(ctx context.Context, userID, teamID, docID, fileID int64) (*entity.GetAttachmentResponse, error)
	// GetSharedPanoDoc is a doc shared with any team the user is in, as
	// their agents read it: GetPanoDoc's, with no file links, since the
	// public one would outlive the share and an agent has no session for
	// the team's route.
	GetSharedPanoDoc(ctx context.Context, userID, docID int64, attachments bool) (entity.PanoDoc, error)

	// ListTeammateMemories is the teammates in the team workspace of one of
	// the caller's own workspaces, and whether its agent's memory index
	// includes each. base.ErrNotFound for a workspace not the caller's.
	ListTeammateMemories(ctx context.Context, userID, workspaceID int64) ([]entity.TeammateMemory, error)
	// SetTeammateMemory includes a teammate in, or leaves them out of, that
	// index. base.ErrNotFound for a workspace not the caller's, or someone
	// not a teammate there.
	SetTeammateMemory(ctx context.Context, userID, workspaceID, teammateID int64, included bool) (entity.TeammateMemory, error)
	// ListTeammateMemoryNames is the memories of one teammate's workspace in
	// that team workspace, without their content; GetTeammateMemory is one
	// of them. Read-only, as its owner reads them, whether or not the index
	// includes them. base.ErrNotFound for a workspace not the caller's, or
	// one not a teammate's there.
	ListTeammateMemoryNames(ctx context.Context, userID, workspaceID, teammateWorkspaceID int64) (json.RawMessage, error)
	GetTeammateMemory(ctx context.Context, userID, workspaceID, teammateWorkspaceID int64, name string) (json.RawMessage, error)
}

// Teams is the team check, and the team a clone note names.
type Teams interface {
	GetTeam(ctx context.Context, userID, teamID int64) (entity.Team, error)
	CanReadTasksInTeam(ctx context.Context, userID, teamID, workspaceID int64) (bool, error)
	ListTeamWorkspaces(ctx context.Context, userID, teamID int64) ([]entity.TeamWorkspace, error)
}

// Owner is the owner's own read of a Pano doc an agent reads, made here as
// the owner, and the creation of a task in the caller's workspace.
type Owner interface {
	CreateTask(ctx context.Context, req entity.CreateTaskRequest) (*entity.CreateTaskResponse, error)
	GetPanoDoc(ctx context.Context, req entity.GetPanoDocRequest) (*entity.GetPanoDocResponse, error)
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
// there, base.ErrNotFound.
func fromHost(err error) error {
	if errors.Is(err, addon.ErrNotFound) {
		return base.ErrNotFound
	}
	return err
}

// Repository is what team mode reads and writes itself.
type Repository interface {
	SystemGetTask(ctx context.Context, id int64) (model.Task, error)
	TeamWorkspaceInfo(ctx context.Context, workspaceID int64) (base.TeamWorkspaceRow, error)
	GetWorkspace(ctx context.Context, id int64, userID int64) (model.Workspace, error)
	ListTeamPeerWorkspaces(ctx context.Context, workspaceID int64) ([]base.TeamWorkspacePeer, error)
	ListMemoryExclusions(ctx context.Context, userID, workspaceID int64) ([]int64, error)
	CanReadWorkspaceInTeam(ctx context.Context, userID, teamID, workspaceID int64) (bool, error)
	ExcludeTeammateMemory(ctx context.Context, e model.MemoryExclusion) error
	IncludeTeammateMemory(ctx context.Context, userID, workspaceID, teammateID int64) error
	MemoryUpdates(ctx context.Context, workspaceIDs []int64) (map[int64]time.Time, error)
	ListTeamPanoDocs(ctx context.Context, teamID int64, now time.Time) ([]base.TeamPanoDocRow, error)
	PanoDocOwnerInTeam(ctx context.Context, userID, teamID, docID int64) (base.PanoDocOwner, error)
	SharedPanoDocOwner(ctx context.Context, userID, docID int64) (base.PanoDocOwner, error)
}

// Publisher carries telemetry.
type Publisher interface {
	Publish(ctx context.Context, req pubsub.PublishRequest) (*pubsub.PublishResponse, error)
}

// Params are a controller's dependencies.
type Params struct {
	Teams      Teams
	Owner      Owner
	Reads      Reads
	Repository Repository
	PubSub     Publisher
}

type controller struct {
	teams  Teams
	owner  Owner
	reads  Reads
	repo   Repository
	pubsub Publisher
}

// New returns team mode over p.
func New(p Params) Controller {
	return &controller{teams: p.Teams, owner: p.Owner, reads: p.Reads, repo: p.Repository, pubsub: p.PubSub}
}

func invalid(format string, args ...any) error {
	return &entity.TeamError{Kind: entity.TeamInvalid, Message: fmt.Sprintf(format, args...)}
}

func (c *controller) emit(ctx context.Context, action entity.Action, userID, workspaceID, resourceID int64) {
	if c.pubsub == nil {
		return
	}
	_, _ = c.pubsub.Publish(ctx, pubsub.PublishRequest{PubSubID: entity.PubSubTopicCRUD, Event: entity.CRUDEvent{
		Action: action, WorkspaceID: workspaceID, UserID: userID, ResourceType: entity.ResourceTeam,
		ResourceID: resourceID, Actor: entity.ActorHuman, Origin: entity.OriginAPI,
	}})
}

// readable is the workspace, with its owner and shared name, when the
// user reads its tasks there; base.ErrNotFound when not. Every read of one
// task starts here.
func (c *controller) readable(ctx context.Context, userID, teamID, workspaceID int64) (entity.TeamWorkspace, error) {
	ok, err := c.teams.CanReadTasksInTeam(ctx, userID, teamID, workspaceID)
	if err != nil {
		return entity.TeamWorkspace{}, err
	}
	if !ok {
		return entity.TeamWorkspace{}, base.ErrNotFound
	}
	w, err := c.repo.TeamWorkspaceInfo(ctx, workspaceID)
	if err != nil {
		return entity.TeamWorkspace{}, err
	}
	return entity.TeamWorkspace{
		ID: w.ID, Name: w.Name, ForkOfID: w.ForkOfID, SharedName: w.SharedName,
		OwnerID: w.UserID, OwnerName: w.OwnerName, OwnerPicture: w.OwnerPicture,
	}, nil
}

// readableTask is a task the user reads in the team, and its workspace.
func (c *controller) readableTask(ctx context.Context, userID, teamID, taskID int64) (model.Task, entity.TeamWorkspace, error) {
	t, err := c.repo.SystemGetTask(ctx, taskID)
	if err != nil {
		return model.Task{}, entity.TeamWorkspace{}, err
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
func inTeamWorkspace(visible []entity.TeamWorkspace, name string) func(entity.TeamWorkspace) bool {
	if name == "" {
		return func(entity.TeamWorkspace) bool { return true }
	}
	id := int64(-1)
	for _, w := range visible {
		if WorkspaceKey(w.SharedName) == WorkspaceKey(name) {
			id = w.TeamWorkspaceID
			break
		}
	}
	return func(w entity.TeamWorkspace) bool { return w.TeamWorkspaceID == id }
}

func (c *controller) ListTasks(ctx context.Context, req entity.ListTeamTasksRequest) ([]entity.TeamTask, error) {
	visible, err := c.teams.ListTeamWorkspaces(ctx, req.UserID, req.TeamID)
	if err != nil {
		return nil, err
	}
	byID := make(map[int64]entity.TeamWorkspace, len(visible))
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
	out := []entity.TeamTask{}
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
		out = append(out, entity.TeamTask{Task: t, Workspace: byID[monoflake.IDFromBase62(in.WorkspaceID).Int64()]})
	}
	return out, nil
}

func (c *controller) GetStats(ctx context.Context, req entity.GetTeamStatsRequest) (json.RawMessage, error) {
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

func (c *controller) GetTask(ctx context.Context, userID, teamID, taskID int64) (entity.TeamTaskDetail, error) {
	t, w, err := c.readableTask(ctx, userID, teamID, taskID)
	if err != nil {
		return entity.TeamTaskDetail{}, err
	}
	rs, err := c.reads.Task(ctx, t.WorkspaceID, t.ID)
	if err != nil {
		return entity.TeamTaskDetail{}, fromHost(err)
	}
	// The owner's Pano is theirs alone: a teammate sees no doc of it.
	var detail map[string]json.RawMessage
	if err := json.Unmarshal(rs, &detail); err != nil {
		return entity.TeamTaskDetail{}, err
	}
	delete(detail, "panoDocs")
	if rs, err = json.Marshal(detail); err != nil {
		return entity.TeamTaskDetail{}, err
	}
	out := entity.TeamTaskDetail{Detail: rs, Workspace: w}
	switch p, err := c.reads.TaskPlan(ctx, t.WorkspaceID, t.ID); {
	case err == nil:
		out.Plan = p
	case !errors.Is(err, addon.ErrNotFound):
		return entity.TeamTaskDetail{}, err
	}
	return out, nil
}

func (c *controller) GetAttachment(ctx context.Context, userID, teamID, taskID int64, attachmentID string) (*entity.GetAttachmentResponse, error) {
	t, _, err := c.readableTask(ctx, userID, teamID, taskID)
	if err != nil {
		return nil, err
	}
	f, err := c.reads.Attachment(ctx, t.WorkspaceID, t.ID, attachmentID)
	if err != nil {
		return nil, fromHost(err)
	}
	return &entity.GetAttachmentResponse{Filename: f.Filename, MimeType: f.MimeType, Data: f.Data}, nil
}

// cloneAssignees are who a clone may be for; empty is a human.
var cloneAssignees = map[string]bool{"human": true, "agent": true}

func (c *controller) CloneTask(ctx context.Context, req entity.CloneTeamTaskRequest) (*entity.CreateTaskResponse, error) {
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
	rs, err := c.owner.CreateTask(ctx, entity.CreateTaskRequest{
		UserID: monoflake.ID(req.UserID).String(),
		Task: entity.Task{
			WorkspaceID: req.WorkspaceID,
			Title:       t.Title,
			Body:        cloneBody(t, w, team),
			Status:      "notstarted",
			Assignee:    assignee,
			CreatedBy:   "human",
			Attachments: c.cloneAttachments(ctx, t),
		},
	})
	if err != nil {
		return nil, err
	}
	// The clone itself is audited as a task.create; this line ties it to
	// the teammate's task it copies.
	audit.SuccessFromContext(ctx, audit.TaskClone).Str("team_id", monoflake.ID(req.TeamID).String()).
		Str("source_workspace_id", monoflake.ID(t.WorkspaceID).String()).Str("source_task_id", monoflake.ID(t.ID).String()).
		Str("workspace_id", monoflake.ID(req.WorkspaceID).String()).Str("task_id", monoflake.ID(rs.Task.ID).String()).Msg("team task cloned")
	c.emit(ctx, entity.ActionTeamTaskClone, req.UserID, req.WorkspaceID, rs.Task.ID)
	return rs, nil
}

// cloneBody is the task's body, with a note of where the clone came from
// that links back to the original in team mode.
func cloneBody(t model.Task, w entity.TeamWorkspace, team entity.Team) string {
	link := "/teams/" + monoflake.ID(team.ID).String() + "/workspaces/" + monoflake.ID(t.WorkspaceID).String() +
		"/tasks/" + monoflake.ID(t.ID).String()
	note := fmt.Sprintf("Cloned from [%s / %s / %s](%s)", team.Name, w.OwnerName, w.Name, link)
	if strings.TrimSpace(t.Body) == "" {
		return note
	}
	return t.Body + "\n\n---\n" + note
}

// cloneAttachments reads the files attached to the task itself, as its
// owner, for the clone to store as its own, each typed as one a browser cannot
// run. A file that can no longer be read — attachments are cleaned up after a
// while — is left out rather than failing the clone, as a fork does.
func (c *controller) cloneAttachments(ctx context.Context, t model.Task) []entity.Attachment {
	var atts []entity.Attachment
	if len(t.Attachments) == 0 || json.Unmarshal(t.Attachments, &atts) != nil {
		return nil
	}
	out := make([]entity.Attachment, 0, len(atts))
	for _, a := range atts {
		f, err := c.reads.Attachment(ctx, t.WorkspaceID, t.ID, a.ID)
		if err != nil {
			zlog.Warn().Err(err).Str("attachmentID", a.ID).Msg("[teams] clone: attachment file missing, skipped")
			continue
		}
		out = append(out, entity.Attachment{Filename: a.Filename, MimeType: storage.SafeContentType(a.MimeType), Data: base64.StdEncoding.EncodeToString(f.Data)})
	}
	return out
}
