// Copyright 2027 Contextual, Inc. https://agentrq.com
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
	// ErrUnavailable is a token that could not be checked: nothing is refused.
	ErrUnavailable err = "the workspace cannot be looked up"
)

// Workspace is the part of the workspace server this package uses, in
// agentlink's types. app hands it the workspace server, which satisfies it. It
// is declared here, not shared, so acpv1 depends on no other ACP package and on
// nothing from MCP.
type Workspace interface {
	// AccountClosed is whether the workspace's account is closed, whose agent
	// is given nothing.
	AccountClosed() bool
	// AccountClosing is closed once it is, at once if it is already, until ctx
	// ends; nil where no account is closed.
	AccountClosing(ctx context.Context) <-chan struct{}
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
	// ToolsOpening notes that a session is about to be opened, named toolsID to
	// the workspace's MCP server.
	ToolsOpening(linkID, toolsID string)
	// TurnStarted notes that the session toolsID names is prompted for a task.
	TurnStarted(linkID, toolsID string, taskID int64)
	// TurnGivenUp notes that a stopped turn is no longer waited for: its agent
	// never answered, and may still be at work in it.
	TurnGivenUp(linkID, toolsID string)
	// TaskOngoing reports whether a task is still the agent's and ongoing,
	// true when that cannot be read.
	TaskOngoing(ctx context.Context, taskID int64) bool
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
	AgentSession(ctx context.Context, taskID int64, agent string) (agentlink.Session, bool, error)
	SaveAgentSession(ctx context.Context, taskID int64, s agentlink.Session)
	// AgentChoice is asked with every name the agent goes by: a task names
	// it by either.
	AgentChoice(ctx context.Context, taskID int64, names ...string) (agentlink.Choice, bool)
	HandleAgentSessionState(ctx context.Context, linkID string, taskID int64, state string)
	// MarkAgentTurn marks the turn whose message was handed over at at, and
	// reports whether it could.
	MarkAgentTurn(ctx context.Context, taskID int64, at time.Time) bool
	// EndAgentTurn marks a turn ended, false when another link or server took
	// it, whose end is then theirs to post. marked is whether this ended it,
	// rather than a Stop before.
	EndAgentTurn(ctx context.Context, t agentlink.CutTurn) (ours, marked bool)
	// AskAfterOutage is the question to put to the agent once a turn that was
	// taken over has ended, marked as the task's running turn; false when the
	// task is not left unfinished, or another asks. LeftUnfinished is whether
	// it still is: ongoing, with nothing in it waiting for the person or the
	// agent.
	AskAfterOutage(ctx context.Context, taskID int64) (turn agentlink.CutTurn, question string, ok bool)
	LeftUnfinished(ctx context.Context, taskID int64) bool
	// HolderOfTurn is who the task's turn is marked as run by.
	HolderOfTurn(ctx context.Context, t agentlink.CutTurn) agentlink.TurnHolder
	// TakeOverTurn moves a running turn to the link, false when it is not the
	// link's to take. After an error the turn is read again before the next try:
	// it may have been taken.
	TakeOverTurn(ctx context.Context, linkID string, t agentlink.CutTurn) (agentlink.TakenTurn, bool, error)
	// TakenRequest is the card of a request the agent still waits on in a turn
	// taken over: the id it goes on under, "" for none, and the answer given
	// meanwhile, "" for none yet. With none yet, wait is called with the id
	// before any answer to it is looked for. TakenQuestion is the same for a
	// question, whose card AskHuman then waits on.
	TakenRequest(ctx context.Context, linkID string, t agentlink.CutTurn, key string, p agentlink.PermissionRequest, wait func(id string)) (id, behavior string)
	TakenQuestion(ctx context.Context, t agentlink.CutTurn, q agentlink.Question) *agentlink.TakenQuestion
	// AnswerNow is what a person's answer to the link's request or question
	// comes to now, asked before one the agent may not have is sent again;
	// false for one that stands as it was given. AgentHasAnswer records that
	// the agent has it, AgentLeftRequest that it withdrew the request first.
	AnswerNow(ctx context.Context, linkID, requestID string) (behavior string, ok bool)
	AgentHasAnswer(ctx context.Context, linkID, requestID string)
	AgentLeftRequest(ctx context.Context, linkID, requestID string)
	// TurnMoves records that a turn is cut off by this server going away, or
	// letting the account go: should nobody take it over, its task says so.
	TurnMoves(ctx context.Context, t agentlink.CutTurn)
	// LeaveTurn lets go of a turn that goes on elsewhere, before the detach.
	LeaveTurn(linkID string, taskID int64)
	// CloseCutTurn closes the cards of a cut turn nobody takes over, and with
	// ended its footer.
	CloseCutTurn(ctx context.Context, t agentlink.CutTurn, ended bool)
	// CloseLeftTurns closes the turns marked in the workspace that no agent
	// here runs or is to carry on.
	CloseLeftTurns(ctx context.Context)
	// AgentHasMessages records that the task's agent has these messages of the
	// person's.
	AgentHasMessages(ctx context.Context, taskID int64, ids []int64)
	// AgentReadsMessages tells the page so, and has them wait on.
	AgentReadsMessages(taskID int64, ids []int64)
	// WrittenSince is what the person wrote in the task between two times.
	WrittenSince(ctx context.Context, taskID int64, after, until time.Time) ([]agentlink.Message, error)
	CutAgentTurns(ctx context.Context, linkID, agent string) ([]agentlink.CutTurn, error)
	// MovableAgentTurns lists the turns the link may take over while they run:
	// CutAgentTurns' and those of tasks the agent closed or blocked in them.
	MovableAgentTurns(ctx context.Context, linkID, agent string) ([]agentlink.CutTurn, error)
	// StartCarryOn counts a carry-on of a cut turn, false when it is not to
	// be run: the turn has ended, or another link or server took it.
	StartCarryOn(ctx context.Context, t agentlink.CutTurn, at time.Time) bool
	// CarryOnTask is a task and its newest messages, for an agent that
	// carries it on.
	CarryOnTask(ctx context.Context, taskID int64) (string, error)
	// DeniedCommand is the command of the last approval answered in a turn of
	// the task's prompted at since, when that answer was a no; zero for any
	// other turn.
	DeniedCommand(ctx context.Context, taskID int64, since time.Time) agentlink.Denial
	// BlockAfterDeny moves the task to blocked, only while it is still the
	// agent's and ongoing, its workspace is not archived, and the person has
	// written nothing since since but the messages in except. After an error
	// too, as the turn ends the same way.
	BlockAfterDeny(ctx context.Context, linkID string, taskID int64, since time.Time, except []int64) (bool, error)
	// PostDeniedNote posts the note of a turn the agent ended over that no,
	// which keeps the command.
	PostDeniedNote(ctx context.Context, linkID string, taskID int64, note string, denial agentlink.Denial) error
	// StoppedOnDeny is that denial, and its note, while the agent has not been
	// told of it; zero for none.
	StoppedOnDeny(ctx context.Context, taskID int64) (denial agentlink.Denial, note int64)
	// ToldOfDeny records that the agent has been told of the note's command.
	ToldOfDeny(ctx context.Context, taskID, note int64)
	// RaiseCarryOns counts a cut turn's carry-ons as at least atLeast.
	RaiseCarryOns(ctx context.Context, taskID int64, atLeast int)
	ToolNames() map[string]struct{}
	// Supervisor is whether this is the account's supervisor workspace or a
	// fork of it, whose agent is also handed the account-wide server.
	Supervisor(ctx context.Context) bool
}
