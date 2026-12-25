// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package acpv1

import (
	"context"
	"time"

	"github.com/agentrq/agentrq/backend/internal/controller/agentlink"
)

// TokenAuth resolves a bearer token to the workspace and user it was minted for. app implements it from the token service and the CRUD controller.
type TokenAuth interface {
	WorkspaceForToken(ctx context.Context, token string) (workspaceID int64, userID string, err error)
}

const (
	ErrUnauthorized err = "not a workspace access token"
	ErrForbidden    err = "no access to this workspace"
	ErrArchived     err = "workspace is archived"
	// ErrOtherRegion wraps what tells the caller which URL to use instead.
	ErrOtherRegion err = "wrong region"
)

// Workspace is the part of the workspace server this package uses, in
// agentlink's types. app hands it the workspace server, which satisfies it. It
// is declared here, not shared, so acpv1 depends on no other ACP package and on
// nothing from MCP.
type Workspace interface {
	AttachAgentLink(link agentlink.Link)
	DetachAgentLink(ctx context.Context, id string)
	HandleAgentIdentity(ctx context.Context, sessionID string, p agentlink.IdentityReport)
	HandleAgentModels(ctx context.Context, sessionID string, p agentlink.ModelsReport)
	HandleAgentEffort(ctx context.Context, sessionID string, p agentlink.EffortReport)
	HandleAgentMode(ctx context.Context, sessionID string, p agentlink.ModeReport)
	HandleAgentCommands(ctx context.Context, sessionID string, p agentlink.CommandsReport)
	HandleAgentTelemetry(ctx context.Context, sessionID string, p agentlink.TelemetryReport)
	HandlePermissionRequest(ctx context.Context, linkID string, p agentlink.PermissionRequest)
	ClosePermissionRequest(ctx context.Context, requestID string)
	RecordToolCall(ctx context.Context, taskID int64, c agentlink.ToolCall) int64
	SetToolCallStatus(ctx context.Context, id int64, status, output string)
	StreamToolCall(ctx context.Context, taskID, id int64, a agentlink.ToolActivity)
	PostAgentReply(ctx context.Context, linkID string, taskID int64, text string) (int64, error)
	StreamAgentDraft(ctx context.Context, linkID string, taskID int64, d agentlink.Draft)
	AskHuman(ctx context.Context, taskID int64, q agentlink.Question) (agentlink.Answer, error)
	CreateHumanTask(ctx context.Context, title, body string) (int64, error)
	MarkTaskOngoing(ctx context.Context, linkID string, taskID int64) error
	// MarkTaskBlocked moves an ongoing task to blocked: its turn failed, and
	// nothing more happens on it until the person answers.
	MarkTaskBlocked(ctx context.Context, linkID string, taskID int64) error
	// BlockEndedTask moves an ongoing task to blocked once the agent session
	// that held it has ended, reporting whether it did: one already moved on,
	// held by another link, or whose agent has come back, is left alone.
	BlockEndedTask(ctx context.Context, linkID string, taskID int64) (bool, error)
	// TasksLeftTo hands over, once, the tasks BlockEndedTask left ongoing for
	// the link, its agent come back: they are the link's to settle as it ends,
	// after its detach.
	TasksLeftTo(linkID string) []int64
	// TaskAgentContext is ctx naming the link's agent, as the link's own task
	// changes are made.
	TaskAgentContext(ctx context.Context, linkID string) context.Context
	OfferNextTask(ctx context.Context) int64
	AgentSession(ctx context.Context, taskID int64, agent string) (agentlink.Session, bool)
	SaveAgentSession(ctx context.Context, taskID int64, s agentlink.Session)
	// AgentChoice is asked with every name the agent goes by: a task names
	// it by either.
	AgentChoice(ctx context.Context, taskID int64, names ...string) (agentlink.Choice, bool)
	HandleAgentSessionState(ctx context.Context, linkID string, taskID int64, state string)
	// MarkAgentTurn marks the turn whose message was handed over at at, or
	// with a zero at its end.
	MarkAgentTurn(ctx context.Context, taskID int64, at time.Time)
	CutAgentTurns(ctx context.Context, linkID, agent string) ([]agentlink.CutTurn, error)
	// StartCarryOn counts a carry-on of a cut turn, false when it is not to
	// be run: the turn has ended, or another link or server took it.
	StartCarryOn(ctx context.Context, t agentlink.CutTurn, at time.Time) bool
	// MarkAgentHeard records that the agent answered something in the turn.
	MarkAgentHeard(ctx context.Context, taskID int64)
	// MissedMessages is what the person wrote in a task until until that
	// the agent may not have seen, its turn's message handed over at started.
	MissedMessages(ctx context.Context, taskID int64, started, until time.Time) ([]agentlink.Message, error)
	// RaiseCarryOns counts a cut turn's carry-ons as at least atLeast.
	RaiseCarryOns(ctx context.Context, taskID int64, atLeast int)
	ToolNames() map[string]struct{}
	// Supervisor is whether this is the account's supervisor workspace,
	// whose agent is also handed the account-wide server.
	Supervisor() bool
}
