// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"
	"unicode/utf8"

	"github.com/agentrq/agentrq/backend/internal/controller/agentlink"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	view "github.com/agentrq/agentrq/backend/internal/data/view/api"
	"github.com/agentrq/agentrq/backend/internal/service/eventbus"
	"github.com/agentrq/agentrq/backend/internal/service/mcp"
	"github.com/mustafaturan/monoflake"
	zlog "github.com/rs/zerolog/log"
)

// The entry points a native link calls. An MCP agent reaches the same
// behaviour through its tools; these are the same paths without a tool call
// around them.

// ErrWorkspaceArchived is what a native agent is told when it writes to an
// archived workspace — the same words the MCP tools answer with.
const ErrWorkspaceArchived err = "workspace is archived and read-only"

// ErrBadQuestion is a question that cannot be put to a human as asked.
const ErrBadQuestion err = "a question needs a message, and a form schema or a url"

// HandlePermissionRequest relays a native agent's permission request through
// the same path a gateway's permission_request notification takes.
func (ps *WorkspaceServer) HandlePermissionRequest(ctx context.Context, linkID string, p agentlink.PermissionRequest) {
	ps.relayPermissionRequest(ctx, linkID, p, clientIdentity{})
}

// ClosePermissionRequest marks a request the agent withdrew, or one nobody
// answered in time, as cancelled — the card and its tool call — and forgets
// it, as a Stop does for the requests a stopped task was waiting on.
func (ps *WorkspaceServer) ClosePermissionRequest(ctx context.Context, requestID string) {
	for _, call := range ps.callsWhere(func(c *permissionCall) bool { return c.p.RequestID == requestID }) {
		ps.closeCall(ctx, call)
	}
}

// RecordToolCall records a call a native agent ran without asking, as its
// tool_calls row; 0 when it was not recorded.
func (ps *WorkspaceServer) RecordToolCall(ctx context.Context, taskID int64, c agentlink.ToolCall) int64 {
	ps.countAgentToolFailure(ctx, c.Status)
	return ps.storeToolCall(ctx, taskID, agentlink.PermissionRequest{
		ToolName: c.ToolName, Description: c.Description, InputPreview: c.InputPreview, CallID: c.ID}, c.Status, c.Output)
}

// SetToolCallStatus moves a recorded call on, keeping what a failed one said
// (the repository caps it). Best-effort, like the record.
func (ps *WorkspaceServer) SetToolCallStatus(ctx context.Context, id int64, status, output string) {
	ps.countAgentToolFailure(ctx, status)
	if ps.updateToolCallStatus == nil {
		return
	}
	if err := ps.updateToolCallStatus(ctx, id, status, output); err != nil {
		zlog.Error().Err(err).Int64("tool_call_id", id).Str("status", status).Msg("failed to update tool call status")
	}
}

// toolCallActivityEvent carries what one recorded call shows as it runs.
const toolCallActivityEvent = "toolCall.activity"

// StreamToolCall puts what a native agent's recorded call shows on the
// workspace's stream: never stored, so only the pages open on its task see it.
func (ps *WorkspaceServer) StreamToolCall(_ context.Context, taskID, id int64, a agentlink.ToolActivity) {
	locations := make([]view.ToolCallLocation, len(a.Locations))
	for i, l := range a.Locations {
		locations[i] = view.ToolCallLocation{Path: l.Path, Line: l.Line}
	}
	ps.bus.Publish(ps.workspaceID, ps.userID, eventbus.Event{
		Type: toolCallActivityEvent,
		Payload: view.ToolCallActivity{
			WorkspaceID: monoflake.ID(ps.workspaceID).String(), TaskID: monoflake.ID(taskID).String(), ToolCallID: monoflake.ID(id).String(),
			Kind: a.Kind, Status: a.Status, Locations: locations, Output: a.Output, Diff: a.Diff, Added: a.Added, Removed: a.Removed,
		},
	})
}

