// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/internal/controller/acpv1"
	"github.com/agentrq/agentrq/backend/internal/controller/mcp"
	"github.com/agentrq/agentrq/backend/internal/data/dataerr"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/service/auth"
)

const (
	errACPUnauthorized err = "not a workspace access token"
	errACPForbidden    err = "no access to this workspace"
	errACPArchived     err = "workspace is archived"
	errACPUnavailable  err = "workspace lookup failed"
)

// acpWorkspaces is what the token check needs from the CRUD controller.
type acpWorkspaces interface {
	CheckWorkspaceAccess(ctx context.Context, workspaceID int64, userID string) (bool, error)
	GetWorkspace(ctx context.Context, req entity.GetWorkspaceRequest) (*entity.GetWorkspaceResponse, error)
}

// acpTokenAuth accepts exactly the token the workspace MCP endpoint accepts:
// one minted for one workspace's access, audience [<workspace id>, "access"]
// and nothing else. A person's session, a ticket, a refresh token, an OAuth
// code and the supervisor's token each fail the audience check.
type acpTokenAuth struct {
	tokens     auth.TokenService
	workspaces acpWorkspaces
}

func (a acpTokenAuth) resolve(ctx context.Context, token string) (int64, string, error) {
	claims, err := a.tokens.ValidateAgentToken(ctx, token)
	if errors.Is(err, auth.ErrOtherRegion) {
		return 0, "", err
	}
	if errors.Is(err, auth.ErrUnavailable) {
		return 0, "", fmt.Errorf("%w: %w", errACPUnavailable, err)
	}
	if err != nil || claims.Subject == "" || len(claims.Audience) != 2 || !auth.HasAudience(claims, "access") {
		return 0, "", errACPUnauthorized
	}
	workspace, err := auth.WorkspaceOf(claims)
	if err != nil {
		return 0, "", errACPUnauthorized
	}
	workspaceID := monoflake.IDFromBase62(workspace).Int64()
	// A lookup that fails has refused nothing: acp-gateway tries it again,
	// where "no access" ends it.
	ok, err := a.workspaces.CheckWorkspaceAccess(ctx, workspaceID, claims.Subject)
	if err != nil {
		return 0, "", fmt.Errorf("%w: %w", errACPUnavailable, err)
	}
	if !ok {
		return 0, "", errACPForbidden
	}
	ws, err := a.workspaces.GetWorkspace(ctx, entity.GetWorkspaceRequest{ID: workspaceID, UserID: claims.Subject})
	switch {
	case errors.Is(err, dataerr.ErrNotFound):
		return 0, "", errACPForbidden
	case err != nil:
		return 0, "", fmt.Errorf("%w: %w", errACPUnavailable, err)
	}
	if ws.Workspace.ArchivedAt != nil {
		return 0, "", errACPArchived
	}
	return workspaceID, claims.Subject, nil
}

// acpV1Auth speaks acpv1's errors, so that package stays free of app's.
type acpV1Auth struct{ acpTokenAuth }

func (a acpV1Auth) WorkspaceForToken(ctx context.Context, token string) (int64, string, error) {
	id, user, err := a.resolve(ctx, token)
	switch {
	case errors.Is(err, errACPForbidden):
		return 0, "", acpv1.ErrForbidden
	case errors.Is(err, errACPArchived):
		return 0, "", acpv1.ErrArchived
	case errors.Is(err, errACPUnavailable):
		return 0, "", fmt.Errorf("%w: %w", acpv1.ErrUnavailable, err)
	case errors.Is(err, auth.ErrOtherRegion):
		return 0, "", fmt.Errorf("%w: %w", acpv1.ErrOtherRegion, err)
	case err != nil:
		return 0, "", acpv1.ErrUnauthorized
	}
	return id, user, nil
}

