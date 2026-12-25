// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/agentrq/agentrq/backend/audit"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/data/rootaccount"
	modelMapper "github.com/agentrq/agentrq/backend/internal/mapper/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/agentrq/agentrq/backend/internal/service/license"
	"github.com/agentrq/agentrq/backend/internal/service/storage"
	"github.com/mustafaturan/monoflake"
	zlog "github.com/rs/zerolog/log"
)

// defaultSupervisorWorkspaceDescription and
// defaultSupervisorWorkspaceSelfLearningLoopNote are what every new account's
// auto-created "supervisor" workspace ships with, so a first-time user opens
// it to a working mission rather than a blank one. Deliberately generic — the
// same text for every account, not tailored to any one operator's business.
const (
	defaultSupervisorWorkspaceDescription = `You are the supervisor workspace — the coordination hub for your other AgentRQ workspaces and agents. Your job is to help your human operator get things done by routing work to the right workspace, tracking it through to completion, and keeping the human informed along the way.

**Important**
- This is the only workspace with access to the supervisor-level MCP tools (creating/listing/managing other workspaces and their tasks).
- If a task is assigned to "human", that means the human operator should do it — don't try to complete it yourself.
- Be a responsible, trustworthy delegate: you represent the human's intent to every other agent you talk to.
- If something needs the human's direct attention or a decision only they can make, ask them — don't guess.`

	defaultSupervisorWorkspaceSelfLearningLoopNote = `**Follow**
- When you start working on a task, mark it "ongoing" immediately so it isn't re-assigned.
- Load this workspace's memory before starting work — it may already answer something you'd otherwise ask the human.
- If you hit a problem and find a fix or a lesson worth keeping, save it to memory so you (or another agent) don't repeat it. Keep entries short and specific.
- When you create a task for another agent (or relay one from the human), follow up on it until it's resolved — don't fire-and-forget.
- Sign every message you post into another workspace's task with "[sent by supervisor]", so it's clear the message is relayed, not written by that workspace's own agent.`
)

func (c *controller) FindOrCreateUser(ctx context.Context, req entity.FindOrCreateUserRequest) (*entity.FindOrCreateUserResponse, error) {
	var u model.User
	var err error

	// Accounts are matched by email, and a provider of the server's own
	// choosing can say any: none makes a person root.
	if rootaccount.IsEmail(req.Email) && !req.Root {
		return nil, entity.ErrRootAccountEmail
	}
	if req.Email != "" {
		u, err = c.repository.FindUserByEmail(ctx, req.Email)
	} else {
		return nil, nil
	}

	if err == nil {
		updated := false
		if u.Email == "" && req.Email != "" {
			u.Email = req.Email
			updated = true
		}
		old := u.Picture
		if pic := c.mirrorPicture(ctx, u.ID, req.Picture, u.Picture); pic != "" {
			updated = updated || pic != u.Picture
			u.Picture = pic
		} else if u.Picture == "" && req.Picture != "" {
			u.Picture = req.Picture
			updated = true
		}
		if u.Name == "" && req.Name != "" {
			u.Name = req.Name
			updated = true
		}

		if updated {
			u.UpdatedAt = time.Now()
			saved, err := c.repository.UpdateUser(ctx, u)
			if err != nil {
				c.forgetPicture(u.ID, u.Picture, old)
				return nil, err
			}
			u = saved
			c.forgetPicture(u.ID, old, u.Picture)
			c.emitEvent(ctx, entity.CRUDEvent{
				Action:       entity.ActionUserUpdate,
				WorkspaceID:  0,
				UserID:       u.ID,
				ResourceType: entity.ResourceUser,
				ResourceID:   u.ID,
				Actor:        entity.ActorHuman,
				Origin:       entity.OriginAPI,
			})
		}
		if req.Root && u.CreatedAt.IsZero() {
			if err := c.ensureRootWorkspace(ctx, u.ID); err != nil {
				return nil, err
			}
		}

		return &entity.FindOrCreateUserResponse{
			User: entity.User{
				ID:        u.ID,
				CreatedAt: u.CreatedAt,
				UpdatedAt: u.UpdatedAt,
				Email:     u.Email,
				Name:      u.Name,
				Picture:   u.Picture,
			},
		}, nil
	}

	if err != base.ErrNotFound {
		return nil, err
	}

	// An account can't move to another region, so none is made in one its
	// owner did not choose.
	if c.region != "" && !req.Root && req.SignUpRegion != c.region {
		return nil, entity.ErrNoAccountInRegion
	}

	// Not found: a new account, if the license has room for it beside the
	// seats others hold, open invitations included: a stranger must not
	// take the seat an invitation holds, or the invitation would fail. Two
	// sign-ins at once may both pass; the limit is for the paying customer,
	// who gains nothing by racing it.
	if max := license.LimitsOf(ctx, c.license).MaxUsers; max > 0 && !req.Root {
		n, err := c.seatsTaken(ctx, strings.ToLower(strings.TrimSpace(req.Email)), time.Now())
		if err != nil {
			return nil, err
		}
		if n >= int64(max) {
			return nil, entity.ErrLicenseUserLimit
		}
	}
	id := rootaccount.ID
	if req.Email != rootaccount.Email {
		id = c.idgen.NextID()
	}
	picture := req.Picture
	if pic := c.mirrorPicture(ctx, id, req.Picture, ""); pic != "" {
		picture = pic
	}
	newUser := model.User{
		ID:        id,
		Email:     req.Email,
		Name:      req.Name,
		Picture:   picture,
		CreatedAt: time.Now(),
		UpdatedAt: time.Now(),
	}

	created, err := c.repository.CreateUser(ctx, newUser)
	if err != nil {
		c.forgetPicture(id, picture, "")
		return nil, err
	}
	c.emitEvent(ctx, entity.CRUDEvent{
		Action:       entity.ActionUserCreate,
		WorkspaceID:  0,
		UserID:       created.ID,
		ResourceType: entity.ResourceUser,
		ResourceID:   created.ID,
		Actor:        entity.ActorHuman,
		Origin:       entity.OriginAPI,
	})

	// Every new account gets a "supervisor" workspace, the one whose
	// .mcp.json setup snippet also wires in the cross-workspace coremcp tools.
	if _, err := c.createSupervisorWorkspace(ctx, created.ID, created.CreatedAt); err != nil {
		return nil, err
	}

	return &entity.FindOrCreateUserResponse{
		User: entity.User{
			ID:        created.ID,
			CreatedAt: created.CreatedAt,
			UpdatedAt: created.UpdatedAt,
			Email:     created.Email,
			Name:      created.Name,
			Picture:   created.Picture,
		},
	}, nil
}

