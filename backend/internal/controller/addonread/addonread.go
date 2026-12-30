// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Package addonread makes addon.Host's reads of a workspace's tasks and
// memories, of an account's Pano docs, and of the accounts themselves. Each reads as the
// workspace's owner, through the controller the REST API calls, and answers
// the body that API answers. They check no access: an add-on reads only what
// its own check allowed. Team mode reads a teammate's tasks, memories and
// Pano docs through them too, as an add-on would.
package addonread

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"

	"github.com/agentrq/agentrq/backend/addon"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	mapper "github.com/agentrq/agentrq/backend/internal/mapper/api"
	"github.com/agentrq/agentrq/backend/internal/service/license"
	"github.com/agentrq/agentrq/backend/storedlink"
	"github.com/mustafaturan/monoflake"
)

// Owner is the owner's reads the REST API makes.
type Owner interface {
	GetTask(ctx context.Context, req entity.GetTaskRequest) (*entity.GetTaskResponse, error)
	GetTaskPlan(ctx context.Context, req entity.GetTaskPlanRequest) (*entity.GetTaskPlanResponse, error)
	GetAttachment(ctx context.Context, req entity.GetAttachmentRequest) (*entity.GetAttachmentResponse, error)
	SystemListTasksInWorkspaces(ctx context.Context, req entity.ListTasksRequest, workspaceIDs []int64) (*entity.ListTasksResponse, error)
	SystemGetDetailedStatsOfWorkspaces(ctx context.Context, req entity.GetStatsOfWorkspacesRequest) (*entity.GetDetailedWorkspaceStatsResponse, error)
	ListMemories(ctx context.Context, req entity.ListMemoriesRequest) (*entity.ListMemoriesResponse, error)
	GetMemory(ctx context.Context, req entity.GetMemoryRequest) (*entity.GetMemoryResponse, error)
	GetPanoDoc(ctx context.Context, req entity.GetPanoDocRequest) (*entity.GetPanoDocResponse, error)
	GetPanoFile(ctx context.Context, req entity.GetPanoFileRequest) (*entity.GetAttachmentResponse, error)
}

// Repository finds a workspace's owner, and reads accounts.
type Repository interface {
	SystemGetWorkspace(ctx context.Context, id int64) (model.Workspace, error)
	SystemListUsers(ctx context.Context, ids []int64) ([]model.User, error)
	FindUserByEmailFold(ctx context.Context, email string) (model.User, error)
	CountUsers(ctx context.Context) (int64, error)
}

// Reads are the reads over the owner's controller, which owner returns
// when a read runs: the server makes it after the add-ons' hosts.
type Reads struct {
	owner   func() Owner
	repo    Repository
	license license.Limiter
	// signUpsOff is whether the admin takes no new accounts.
	signUpsOff bool
}

// New returns the reads over the controller owner returns, the repository
// and the server's license; a nil license limits nothing. With signUpsOff no
// seat is free.
func New(owner func() Owner, repo Repository, l license.Limiter, signUpsOff bool) Reads {
	return Reads{owner: owner, repo: repo, license: l, signUpsOff: signUpsOff}
}

// Error is a server's error as an add-on reads it: not found as
// addon.ErrNotFound, a refusal the REST API words for a person as an
// *addon.Refusal with its status and message, any other as it is.
func Error(err error) error {
	code, msg := mapper.FromErrorToStatus(err)
	switch code {
	case http.StatusInternalServerError:
		return err
	case http.StatusNotFound:
		return addon.ErrNotFound
	}
	return &addon.Refusal{Status: code, Message: msg}
}

// ownerOf is the id the owner's reads take, of the account that owns the
// workspace; addon.ErrNotFound when there is none, or it was deleted.
func (r Reads) ownerOf(ctx context.Context, workspaceID int64) (string, error) {
	w, err := r.repo.SystemGetWorkspace(ctx, workspaceID)
	if errors.Is(err, entity.ErrNotFound) || err == nil && w.UserID == 0 {
		return "", addon.ErrNotFound
	}
	if err != nil {
		return "", err
	}
	return monoflake.ID(w.UserID).String(), nil
}

