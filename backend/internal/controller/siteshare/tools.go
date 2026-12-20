// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package siteshare

import (
	"context"
	"encoding/json"
	"errors"
	"slices"

	"github.com/agentrq/agentrq/backend/audit"
	"github.com/mustafaturan/monoflake"
	"github.com/rs/zerolog"
	"gorm.io/gorm"

	"github.com/agentrq/agentrq/backend/internal/controller/sitetools"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	mapper "github.com/agentrq/agentrq/backend/internal/mapper/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
)

// Tools is the workspace MCP server's mcp.SiteToolsBackend: the sites shared
// into a workspace, and the route to the browser that shared them.
type Tools struct {
	Repo base.Repository
	Hub  *sitetools.Hub
}

func (b Tools) share(userID int64, r model.SiteShare) entity.SiteShare {
	sh := mapper.FromSiteShareModelToSiteShareEntity(r)
	if sh.Tools == nil {
		sh.Tools = []entity.SiteTool{}
	}
	sh.Online = r.InstanceID == b.Hub.InstanceID() && b.Hub.Online(userID, r.BrowserID)
	return sh
}

func (b Tools) List(ctx context.Context, workspaceID, userID int64) ([]entity.SiteShare, error) {
	rows, err := b.Repo.ListSiteSharesForWorkspace(ctx, workspaceID, userID)
	if err != nil {
		return nil, err
	}
	out := make([]entity.SiteShare, 0, len(rows))
	for _, r := range rows {
		out = append(out, b.share(userID, r))
	}
	return out, nil
}

func (b Tools) Get(ctx context.Context, workspaceID, userID int64, origin string) (entity.SiteShare, bool, error) {
	r, err := b.Repo.GetSiteShare(ctx, workspaceID, userID, origin)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return entity.SiteShare{}, false, nil
	}
	if err != nil {
		return entity.SiteShare{}, false, err
	}
	return b.share(userID, r), true, nil
}

func (b Tools) AllowAlways(ctx context.Context, workspaceID, userID int64, origin, tool string) error {
	r, err := b.Repo.GetSiteShare(ctx, workspaceID, userID, origin)
	if err != nil {
		return err
	}
	var names []string
	_ = json.Unmarshal([]byte(r.AlwaysAllow), &names)
	if slices.Contains(names, tool) {
		return nil
	}
	if err := b.Repo.SetSiteShareAlwaysAllow(ctx, r.ID, append(names, tool)); err != nil {
		return err
	}
	auditSite(ctx, audit.SiteToolAllowAlways, workspaceID, userID, tool).Msg("site tool allowed always")
	return nil
}

// auditSite starts the audit line of a site tool's use: the workspace and the
// tool's name. Never the site's address, nor what the tool was given or
// answered. The account is named when ctx's client names none.
func auditSite(ctx context.Context, a audit.Action, workspaceID, userID int64, tool string) *zerolog.Event {
	e := audit.SuccessFromContext(ctx, a)
	if client, ok := audit.ClientFromContext(ctx); !ok || client.UserID == "" {
		e = e.Str("user_id", monoflake.ID(userID).String())
	}
	return e.Str("workspace_id", monoflake.ID(workspaceID).String()).Str("tool", tool)
}

// Call routes through this instance's hub. A browser whose socket another
// instance holds cannot be reached from here: calls are never relayed.
func (b Tools) Call(ctx context.Context, userID int64, share entity.SiteShare, tool string, args json.RawMessage) (string, *sitetools.Image, error) {
	if share.InstanceID != b.Hub.InstanceID() && !b.Hub.Online(userID, share.BrowserID) {
		return "", nil, sitetools.ErrOtherInstance
	}
	f, err := b.Hub.Call(ctx, userID, share.BrowserID, share.Origin, tool, args)
	if err != nil {
		return "", nil, err
	}
	// The page ran it: a tool that reported a failure was still called.
	auditSite(ctx, audit.SiteToolCall, share.WorkspaceID, userID, tool).Bool("tool_failed", f.Error != "").Msg("site tool called")
	if f.Error != "" {
		return "", nil, &sitetools.ToolFailedError{Message: f.Error}
	}
	return f.Text, f.Image, nil
}