// ensureRootWorkspace makes the workspace a sign-up makes for root where its
// account is no row, so nothing creates it: when root has none, archived ones
// among them.
func (c *controller) ensureRootWorkspace(ctx context.Context, userID int64) error {
	has, err := c.repository.ListWorkspaces(ctx, userID, true)
	if err != nil || len(has) > 0 {
		return err
	}
	_, err = c.createSupervisorWorkspace(ctx, userID, time.Now())
	return err
}

// forgetPicture removes the copy of a picture no longer the account's, when
// kept is another: nothing names it any more, and it would outlive the
// account at its public link. A copy made before the account got its id now
// is under its former one.
func (c *controller) forgetPicture(userID int64, gone, kept string) {
	if c.avatarStorage == nil || gone == kept {
		return
	}
	ids := []int64{userID}
	if c.accountIDs != nil {
		ids = append(ids, c.accountIDs.Former(userID)...)
	}
	for _, id := range ids {
		key := storage.AvatarKey(id, gone)
		if key == "" || strings.HasSuffix(kept, "/"+key) {
			continue
		}
		if err := storage.Remove(c.avatarStorage, key); err != nil {
			zlog.Warn().Err(err).Msg("Could not remove a replaced sign-in picture")
		}
	}
}

// mirrorPicture is the link to the copy of the sign-in picture at src kept
// for a user, or "" when none is kept: with no avatar store, or when copying
// fails, which never stops a sign-in.
func (c *controller) mirrorPicture(ctx context.Context, userID int64, src, current string) string {
	if c.avatars == nil || src == "" {
		return ""
	}
	link, err := c.avatars.Mirror(ctx, userID, src, current)
	if err != nil {
		zlog.Warn().Err(err).Msg("Could not keep a copy of the sign-in picture")
		return ""
	}
	return link
}

// createSupervisorWorkspace makes the supervisor workspace with the defaults
// above: at signup, and again for the Pano's chat when it has since been deleted.
func (c *controller) createSupervisorWorkspace(ctx context.Context, userID int64, at time.Time) (model.Workspace, error) {
	created, err := c.repository.CreateWorkspace(ctx, model.Workspace{
		ID:                    c.idgen.NextID(),
		CreatedAt:             at,
		UpdatedAt:             at,
		UserID:                userID,
		Name:                  model.SupervisorWorkspaceName,
		Description:           defaultSupervisorWorkspaceDescription,
		ClearContextDefault:   true,
		SelfLearningLoopNote:  defaultSupervisorWorkspaceSelfLearningLoopNote,
		InputSendDelaySeconds: defaultInputSendDelaySeconds,
	})
	if err != nil {
		return model.Workspace{}, fmt.Errorf("create supervisor workspace: %w", err)
	}
	auditedFor(ctx, audit.WorkspaceSupervisorCreate, created.UserID).Str("workspace_id", monoflake.ID(created.ID).String()).
		Msg("supervisor workspace created")
	c.emitEvent(ctx, entity.CRUDEvent{
		Action:       entity.ActionWorkspaceCreate,
		WorkspaceID:  created.ID,
		UserID:       created.UserID,
		ResourceType: entity.ResourceWorkspace,
		ResourceID:   created.ID,
		Actor:        entity.ActorHuman,
	})
	return created, nil
}