// countAgentToolFailure counts a call of the agent's own tools that ended
// failed. A call reaches "failed" once, so it is counted once.
func (ps *WorkspaceServer) countAgentToolFailure(ctx context.Context, status string) {
	if status == "failed" {
		ps.emitTelemetry(ctx, ActionMCPAgentToolCallFail, "", clientIdentity{})
	}
}

// PostAgentReply writes the agent's answer for a task, attributed to the agent
// behind the link.
func (ps *WorkspaceServer) PostAgentReply(ctx context.Context, linkID string, taskID int64, text string) (int64, error) {
	if ps.writable(ctx) != nil {
		return 0, ErrWorkspaceArchived
	}
	return ps.reply(ps.linkTaskAgentContext(ctx, linkID), monoflake.ID(taskID).String(), text, nil, nil)
}

// AskHuman puts a question to the human in a task and waits for the answer,
// with the elicit tool's card, validation and limits.
func (ps *WorkspaceServer) AskHuman(ctx context.Context, taskID int64, q agentlink.Question) (agentlink.Answer, error) {
	if q.Message == "" {
		return agentlink.Answer{}, ErrBadQuestion
	}
	metadata := map[string]any{"type": "elicitation_request", "message": q.Message, "mode": q.Mode, "status": "pending", messageMetadataNative: true}
	switch q.Mode {
	case "form":
		if len(q.RequestedSchema) == 0 {
			return agentlink.Answer{}, ErrBadQuestion
		}
		if err := validateElicitRequestedSchema(q.RequestedSchema); err != nil {
			return agentlink.Answer{}, fmt.Errorf("invalid requestedSchema: %w", err)
		}
		metadata["requestedSchema"] = q.RequestedSchema
	case "url":
		if q.URL == "" {
			return agentlink.Answer{}, ErrBadQuestion
		}
		metadata["url"] = q.URL
	default:
		return agentlink.Answer{}, ErrBadQuestion
	}
	resp, err := ps.askOnCard(ctx, taskID, q.Message, metadata, questionTimeout(q.Timeout), q.Card, q.LinkID, q.Reaches, nil)
	if errors.Is(err, entity.ErrWorkspaceArchived) {
		err = ErrWorkspaceArchived
	}
	if err != nil {
		return agentlink.Answer{}, err
	}
	id, _ := metadata["requestId"].(string)
	if ps.unheardBy(q.LinkID, id) == nil {
		id = ""
	}
	return agentlink.Answer{Action: resp.Action, Content: resp.Content, ID: id}, nil
}

// questionTimeout is how long a question waits: the elicit tool's default for
// none, and never longer than its cap.
func questionTimeout(d time.Duration) time.Duration {
	if d <= 0 {
		return elicitDefaultTimeout
	}
	return min(d, elicitMaxTimeout)
}

// maxHumanTaskTitle is the gateway's limit for a title made from a question.
const maxHumanTaskTitle = 80

// CreateHumanTask opens a task for the human to answer a question that came
// with no task — a login asked for before any session existed.
func (ps *WorkspaceServer) CreateHumanTask(ctx context.Context, title, body string) (int64, error) {
	if ps.writable(ctx) != nil {
		return 0, ErrWorkspaceArchived
	}
	if utf8.RuneCountInString(title) > maxHumanTaskTitle {
		title = string([]rune(title)[:maxHumanTaskTitle-3]) + "..."
	}
	now := time.Now()
	created, err := ps.createTask(ctx, entity.Task{
		ID:          ps.idgen.NextID(),
		CreatedAt:   now,
		UpdatedAt:   now,
		WorkspaceID: ps.workspaceID,
		UserID:      monoflake.IDFromBase62(ps.userID).Int64(),
		CreatedBy:   "agent",
		Assignee:    "human",
		Status:      "ongoing",
		Title:       title,
		Body:        body,
	})
	if err != nil {
		return 0, err
	}
	return created.ID, nil
}

