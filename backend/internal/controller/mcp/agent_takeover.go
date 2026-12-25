// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"cmp"
	"context"
	"encoding/json"
	"slices"
	"strings"
	"time"

	"github.com/agentrq/agentrq/backend/internal/controller/agentlink"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/mustafaturan/monoflake"
	zlog "github.com/rs/zerolog/log"
)

// A turn taken over: one a native agent is running as its connection moves to
// this server from another, or from an older connection here. Everything known
// of it is read from the database: the server it left keeps nothing for this one.

const (
	messageTypePermission  = "permission_request"
	messageTypeElicitation = "elicitation_request"
)

// cardMetadata is what a turn's messages say of themselves.
type cardMetadata struct {
	Type          string         `json:"type"`
	Text          string         `json:"text"`
	RequestID     string         `json:"requestId"`
	Status        string         `json:"status"`
	ToolName      string         `json:"toolName"`
	Description   string         `json:"description"`
	InputPreview  string         `json:"inputPreview"`
	Mode          string         `json:"mode"`
	Message       string         `json:"message"`
	URL           string         `json:"url"`
	ExpiresAt     time.Time      `json:"expiresAt"`
	Content       map[string]any `json:"content"`
	TurnStartedAt string         `json:"turnStartedAt"`
	Held          bool           `json:"heldForAgent"`
}

func cardOf(m entity.Message) cardMetadata {
	var c cardMetadata
	_ = json.Unmarshal(m.MetadataJSON, &c)
	return c
}

// TakeOverTurn moves the running turn t to the link linkID, false when it is
// not the link's to take: it ended, or was carried on or taken by another.
func (ps *WorkspaceServer) TakeOverTurn(ctx context.Context, linkID string, t agentlink.CutTurn) (agentlink.TakenTurn, bool) {
	if ps.agentSessions == nil {
		return agentlink.TakenTurn{}, false
	}
	// All that can fail is read before the turn is claimed: claimed and not
	// rebuilt, it would be nobody's.
	task, err := ps.getTask(ctx, t.TaskID)
	if err != nil {
		zlog.Warn().Err(err).Int64("task_id", t.TaskID).Msg("could not read a task whose running turn was offered")
		return agentlink.TakenTurn{}, false
	}
	calls, err := ps.agentSessions.TurnCalls(ctx, t)
	if err != nil {
		zlog.Warn().Err(err).Int64("task_id", t.TaskID).Msg("could not read the tool calls of a running turn")
		return agentlink.TakenTurn{}, false
	}
	ok, err := ps.agentSessions.TakeOver(ctx, t)
	if err != nil {
		zlog.Warn().Err(err).Int64("task_id", t.TaskID).Msg("could not take a running turn over")
	}
	if err != nil || !ok {
		return agentlink.TakenTurn{}, false
	}
	taken := agentlink.TakenTurn{Turn: t, Calls: calls}
	taken.Turn.CarryOns++
	var footer *entity.Message
	for i, m := range oldestFirst(task) {
		c := cardOf(m)
		switch {
		case c.Type == MessageTypeAgentUsage:
			footer = &task.Messages[i]
		case m.CreatedAt.Before(t.StartedAt):
		case c.Type == MessageTypeAgentThought:
			taken.Said = append(taken.Said, agentlink.TelemetryReport{Kind: agentTelemetryKindThought, Text: c.Text})
		case c.Type == MessageTypeAgentNotice:
			taken.Said = append(taken.Said, agentlink.TelemetryReport{Kind: agentTelemetryKindNotice, Text: c.Text})
		}
	}
	if footer != nil {
		ps.adoptFooter(ctx, linkID, t, *footer)
	}
	return taken, true
}

// oldestFirst sorts a task's messages in place, and returns them.
func oldestFirst(t entity.Task) []entity.Message {
	slices.SortFunc(t.Messages, func(a, b entity.Message) int { return cmp.Compare(a.ID, b.ID) })
	return t.Messages
}

// TakenRequest finds the card of a request made in the turn t, taken over
// since, that the agent still waits on: the id it was asked under, and the
// answer given while nobody ran the turn, "" for none yet. key is the
// request's id without the link's own part. The card must ask about the very
// same call: an agent may use an id twice, and a person approves what they read.
func (ps *WorkspaceServer) TakenRequest(ctx context.Context, linkID string, t agentlink.CutTurn, key string, p agentlink.PermissionRequest) (id, behavior string) {
	m, c, ok := ps.lastCard(ctx, t, messageTypePermission, func(c cardMetadata) bool {
		return requestKey(c.RequestID) == key && c.ToolName == p.ToolName && c.Description == p.Description && c.InputPreview == p.InputPreview
	})
	switch {
	case !ok:
		return "", ""
	case c.Status == "pending":
		ps.restoreRequest(linkID, t.TaskID, m.ID, c)
		return c.RequestID, ""
	case !c.Held:
		return "", "" // the agent had that answer
	}
	ps.unhold(ctx, t.TaskID, m.ID)
	ps.cleanupRequest(c.RequestID)
	if c.Status == "deny" {
		return c.RequestID, "deny"
	}
	return c.RequestID, "allow"
}