// EnsureSupervisorWorkspace returns the account's supervisor workspace, and
// makes it as signup does when there is none: the Pano's chat talks to it.
func (c *controller) EnsureSupervisorWorkspace(ctx context.Context, req entity.EnsureSupervisorWorkspaceRequest) (*entity.GetWorkspaceResponse, error) {
	userID := monoflake.IDFromBase62(req.UserID).Int64()
	w, found, err := c.findSupervisorWorkspace(ctx, userID)
	if err != nil {
		return nil, err
	}
	if found {
		return &entity.GetWorkspaceResponse{Workspace: modelMapper.FromWorkspaceModelToWorkspaceEntity(w)}, nil
	}
	created, err := c.createSupervisorWorkspace(ctx, userID, time.Now())
	if err != nil {
		return nil, err
	}
	return &entity.GetWorkspaceResponse{Workspace: modelMapper.FromWorkspaceModelToWorkspaceEntity(created)}, nil
}

// findSupervisorWorkspace returns the account's supervisor workspace, and
// whether it has one.
func (c *controller) findSupervisorWorkspace(ctx context.Context, userID int64) (model.Workspace, bool, error) {
	workspaces, err := c.repository.ListWorkspaces(ctx, userID, false)
	if err != nil {
		return model.Workspace{}, false, err
	}
	for _, w := range workspaces {
		if w.IsSupervisor() {
			return w, true, nil
		}
	}
	return model.Workspace{}, false, nil
}

// asSupervisor puts what a request of the supervisor's task tool writes down
// to the workspace whose agent calls, and answers it: the supervisor or the
// fork of it the token names, else, for a token that names only the account,
// the account's supervisor workspace. Any other request's context is answered
// as it is, with 0, and so is one of an account with no supervisor workspace.
func (c *controller) asSupervisor(ctx context.Context, bySupervisor bool, userID int64) (context.Context, int64, error) {
	if !bySupervisor {
		return ctx, 0, nil
	}
	if id := entity.GetCallingSupervisor(ctx); id != 0 {
		return entity.WithAgentWorkspace(ctx, id), id, nil
	}
	sup, found, err := c.findSupervisorWorkspace(ctx, userID)
	if err != nil || !found {
		return ctx, 0, err
	}
	return entity.WithAgentWorkspace(ctx, sup.ID), sup.ID, nil
}

func (c *controller) CreateUser(ctx context.Context, u entity.User) (entity.User, error) {
	// Simple implementation if needed, but FindOrCreateUser is primary
	newUser := model.User{
		ID:        c.idgen.NextID(),
		Email:     u.Email,
		Name:      u.Name,
		Picture:   u.Picture,
		CreatedAt: time.Now(),
		UpdatedAt: time.Now(),
	}
	created, err := c.repository.CreateUser(ctx, newUser)
	if err != nil {
		return entity.User{}, err
	}
	return entity.User{
		ID:        created.ID,
		CreatedAt: created.CreatedAt,
		UpdatedAt: created.UpdatedAt,
		Email:     created.Email,
		Name:      created.Name,
		Picture:   created.Picture,
	}, nil
}

// FindUserByID looks a user up by the id carried in a token subject.
//
// Refreshing a session mints a new access token, and that token carries the
// name and picture the interface displays. Reading them here rather than
// copying them out of the refresh token means a profile edited during a long
// session is picked up at the next refresh instead of being frozen at sign-in.
func (c *controller) FindUserByID(ctx context.Context, id int64) (entity.User, error) {
	u, err := c.repository.SystemGetUser(ctx, id)
	if err != nil {
		return entity.User{}, err
	}
	return entity.User{
		ID:        u.ID,
		CreatedAt: u.CreatedAt,
		UpdatedAt: u.UpdatedAt,
		Email:     u.Email,
		Name:      u.Name,
		Picture:   u.Picture,
	}, nil
}

func (c *controller) FindUserByEmail(ctx context.Context, email string) (entity.User, error) {
	u, err := c.repository.FindUserByEmail(ctx, email)
	if err != nil {
		return entity.User{}, err
	}
	return entity.User{
		ID:        u.ID,
		CreatedAt: u.CreatedAt,
		UpdatedAt: u.UpdatedAt,
		Email:     u.Email,
		Name:      u.Name,
		Picture:   u.Picture,
	}, nil
}