// MarkTaskOngoing records that a native agent has started a task: the moment
// its prompt is sent. Anything already past notstarted is left alone. A task
// paused since it was offered is entity.ErrTaskPaused: it is not to be prompted.
func (ps *WorkspaceServer) MarkTaskOngoing(ctx context.Context, linkID string, taskID int64) error {
	t, err := ps.getTask(ctx, taskID)
	if err != nil {
		return err
	}
	if t.Status == "paused" {
		return entity.ErrTaskPaused
	}
	if t.Status != "notstarted" {
		return nil
	}
	updated, err := ps.updateStatus(entity.WithStatusFrom(ps.linkTaskAgentContext(ctx, linkID), "notstarted"), taskID, "ongoing")
	if err != nil {
		return err
	}
	if updated.Status == "paused" {
		return entity.ErrTaskPaused
	}
	// Still ongoing: a person may have rejected it since it was read.
	if updated.Status == "ongoing" {
		ps.nameTaskAgent(ctx, taskID, 0, ps.reportedAgent(linkID))
	}
	return nil
}

// TaskOngoing reports whether a task is still ongoing, true when that cannot be
// read: a broken off task that looks finished is worse than one note too many.
func (ps *WorkspaceServer) TaskOngoing(ctx context.Context, taskID int64) bool {
	t, err := ps.getTask(ctx, taskID)
	if err != nil {
		zlog.Warn().Err(err).Int64("task_id", taskID).Msg("could not read whether a task is still ongoing")
	}
	return err != nil || t.Status == "ongoing"
}

// MarkTaskBlocked moves an ongoing task to blocked once its turn has failed:
// the agent is no longer working on it, and a message from the person puts it
// back to ongoing. A task the agent already moved on, to blocked, completed or
// rejected, is left as it is.
func (ps *WorkspaceServer) MarkTaskBlocked(ctx context.Context, linkID string, taskID int64) error {
	_, err := ps.blockOngoing(ctx, linkID, taskID)
	return err
}

// BlockEndedTask moves an ongoing task to blocked once the agent session that
// held it has ended, and reports whether it did. Left ongoing, the task reads
// as worked on by nobody, for ever, and the workspace's agent keeps it as its
// task. A task another attached link holds is still being worked on there, and
// one another link runs the task's agent for (any link, for a task naming no
// agent) is that agent come back, relaunched, to carry on; one the agent
// already moved on, to blocked, completed or rejected, is left as it is.
func (ps *WorkspaceServer) BlockEndedTask(ctx context.Context, linkID string, taskID int64) (bool, error) {
	t, err := ps.getTask(ctx, taskID)
	if err != nil || t.Status != "ongoing" {
		return false, err
	}
	for _, l := range ps.agentLinks() {
		if l.ID() == linkID {
			continue
		}
		if owns, _ := l.Dispatch(taskID); owns {
			return false, nil
		}
		if ps.runsAgent(ps.reportedAgent(l.ID()), t.ChosenAgentID) && ps.leaveTo(l.ID(), taskID) {
			return false, nil
		}
	}
	return ps.blockOngoing(ctx, linkID, taskID)
}

// leaveTo files a task BlockEndedTask left ongoing for a link that does not
// hold it, so the link's own end settles it: otherwise, the link gone too,
// nothing would look at the task again. It reports false for a link already
// detached, which has taken its tasks already, or is about to.
func (ps *WorkspaceServer) leaveTo(linkID string, taskID int64) bool {
	ps.linksMu.Lock()
	defer ps.linksMu.Unlock()
	if !slices.ContainsFunc(ps.links, func(l agentlink.Link) bool { return l.ID() == linkID }) {
		return false
	}
	if ps.leftTo == nil {
		ps.leftTo = map[string][]int64{}
	}
	if !slices.Contains(ps.leftTo[linkID], taskID) {
		ps.leftTo[linkID] = append(ps.leftTo[linkID], taskID)
	}
	return true
}