// requestKey is a native request's id without its link's part, "acp1:<id>:",
// which is another once its turn was taken over.
func requestKey(requestID string) string {
	parts := strings.SplitN(requestID, ":", 3)
	if len(parts) < 3 {
		return requestID
	}
	return parts[2]
}

// TakenQuestion finds the card of a question asked in the turn t, taken over
// since, that the agent still waits on; nil for none.
func (ps *WorkspaceServer) TakenQuestion(ctx context.Context, t agentlink.CutTurn, q agentlink.Question) *agentlink.TakenQuestion {
	m, c, ok := ps.lastCard(ctx, t, messageTypeElicitation, func(c cardMetadata) bool {
		return c.Mode == q.Mode && c.Message == q.Message && c.URL == q.URL
	})
	if !ok {
		return nil
	}
	taken := &agentlink.TakenQuestion{MessageID: m.ID, ID: c.RequestID, ExpiresAt: c.ExpiresAt}
	switch {
	case c.Status == "pending" && !ps.awaitsAnswer(c.RequestID) && time.Now().Before(c.ExpiresAt):
		return taken
	case c.Held:
		ps.unhold(ctx, t.TaskID, m.ID)
		taken.Answer = &agentlink.Answer{Action: c.Status, Content: c.Content}
		return taken
	}
	return nil
}

// lastCard is the newest card of a type asked in the turn t that match picks.
func (ps *WorkspaceServer) lastCard(ctx context.Context, t agentlink.CutTurn, messageType string, match func(cardMetadata) bool) (entity.Message, cardMetadata, bool) {
	task, err := ps.getTask(ctx, t.TaskID)
	if err != nil {
		zlog.Warn().Err(err).Int64("task_id", t.TaskID).Msg("could not read the cards of a turn taken over")
		return entity.Message{}, cardMetadata{}, false
	}
	for _, m := range slices.Backward(oldestFirst(task)) {
		if m.CreatedAt.Before(t.StartedAt) {
			break
		}
		if c := cardOf(m); c.Type == messageType && match(c) {
			return m, c, true
		}
	}
	return entity.Message{}, cardMetadata{}, false
}

// messageMetadataHeld marks an answer given while its turn was on its way to
// another connection, until the agent has it.
const messageMetadataHeld = "heldForAgent"

// unhold marks a held answer as handed to the agent, so it is given once.
func (ps *WorkspaceServer) unhold(ctx context.Context, taskID, msgID int64) {
	if ps.updateMessageMetadata == nil {
		return
	}
	if err := ps.updateMessageMetadata(ctx, taskID, msgID, map[string]any{messageMetadataHeld: nil}); err != nil {
		zlog.Warn().Err(err).Int64("task_id", taskID).Int64("message_id", msgID).Msg("could not mark a held answer as given")
	}
}

// restoreRequest files a permission request as the server that posted its card
// had it, so an answer to the card finds it. No link is waiting on it yet when
// linkID is "".
func (ps *WorkspaceServer) restoreRequest(linkID string, taskID, msgID int64, c cardMetadata) {
	p := agentlink.PermissionRequest{RequestID: c.RequestID, TaskID: monoflake.ID(taskID).String(),
		ToolName: c.ToolName, Description: c.Description, InputPreview: c.InputPreview, RuleName: c.Description}
	ps.permissionRequestsMu.Lock()
	ps.permissionRequests[c.RequestID] = linkID
	ps.permissionRequestsMu.Unlock()
	ps.requestToolsMu.Lock()
	ps.requestTools[c.RequestID] = p.AutoAllowName()
	ps.requestToolsMu.Unlock()
	ps.requestParamsMu.Lock()
	ps.requestParams[c.RequestID] = &p
	ps.requestParamsMu.Unlock()
	ps.permissionResponsesMu.Lock()
	ps.permissionResponses[c.RequestID] = msgID
	ps.permissionResponsesMu.Unlock()
	ps.requestTaskIDsMu.Lock()
	ps.requestTaskIDs[c.RequestID] = taskID
	ps.requestTaskIDsMu.Unlock()
}