// Tasks is Host.Tasks.
func (r Reads) Tasks(ctx context.Context, q addon.TaskQuery) ([]json.RawMessage, error) {
	out := []json.RawMessage{}
	if len(q.WorkspaceIDs) == 0 {
		return out, nil
	}
	rs, err := r.owner().SystemListTasksInWorkspaces(ctx, entity.ListTasksRequest{
		Status: q.Status, Limit: q.Limit, Offset: q.Offset, PreloadMessages: true, PreloadAgents: true,
		// As the REST task list answers them.
		WithPaused: true,
	}, q.WorkspaceIDs)
	if err != nil {
		return nil, Error(err)
	}
	for _, t := range rs.Tasks {
		b, err := json.Marshal(mapper.FromEntityTaskToView(t))
		if err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, nil
}

// Task is Host.Task.
func (r Reads) Task(ctx context.Context, workspaceID, taskID int64) (json.RawMessage, error) {
	owner, err := r.ownerOf(ctx, workspaceID)
	if err != nil {
		return nil, err
	}
	rs, err := r.owner().GetTask(ctx, entity.GetTaskRequest{WorkspaceID: workspaceID, TaskID: taskID, UserID: owner})
	if err != nil {
		return nil, Error(err)
	}
	return mapper.FromGetTaskResponseEntityToHTTPResponse(rs), nil
}

// TaskPlan is Host.TaskPlan.
func (r Reads) TaskPlan(ctx context.Context, workspaceID, taskID int64) (json.RawMessage, error) {
	owner, err := r.ownerOf(ctx, workspaceID)
	if err != nil {
		return nil, err
	}
	rs, err := r.owner().GetTaskPlan(ctx, entity.GetTaskPlanRequest{WorkspaceID: workspaceID, TaskID: taskID, UserID: owner})
	if err != nil {
		return nil, Error(err)
	}
	return mapper.FromGetTaskPlanResponseEntityToHTTPResponse(rs), nil
}

// Attachment is Host.Attachment.
func (r Reads) Attachment(ctx context.Context, workspaceID, taskID int64, attachmentID string) (addon.File, error) {
	owner, err := r.ownerOf(ctx, workspaceID)
	if err != nil {
		return addon.File{}, err
	}
	rs, err := r.owner().GetAttachment(ctx, entity.GetAttachmentRequest{WorkspaceID: workspaceID, TaskID: taskID, AttachmentID: attachmentID, UserID: owner})
	if err != nil {
		return addon.File{}, Error(err)
	}
	return addon.File{Filename: rs.Filename, MimeType: rs.MimeType, Data: rs.Data}, nil
}

// TaskStats is Host.TaskStats.
func (r Reads) TaskStats(ctx context.Context, q addon.StatsQuery) (json.RawMessage, error) {
	rs, err := r.owner().SystemGetDetailedStatsOfWorkspaces(ctx, entity.GetStatsOfWorkspacesRequest{
		WorkspaceIDs: q.WorkspaceIDs, Range: q.Range, From: q.From, To: q.To,
	})
	if err != nil {
		return nil, Error(err)
	}
	return json.Marshal(rs)
}

// Memories is Host.Memories.
func (r Reads) Memories(ctx context.Context, workspaceID int64) (json.RawMessage, error) {
	owner, err := r.ownerOf(ctx, workspaceID)
	if err != nil {
		return nil, err
	}
	rs, err := r.owner().ListMemories(ctx, entity.ListMemoriesRequest{WorkspaceID: workspaceID, UserID: owner})
	if err != nil {
		return nil, Error(err)
	}
	return mapper.FromListMemoriesResponseEntityToHTTPResponse(rs), nil
}

// Memory is Host.Memory.
func (r Reads) Memory(ctx context.Context, workspaceID int64, name string) (json.RawMessage, error) {
	owner, err := r.ownerOf(ctx, workspaceID)
	if err != nil {
		return nil, err
	}
	rs, err := r.owner().GetMemory(ctx, entity.GetMemoryRequest{WorkspaceID: workspaceID, UserID: owner, Name: name})
	if err != nil {
		return nil, Error(err)
	}
	return mapper.FromGetMemoryResponseEntityToHTTPResponse(rs), nil
}

// PanoDoc is Host.PanoDoc.
func (r Reads) PanoDoc(ctx context.Context, userID, docID int64) (json.RawMessage, error) {
	rs, err := r.owner().GetPanoDoc(ctx, entity.GetPanoDocRequest{
		UserID: monoflake.ID(userID).String(), ID: docID, IncludeComments: true, IncludeAttachments: true,
	})
	if err != nil {
		return nil, Error(err)
	}
	return mapper.FromPanoDocEntityToHTTPResponse(rs.Doc), nil
}

// PanoFile is Host.PanoFile.
func (r Reads) PanoFile(ctx context.Context, userID, docID, fileID int64) (addon.File, error) {
	rs, err := r.owner().GetPanoFile(ctx, entity.GetPanoFileRequest{UserID: monoflake.ID(userID).String(), DocID: docID, FileID: fileID})
	if err != nil {
		return addon.File{}, Error(err)
	}
	return addon.File{Filename: rs.Filename, MimeType: rs.MimeType, Data: rs.Data}, nil
}

func userOf(u model.User) addon.User {
	return addon.User{ID: u.ID, Name: u.Name, Email: u.Email, Picture: storedlink.Read(u.Picture)}
}

// Users is Host.Users.
func (r Reads) Users(ctx context.Context, ids []int64) (map[int64]addon.User, error) {
	us, err := r.repo.SystemListUsers(ctx, ids)
	if err != nil {
		return nil, err
	}
	out := make(map[int64]addon.User, len(us))
	for _, u := range us {
		out[u.ID] = userOf(u)
	}
	return out, nil
}

// UserByEmail is Host.UserByEmail.
func (r Reads) UserByEmail(ctx context.Context, email string) (addon.User, error) {
	u, err := r.repo.FindUserByEmailFold(ctx, email)
	if errors.Is(err, entity.ErrNotFound) {
		return addon.User{}, addon.ErrNotFound
	}
	if err != nil {
		return addon.User{}, err
	}
	return userOf(u), nil
}

// Seats is Host.Seats: the license's user limit as it stands for ctx, and
// the accounts, counted only when there is a limit. With sign-ups off it is
// full, so an invitation made now holds no seat and lets nobody sign up.
func (r Reads) Seats(ctx context.Context) (addon.Seats, error) {
	if r.signUpsOff {
		return addon.Seats{Max: 1, Taken: 1}, nil
	}
	s := addon.Seats{Max: license.LimitsOf(ctx, r.license).MaxUsers}
	if s.Max <= 0 {
		return s, nil
	}
	n, err := r.repo.CountUsers(ctx)
	if err != nil {
		return addon.Seats{}, err
	}
	s.Taken = n
	return s, nil
}