// TasksLeftTo hands over, once, the tasks left ongoing for the link. Called
// after the link's detach, so none is left to it afterwards.
func (ps *WorkspaceServer) TasksLeftTo(linkID string) []int64 {
	ps.linksMu.Lock()
	defer ps.linksMu.Unlock()
	tasks := ps.leftTo[linkID]
	delete(ps.leftTo, linkID)
	return tasks
}

// TaskAgentContext is ctx naming the link's agent.
func (ps *WorkspaceServer) TaskAgentContext(ctx context.Context, linkID string) context.Context {
	return ps.linkTaskAgentContext(ctx, linkID)
}

// blockOngoing moves an ongoing task to blocked, reporting whether it did.
func (ps *WorkspaceServer) blockOngoing(ctx context.Context, linkID string, taskID int64) (bool, error) {
	t, err := ps.getTask(ctx, taskID)
	if err != nil {
		return false, err
	}
	if t.Status != "ongoing" {
		return false, nil
	}
	updated, err := ps.updateStatus(entity.WithStatusFrom(ps.linkTaskAgentContext(ctx, linkID), "ongoing"), taskID, "blocked")
	if err != nil {
		return false, err
	}
	return updated.Status == "blocked", nil
}

// OfferNextTask runs one poller tick now, for a link that has just freed a
// slot, and reports the task it offered (0 for none). The rotation, the limit
// and the clear-before-push rules are the poller's own.
//
// Never call it from inside a link method: the tick holds pollMu while it
// pushes, and the push calls the link.
func (ps *WorkspaceServer) OfferNextTask(ctx context.Context) int64 {
	ps.pollMu.Lock()
	tasks := ps.pollTasks
	ps.pollMu.Unlock()
	if tasks == nil {
		return 0
	}
	return ps.pollOnce(tasks)
}

// ToolNames is what this workspace's tools/list answers. Read on first use
// rather than at construction, which runs under the manager's lock, and kept
// only once a listing succeeds: an empty one is a failed read, and keeping it
// would send every call to the workspace's own tools to the human.
func (ps *WorkspaceServer) ToolNames() map[string]struct{} {
	ps.toolNamesMu.Lock()
	defer ps.toolNamesMu.Unlock()
	if ps.toolNames == nil {
		if names := listToolNames(ps.mcpServer); len(names) > 0 {
			ps.toolNames = names
		} else {
			return names
		}
	}
	return ps.toolNames
}

// SetSupervisor gives the server how to tell whether its workspace is the
// account's supervisor or a fork of it, as it is now. Called before the server
// is handed out, never after.
func (ps *WorkspaceServer) SetSupervisor(fn func(context.Context) bool) {
	ps.supervisor = fn
}

// Supervisor is whether this is the account's supervisor workspace or a fork
// of it, the ones agentlaunch hands the account-wide server as well.
func (ps *WorkspaceServer) Supervisor(ctx context.Context) bool {
	return ps.supervisor != nil && ps.supervisor(ctx)
}

// toolNameTransports connects listToolNames to the server; a var so a test
// can hand it a transport that fails.
var toolNameTransports = func() (mcp.Transport, mcp.Transport) {
	c, s := mcp.NewInMemoryTransports()
	return c, s
}

// listToolNames asks a server for its tools through an in-memory client. The
// session it opens never streams, so nothing that counts live agents sees it.
func listToolNames(srv *mcp.Server) map[string]struct{} {
	names := map[string]struct{}{}
	if srv == nil {
		return names
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	clientT, serverT := toolNameTransports()
	ss, err := srv.Connect(ctx, serverT, nil)
	if err != nil {
		return names
	}
	defer ss.Close()
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "agentrq-tool-names", Version: "1"}, nil).Connect(ctx, clientT, nil)
	if err != nil {
		return names
	}
	defer cs.Close()
	for tool, err := range cs.Tools(ctx, nil) {
		if err != nil {
			break
		}
		names[tool.Name] = struct{}{}
	}
	return names
}

func (ps *WorkspaceServer) isArchived() bool {
	ps.metadataMu.RLock()
	defer ps.metadataMu.RUnlock()
	return ps.archivedAt != nil
}