// adoptFooter makes a task's footer the link's to revise, so the turn's end
// writes no second one, and has it say the turn is running if it does not.
func (ps *WorkspaceServer) adoptFooter(ctx context.Context, linkID string, t agentlink.CutTurn, footer entity.Message) {
	ps.agentTelemetryMessagesMu.Lock()
	ps.agentTelemetryMessages[agentTelemetryMessageKey(t.TaskID, agentTelemetryKindUsage)] = footer.ID
	ps.agentTelemetryMessagesMu.Unlock()
	ps.rememberUsageMessage(linkID, t.TaskID, footer.ID)
	if cardOf(footer).TurnStartedAt != "" || ps.updateMessageMetadata == nil {
		return
	}
	update := map[string]any{MessageMetadataTurnStartedAt: nowFunc().UTC().Format(time.RFC3339Nano), MessageMetadataSessionEnded: false}
	if err := ps.updateMessageMetadata(ctx, t.TaskID, footer.ID, update); err != nil {
		zlog.Warn().Err(err).Int64("task_id", t.TaskID).Msg("could not mark a turn taken over as running")
	}
}

// LeaveTurn lets go of a task's footer, so the link's detach does not say on
// it that its agent has gone: the task's turn goes on elsewhere.
func (ps *WorkspaceServer) LeaveTurn(linkID string, taskID int64) {
	key := agentTelemetryMessageKey(taskID, agentTelemetryKindUsage)
	ps.agentUsageMessagesMu.Lock()
	delete(ps.agentUsageMessages[linkID], key)
	ps.agentUsageMessagesMu.Unlock()
	ps.agentTelemetryMessagesMu.Lock()
	delete(ps.agentTelemetryMessages, key)
	ps.agentTelemetryMessagesMu.Unlock()
}

// HolderOfTurn is who the task's turn is marked as run by, as t's runner asks.
func (ps *WorkspaceServer) HolderOfTurn(ctx context.Context, t agentlink.CutTurn) agentlink.TurnHolder {
	if ps.agentSessions == nil {
		return agentlink.TurnMine
	}
	now, marked, err := ps.agentSessions.Turn(ctx, t.TaskID)
	switch {
	case err != nil:
		zlog.Warn().Err(err).Int64("task_id", t.TaskID).Msg("could not read who runs a task's turn")
		return agentlink.TurnMine
	case !marked:
		return agentlink.TurnOver
	case !t.Held(now):
		return agentlink.TurnOthers
	}
	return agentlink.TurnMine
}

// EndAgentTurn marks the turn t ended, and reports whether its end is the
// caller's to post: false only when another took the turn, since a mark that
// is gone (the person's Stop) or cannot be read must not cost the answer.
func (ps *WorkspaceServer) EndAgentTurn(ctx context.Context, t agentlink.CutTurn) bool {
	if ps.agentSessions == nil {
		return true
	}
	ended, err := ps.agentSessions.EndTurn(ctx, t)
	if err != nil {
		zlog.Warn().Err(err).Int64("task_id", t.TaskID).Msg("could not mark the task's agent turn ended")
		return true
	}
	return ended || ps.HolderOfTurn(ctx, t) != agentlink.TurnOthers
}

// WrittenSince is what the person wrote in a task after after and until until,
// oldest first.
func (ps *WorkspaceServer) WrittenSince(ctx context.Context, taskID int64, after, until time.Time) ([]agentlink.Message, error) {
	t, err := ps.getTask(ctx, taskID)
	if err != nil {
		return nil, err
	}
	var written []agentlink.Message
	for _, m := range oldestFirst(t) {
		if m.Sender == "agent" || !m.CreatedAt.After(after) || m.CreatedAt.After(until) {
			continue
		}
		text := m.Text
		if atts := formatAttachments(m.Attachments); atts != "" {
			text += "\n" + atts
		}
		var click struct {
			Action json.RawMessage `json:"a2uiAction"`
		}
		if json.Unmarshal(m.MetadataJSON, &click) == nil && len(click.Action) > 0 {
			text += "\n[A2UI action] " + string(click.Action)
		}
		written = append(written, agentlink.Message{Text: text, At: m.CreatedAt, Attachments: ps.linkAttachments(taskID, m.Attachments)})
	}
	return written, nil
}

// turnMoves reports whether a task's turn is marked as running and no link
// here runs it: its agent is on its way, or may be.
func (ps *WorkspaceServer) turnMoves(ctx context.Context, taskID int64) bool {
	if ps.agentSessions == nil || taskID == 0 {
		return false
	}
	if _, held := ps.linkHolding(taskID); held {
		return false
	}
	_, marked, err := ps.agentSessions.Turn(ctx, taskID)
	return err == nil && marked
}