// Holder is who a token was made for, empty for the account's own, and the
// machine session of the agent it was, empty for one no machine was sent.
func (a acpV1Auth) Holder(token string) (member, session string, ok bool) {
	claims, err := a.tokens.AgentClaimsUnasked(token)
	if err != nil {
		return "", "", false
	}
	return claims.Member, claims.Session, true
}

// Gone closes once the member a connection's token was made for may no longer
// work on its account; nil for the account's own.
func (a acpV1Auth) Gone(ctx context.Context, token string) <-chan struct{} {
	// Not asked again here: the watch asks at once, and only a no ends it, where
	// an add-on that failed just now would look like one.
	claims, err := a.tokens.AgentClaimsUnasked(token)
	if err != nil {
		closed := make(chan struct{})
		close(closed)
		return closed
	}
	return a.tokens.MemberGone(ctx, claims)
}

// acpCounter is what the ACP telemetry needs from the CRUD controller.
type acpCounter interface {
	RecordACPV1(ctx context.Context, req entity.RecordACPV1Request)
}

// countACPV1 builds one of the engine's telemetry hooks: kind says which
// (zero for OnConnect, Turn for OnTurn, Logout for OnLogout, Restore and
// RestoreFail for OnRestore and OnRestoreFail, Restart for OnRestart,
// Streamed for OnStreamed, ModeSelect for OnModeSelect, TakeOver for
// OnTakeOver).
func countACPV1(rec acpCounter, kind entity.RecordACPV1Request) func(ctx context.Context, workspaceID int64, userID string) {
	return func(ctx context.Context, workspaceID int64, userID string) {
		req := kind
		req.UserID, req.WorkspaceID = monoflake.IDFromBase62(userID).Int64(), workspaceID
		rec.RecordACPV1(ctx, req)
	}
}

// acpDeps is what mounting the native ACP endpoints takes.
type acpDeps struct {
	hub        *acpv1.Hub
	auth       acpTokenAuth
	counter    acpCounter
	workspaces *mcp.Manager
	mcpURL     string
	// coreMCPHosts are CoreMCP's own hosts, none on a local domain.
	coreMCPHosts []string
	appVersion   string
}

const acpV1Path = "/api/acp/v1"

// mountACP serves native ACP v1 at exactly /api/acp/v1, for acp-gateway in
// native mode. It is on the stdlib mux for the same hijacking reason as the
// other sockets, and never also a Fiber route: the mux would shadow it.
// The gateway calls it at the origin of mcpURL, whose host CoreMCP takes every
// path of, so it is also registered there by name, which wins.
func mountACP(mux *http.ServeMux, d acpDeps) {
	h := &acpv1.Handler{
		Hub:  d.hub,
		Auth: acpV1Auth{d.auth},
		NewEngine: acpv1.NewEngineFactory(acpv1.EngineDeps{
			Workspace:     func(id int64, userID string) acpv1.Workspace { return d.workspaces.Get(id, userID) },
			MCPURL:        d.mcpURL,
			AppVersion:    d.appVersion,
			OnConnect:     countACPV1(d.counter, entity.RecordACPV1Request{}),
			OnTurn:        countACPV1(d.counter, entity.RecordACPV1Request{Turn: true}),
			OnLogout:      countACPV1(d.counter, entity.RecordACPV1Request{Logout: true}),
			OnRestore:     countACPV1(d.counter, entity.RecordACPV1Request{Restore: true}),
			OnRestoreFail: countACPV1(d.counter, entity.RecordACPV1Request{RestoreFail: true}),
			OnRestart:     countACPV1(d.counter, entity.RecordACPV1Request{Restart: true}),
			OnStreamed:    countACPV1(d.counter, entity.RecordACPV1Request{Streamed: true}),
			OnModeSelect:  countACPV1(d.counter, entity.RecordACPV1Request{ModeSelect: true}),
			OnTakeOver:    countACPV1(d.counter, entity.RecordACPV1Request{TakeOver: true}),
		}),
	}
	for _, host := range append([]string{""}, d.coreMCPHosts...) {
		mux.Handle(host+acpV1Path, h)
	}
}