// pendingCard is a task's card still waiting for an answer to requestID.
func (ps *WorkspaceServer) pendingCard(ctx context.Context, taskID int64, messageType, requestID string) (int64, cardMetadata, bool) {
	t, err := ps.getTask(ctx, taskID)
	if err != nil {
		return 0, cardMetadata{}, false
	}
	for _, m := range t.Messages {
		if c := cardOf(m); c.Type == messageType && c.RequestID == requestID && c.Status == "pending" {
			return m.ID, c, true
		}
	}
	return 0, cardMetadata{}, false
}

// restoreMovingRequest files a request this server never saw, when its card
// waits in a task whose turn is on its way here: the answer is then kept on
// the card for whoever takes the turn over.
func (ps *WorkspaceServer) restoreMovingRequest(ctx context.Context, taskID int64, requestID string) bool {
	if !ps.turnMoves(ctx, taskID) {
		return false
	}
	msgID, c, ok := ps.pendingCard(ctx, taskID, messageTypePermission, requestID)
	if ok {
		ps.restoreRequest("", taskID, msgID, c)
	}
	return ok
}

// HoldElicitationAnswer keeps the answer to a question nobody here waits on, on
// its card, for whoever takes over the turn that asked it. False when the
// turn is not on its way, or the card no longer waits.
func (ps *WorkspaceServer) HoldElicitationAnswer(ctx context.Context, taskID int64, requestID, action string, content map[string]any) bool {
	if ps.updateMessageMetadata == nil || !ps.turnMoves(ctx, taskID) {
		return false
	}
	msgID, c, ok := ps.pendingCard(ctx, taskID, messageTypeElicitation, requestID)
	if !ok || time.Now().After(c.ExpiresAt) {
		return false
	}
	update := map[string]any{"status": action, messageMetadataHeld: true}
	if content != nil {
		update["content"] = content
	}
	return ps.updateMessageMetadata(ctx, taskID, msgID, update) == nil
}

// CloseCutTurn closes what a cut turn left for the next one to take over, when
// that is not coming: its cards, which nobody waits on any more, and with
// ended the footer, which would hold the composer once an agent is back.
func (ps *WorkspaceServer) CloseCutTurn(ctx context.Context, t agentlink.CutTurn, ended bool) {
	task, err := ps.getTask(ctx, t.TaskID)
	if err != nil || ps.updateMessageMetadata == nil {
		return
	}
	update := func(msgID int64, metadata map[string]any) {
		if err := ps.updateMessageMetadata(ctx, t.TaskID, msgID, metadata); err != nil {
			zlog.Warn().Err(err).Int64("task_id", t.TaskID).Int64("message_id", msgID).Msg("could not close what a cut turn left open")
		}
	}
	var footer int64
	marked, asked := false, false
	for _, m := range oldestFirst(task) {
		c := cardOf(m)
		switch {
		case c.Type == MessageTypeAgentUsage:
			footer, marked = m.ID, c.TurnStartedAt != ""
		case c.Status != "pending" || m.CreatedAt.Before(t.StartedAt):
		case c.Type == messageTypePermission:
			asked = true
			ps.cleanupRequest(c.RequestID)
			update(m.ID, map[string]any{"status": "cancelled"})
		case c.Type == messageTypeElicitation && !ps.awaitsAnswer(c.RequestID):
			update(m.ID, map[string]any{"status": "cancel"})
		}
	}
	if ended && marked {
		update(footer, map[string]any{MessageMetadataTurnStartedAt: nil, MessageMetadataReportedAt: nowFunc().UTC().Format(time.RFC3339Nano)})
	}
	if !asked && !ended || ps.agentSessions == nil {
		return
	}
	calls, err := ps.agentSessions.TurnCalls(ctx, t)
	if err != nil {
		zlog.Warn().Err(err).Int64("task_id", t.TaskID).Msg("could not read a cut turn's tool calls to close them")
	}
	for _, rows := range calls {
		for _, c := range rows {
			if c.Status == "pending" || ended && c.Status == "running" {
				ps.SetToolCallStatus(ctx, c.Row, "cancelled", "")
			}
		}
	}
}

// awaitsAnswer reports whether a question is waited on in this process.
func (ps *WorkspaceServer) awaitsAnswer(requestID string) bool {
	ps.elicitationsMu.Lock()
	defer ps.elicitationsMu.Unlock()
	_, ok := ps.elicitations[requestID]
	return ok
}
