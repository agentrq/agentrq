// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/agentrq/agentrq/backend/internal/controller/agentlink"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/service/recovery"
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
	MovedTurn     string         `json:"movedTurn"`
	TakenOverAt   time.Time      `json:"takenOverAt"`
	Held          bool           `json:"heldForAgent"`
	Expired       bool           `json:"expired"`
	AskedAgain    bool           `json:"askedAgain"`
	Native        bool           `json:"nativeAgent"`
	Schema        map[string]any `json:"requestedSchema"`
	TaskClosed    string         `json:"taskClosed"`
	AnsweredAt    time.Time      `json:"answeredAt"`
	HadAt         time.Time      `json:"hadAnswerAt"`
	DecidedBy     string         `json:"decidedBy"`
}

// closedByTask reports whether a permission card was refused because its task
// was completed, rejected or moved while it waited. An allow kept for the agent
// counts too: it read the card before the task closed, and was written after.
func (c cardMetadata) closedByTask() bool {
	return c.TaskClosed != "" && (c.Status == "deny" || c.Held) || c.stopped()
}

// stopped reports whether moving its task cancelled a permission card.
func (c cardMetadata) stopped() bool {
	return c.TaskClosed != "" && c.Status == "cancelled"
}

// asksFor reports whether a permission card asks about the very call p is.
func (c cardMetadata) asksFor(p agentlink.PermissionRequest) bool {
	return p.SameCall(agentlink.PermissionRequest{ToolName: c.ToolName, Description: c.Description, InputPreview: c.InputPreview})
}

func cardOf(m entity.Message) cardMetadata {
	var c cardMetadata
	_ = json.Unmarshal(m.MetadataJSON, &c)
	return c
}

// TakeOverTurn moves the running turn t to the link linkID, false when it is
// not the link's to take: it ended, or was carried on or taken by another. With
// agentlink.ErrMaybeTaken it may be the link's all the same, its take-over
// written and the answer lost: it is then counted once more than t.
func (ps *WorkspaceServer) TakeOverTurn(ctx context.Context, linkID string, t agentlink.CutTurn) (agentlink.TakenTurn, bool, error) {
	if ps.agentSessions == nil {
		return agentlink.TakenTurn{}, false, nil
	}
	// All that can fail is read before the turn is claimed: claimed and not
	// rebuilt, it would be nobody's.
	task, err := ps.getTask(ctx, t.TaskID)
	if err != nil {
		return agentlink.TakenTurn{}, false, fmt.Errorf("could not read a task whose running turn was offered: %w", err)
	}
	calls, err := ps.agentSessions.TurnCalls(ctx, t)
	if err != nil {
		return agentlink.TakenTurn{}, false, fmt.Errorf("could not read the tool calls of a running turn: %w", err)
	}
	ok, err := ps.agentSessions.TakeOver(ctx, t)
	if err != nil {
		return agentlink.TakenTurn{}, false, fmt.Errorf("%w: %w", agentlink.ErrMaybeTaken, err)
	}
	if !ok {
		return agentlink.TakenTurn{}, false, nil
	}
	taken := agentlink.TakenTurn{Turn: t, Calls: calls, Asked: map[string]bool{}}
	taken.Turn.CarryOns++
	var footer *entity.Message
	for i, m := range oldestFirst(task) {
		c := cardOf(m)
		switch {
		case c.Type == MessageTypeAgentUsage:
			footer = &task.Messages[i]
		case m.CreatedAt.Before(t.Since()):
		case c.Type == messageTypePermission:
			taken.Asked[requestKey(c.RequestID)] = true
		case c.Type == MessageTypeAgentThought:
			taken.Said = append(taken.Said, agentlink.TelemetryReport{Kind: agentTelemetryKindThought, Text: c.Text})
		case c.Type == MessageTypeAgentNotice:
			taken.Said = append(taken.Said, agentlink.TelemetryReport{Kind: agentTelemetryKindNotice, Text: c.Text})
		}
	}
	if footer != nil {
		ps.adoptFooter(ctx, linkID, t, *footer)
	}
	return taken, true, nil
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
//
// An answer the agent was sent is given again when the call did not act on it
// (p.Answered): it was lost with the connection, or the agent would not wait.
func (ps *WorkspaceServer) TakenRequest(ctx context.Context, linkID string, t agentlink.CutTurn, key string, p agentlink.PermissionRequest, wait func(id string)) (id, behavior string) {
	ps.untilCardRead(ctx, t, func() (err error) {
		id, behavior, err = ps.takenRequest(ctx, linkID, t, key, p, wait)
		return err
	})
	return id, behavior
}

// How long after a card could not be read it is read again at first, and how
// long that goes on: past it the agent's request is asked anew.
var (
	cardReadWait = 250 * time.Millisecond
	cardReadMost = 10 * time.Minute
)

func (ps *WorkspaceServer) untilCardRead(ctx context.Context, t agentlink.CutTurn, read func() error) {
	if err := agentlink.UntilRead(ctx, cardReadWait, cardReadMost, read); err != nil {
		zlog.Warn().Err(err).Int64("task_id", t.TaskID).Msg("could not read the cards of a turn taken over")
	}
}

func (ps *WorkspaceServer) takenRequest(ctx context.Context, linkID string, t agentlink.CutTurn, key string, p agentlink.PermissionRequest, wait func(id string)) (id, behavior string, err error) {
	for {
		// Its card may be on its way still.
		ps.awaitPosting(func(c *permissionCall) bool { return c.taskID == t.TaskID })
		m, _, ok, err := ps.lastCard(ctx, t, messageTypePermission, func(c cardMetadata) bool {
			asked, asks := requestMark(c.RequestID), requestMark(p.RequestID)
			return requestKey(c.RequestID) == key && c.asksFor(p) && (asked == asks || asked == "" || asks == "")
		})
		if err != nil || !ok {
			return "", "", err
		}
		call, c, err := ps.cardCall(ctx, t.TaskID, m.ID)
		if call == nil {
			return "", "", err
		}
		if call.end == callOpen {
			defer call.unlock()
			// Its card may say by now what this server has yet to hear of: its
			// task closed, or it was answered at another server.
			now, err := ps.cardNow(ctx, t.TaskID, m.ID)
			if err != nil {
				return "", "", err
			}
			if now.closedByTask() || now.Status != "" && now.Status != "pending" {
				c = now
			}
			if !c.closedByTask() && call.unsavedAnswer(c.AnsweredAt) {
				c.Status, c.Held = "pending", false // an answer from here that nobody has
			}
			id, behavior = ps.takeCall(ctx, linkID, call, c, p, wait)
			return id, behavior, nil
		}
		call.unlock() // answered or closed meanwhile, as its card says by now
	}
}

// takeCall has the link linkID wait for a call, or takes the answer given
// meanwhile, on its card c or kept here. The caller has the call's lock.
func (ps *WorkspaceServer) takeCall(ctx context.Context, linkID string, call *permissionCall, c cardMetadata, p agentlink.PermissionRequest, wait func(id string)) (id, behavior string) {
	taskID, cardID := ps.cardPlace(call)
	given := c.Status
	switch {
	case c.closedByTask():
		call.stopped = c.stopped()
		if call.row != 0 {
			ps.markRow(ctx, call.row, call.refusedRow())
		}
		if ps.updateMessageMetadata != nil && !call.stopped {
			_ = ps.patchMessage(ctx, taskID, cardID, map[string]any{"status": "deny", messageMetadataHeld: nil})
		}
		ps.endCall(call, callAnswered)
		return call.p.RequestID, "deny"
	case c.Status == "pending":
		if call.answer.Behavior != "" {
			if _, saved := ps.sayAnswer(ctx, call, true); saved {
				given = call.answer.Behavior // a no, if its task was closed
				break
			}
			defer func() { _ = ps.giveKept(context.WithoutCancel(ctx), call) }()
		}
		if p.ToolCallRowID != 0 {
			call.row = p.ToolCallRowID
		}
		ps.moveCall(call, linkID)
		wait(call.p.RequestID)
		recovery.Go("mcp: rechecking allow all", func() { ps.recheckAllowAll(context.WithoutCancel(ctx), call) })
		return call.p.RequestID, ""
	case !c.Held && !p.Answered, c.Status == "cancelled":
		ps.endCall(call, callClosed)
		return "", "" // the agent had that answer, or there was none
	}
	ps.endCall(call, callAnswered)
	behavior = "deny" // as a verdict of any other name is taken live
	if verdictFor(given) == "allow" {
		behavior = "allow"
	}
	at := c.AnsweredAt
	if at.IsZero() {
		at = c.HadAt
	}
	if c.Status == "pending" {
		at = call.answeredAt // it was kept here
	}
	v := &unheardVerdict{sessID: linkID, requestID: call.p.RequestID, taskID: taskID, cardID: cardID, row: p.ToolCallRowID, call: call, given: behavior, at: at, card: given, held: true}
	if behavior == "allow" && c.Status != "pending" && !c.Held {
		// Its agent had it once, so closing the task since left the card alone.
		_ = ps.patchMessage(ctx, taskID, cardID, map[string]any{messageMetadataHeld: true})
	}
	behavior, _ = ps.keptFor(ctx, v)
	return call.p.RequestID, behavior
}

// keptFor has an answer read off its card stay kept there until the link's
// agent has it, and is what it comes to now. confirms is whether the link will
// say so: the card of one that does not is let go of now.
func (ps *WorkspaceServer) keptFor(ctx context.Context, v *unheardVerdict) (behavior string, confirms bool) {
	ps.keepUnheard(v)
	behavior, _ = ps.askNow(context.WithoutCancel(ctx), v) // what it comes to is kept, whoever asks
	link, _ := ps.agentLink(v.sessID)
	if _, confirms = link.(confirmingLink); !confirms {
		ps.hears(ctx, v)
	}
	return behavior, confirms
}

// cardNow is what a card says as it is stored, nothing for one that is gone.
func (ps *WorkspaceServer) cardNow(ctx context.Context, taskID, cardID int64) (cardMetadata, error) {
	t, err := ps.getTask(ctx, taskID)
	i := slices.IndexFunc(t.Messages, func(m entity.Message) bool { return m.ID == cardID })
	if err != nil || i < 0 {
		return cardMetadata{}, err
	}
	return cardOf(t.Messages[i]), nil
}

func (ps *WorkspaceServer) moveCall(c *permissionCall, session string) {
	ps.callsMu.Lock()
	defer ps.callsMu.Unlock()
	c.session = session
	c.asks++
}

// cardCall is the call of a card, locked for the caller, and what the card says.
// It may have ended while it was waited for. One this server does not know is
// filed from the card, with no connection waiting; nil when the card is gone or
// cannot be read. The caller ends a call whose card is not pending before it unlocks it.
func (ps *WorkspaceServer) cardCall(ctx context.Context, taskID, cardID int64) (*permissionCall, cardMetadata, error) {
	ps.awaitPosting(func(c *permissionCall) bool { return c.taskID == taskID })
	call, c, filed, err := ps.fileCardCall(ctx, taskID, cardID)
	if call != nil && !filed {
		call.lock(nil)
	}
	return call, c, err
}

// fileCardCall is cardCall before it waits: filed says that the call is new, and
// locked already.
func (ps *WorkspaceServer) fileCardCall(ctx context.Context, taskID, cardID int64) (call *permissionCall, c cardMetadata, filed bool, err error) {
	ps.takingMu.Lock()
	defer ps.takingMu.Unlock()
	// Looked for before the card is read: a call that ended has said so on it.
	if known := ps.callsWhere(func(c *permissionCall) bool { return c.cardID == cardID }); len(known) > 0 {
		return known[0], cardMetadata{Status: "pending"}, false, nil
	}
	t, err := ps.getTask(ctx, taskID)
	if err != nil {
		return nil, cardMetadata{}, false, err
	}
	i := slices.IndexFunc(t.Messages, func(m entity.Message) bool { return m.ID == cardID })
	if i < 0 {
		return nil, cardMetadata{}, false, nil
	}
	c = cardOf(t.Messages[i])
	call = &permissionCall{busy: make(chan struct{}, 1), taskID: taskID, cardID: cardID, p: agentlink.PermissionRequest{
		RequestID: c.RequestID, TaskID: monoflake.ID(taskID).String(),
		ToolName: c.ToolName, Description: c.Description, InputPreview: c.InputPreview, RuleName: c.Description}}
	call.busy <- struct{}{}
	ps.callsMu.Lock()
	defer ps.callsMu.Unlock()
	ps.calls = append(ps.calls, call)
	return call, c, true, nil
}

// pendingCall is cardCall, unlocked, for a card that still waits, else nil.
func (ps *WorkspaceServer) pendingCall(ctx context.Context, taskID, cardID int64) (*permissionCall, error) {
	call, c, err := ps.cardCall(ctx, taskID, cardID)
	if call == nil {
		return nil, err
	}
	defer call.unlock()
	if c.Status != "pending" {
		ps.endCall(call, callClosed)
		return nil, nil
	}
	return call, nil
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

// requestMark is what a native request's id says of what it asks,
// "acp1:<id>.<mark>:", "" in one of an earlier release.
func requestMark(requestID string) string {
	parts := strings.SplitN(requestID, ":", 3)
	if len(parts) < 3 {
		return ""
	}
	_, mark, _ := strings.Cut(parts[1], ".")
	return mark
}

// TakenQuestion finds the card of a question asked in the turn t, taken over
// since, that the agent still waits on; nil for none.
func (ps *WorkspaceServer) TakenQuestion(ctx context.Context, t agentlink.CutTurn, q agentlink.Question) (taken *agentlink.TakenQuestion) {
	ps.untilCardRead(ctx, t, func() (err error) {
		taken, err = ps.takenQuestion(ctx, t, q)
		return err
	})
	return taken
}

func (ps *WorkspaceServer) takenQuestion(ctx context.Context, t agentlink.CutTurn, q agentlink.Question) (*agentlink.TakenQuestion, error) {
	ps.takingMu.Lock()
	defer ps.takingMu.Unlock()
	m, c, ok, err := ps.lastCard(ctx, t, messageTypeElicitation, func(c cardMetadata) bool {
		// Never one another question waits on: two may ask the same.
		return c.Mode == q.Mode && c.Message == q.Message && c.URL == q.URL && sameSchema(c.Schema, q.RequestedSchema) && !ps.awaitsAnswer(c.RequestID)
	})
	if err != nil || !ok {
		return nil, err
	}
	taken := &agentlink.TakenQuestion{MessageID: m.ID, ID: c.RequestID, ExpiresAt: c.ExpiresAt}
	switch {
	case c.TaskClosed != "": // whatever was written on the card since
		if (c.Status != "cancel" || c.Held) && ps.updateMessageMetadata != nil {
			_ = ps.patchMessage(ctx, t.TaskID, m.ID, map[string]any{"status": "cancel", messageMetadataHeld: nil})
		}
		taken.Answer = &agentlink.Answer{Action: "cancel"}
		return taken, nil
	case c.Status == "pending" && time.Now().Before(c.ExpiresAt):
		ps.awaitAnswer(c.RequestID) // an answer from here on waits for AskHuman
		return taken, nil
	case c.Held:
		taken.Answer = &agentlink.Answer{Action: c.Status, Content: c.Content}
		action, confirms := ps.keptFor(ctx, &unheardVerdict{sessID: q.LinkID, requestID: c.RequestID, taskID: t.TaskID, cardID: m.ID, given: c.Status, at: c.AnsweredAt, card: c.Status, held: true})
		if action != c.Status {
			taken.Answer = &agentlink.Answer{Action: action}
		}
		if confirms {
			taken.Answer.ID = c.RequestID
		}
		return taken, nil
	}
	return nil, nil
}

// sameSchema reports whether two forms ask for the same, one of them read back
// from its card.
func sameSchema(card, asked map[string]any) bool {
	a, _ := json.Marshal(card)
	b, _ := json.Marshal(asked)
	return len(card) == 0 && len(asked) == 0 || bytes.Equal(a, b)
}

// awaitAnswer is where the answer to a question arrives, from now on.
func (ps *WorkspaceServer) awaitAnswer(requestID string) chan elicitationResponse {
	ps.elicitationsMu.Lock()
	defer ps.elicitationsMu.Unlock()
	if ps.elicitations == nil {
		ps.elicitations = make(map[string]chan elicitationResponse)
	}
	if ps.elicitations[requestID] == nil {
		ps.elicitations[requestID] = make(chan elicitationResponse, 1)
	}
	return ps.elicitations[requestID]
}

// lastCard is the newest card of a type asked in the turn t that match picks.
func (ps *WorkspaceServer) lastCard(ctx context.Context, t agentlink.CutTurn, messageType string, match func(cardMetadata) bool) (entity.Message, cardMetadata, bool, error) {
	task, err := ps.getTask(ctx, t.TaskID)
	if err != nil {
		return entity.Message{}, cardMetadata{}, false, err
	}
	for _, m := range slices.Backward(oldestFirst(task)) {
		if m.CreatedAt.Before(t.Since()) {
			break
		}
		if c := cardOf(m); c.Type == messageType && match(c) {
			return m, c, true, nil
		}
	}
	return entity.Message{}, cardMetadata{}, false, nil
}

// messageMetadataHeld marks an answer given while its turn was on its way to
// another connection, or written to a client not known to have it, until the
// agent has it.
const messageMetadataHeld = "heldForAgent"

// messageMetadataAnswered is when an answer yet to reach its agent was given.
const messageMetadataAnswered = "answeredAt"

// messageMetadataHad is when the answer the agent has was given: it may be
// given again, and is weighed by its own time. Not messageMetadataAnswered,
// which a failed write of this answer is told apart by (tried).
const messageMetadataHad = "hadAnswerAt"

// messageMetadataClosed is the status that closed a card with its task.
const messageMetadataClosed = "taskClosed"

// messageMetadataExpired marks a permission card closed because nobody waited on
// it any more, a restart having forgotten its request.
const messageMetadataExpired = "expired"

// messageMetadataNative marks a question of a native agent's, whose turn another
// connection can take over. An MCP agent's dies with its session.
const messageMetadataNative = "nativeAgent"

// nativeRequest reports whether a permission request is a native agent's.
func nativeRequest(requestID string) bool { return strings.HasPrefix(requestID, "acp1:") }

// mcpAgentHas reports whether an agent streaming over MCP works on the task,
// which nothing here can stop.
func (ps *WorkspaceServer) mcpAgentHas(taskID int64) bool {
	return slices.ContainsFunc(ps.sessionsOn(taskID), ps.isStreaming)
}

// unhold marks a held answer as handed to the agent, so it is given once.
func (ps *WorkspaceServer) unhold(ctx context.Context, taskID, msgID int64) {
	if ps.updateMessageMetadata == nil {
		return
	}
	if err := ps.updateMessageMetadata(ctx, taskID, msgID, map[string]any{messageMetadataHeld: nil}); err != nil {
		zlog.Warn().Err(err).Int64("task_id", taskID).Int64("message_id", msgID).Msg("could not mark a held answer as given")
	}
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
	now := nowFunc().UTC().Format(time.RFC3339Nano)
	update := map[string]any{MessageMetadataTurnStartedAt: now, messageMetadataTakenOver: now, MessageMetadataSessionEnded: false}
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
	others := false // another link here revises it since
	for _, byKey := range ps.agentUsageMessages {
		_, has := byKey[key]
		others = others || has
	}
	ps.agentUsageMessagesMu.Unlock()
	if others {
		return
	}
	ps.agentTelemetryMessagesMu.Lock()
	delete(ps.agentTelemetryMessages, key)
	ps.agentTelemetryMessagesMu.Unlock()
}

// messageMetadataMoved is the turn a server handed on as it went away or let
// the account go, as turnMark names it: on the turn's footer, for whoever finds
// that nobody took the turn over.
const messageMetadataMoved = "movedTurn"

// messageMetadataTakenOver is when a turn was taken over whose footer had
// ended: a note from before is on how it was lost then.
const messageMetadataTakenOver = "takenOverAt"

// turnMark names a turn as its holder has it: carried on or taken over, it is
// another.
func turnMark(t agentlink.CutTurn) string { return fmt.Sprintf("%s.%d", t.Token(), t.CarryOns) }

// TurnMoves records that the turn t is cut off by its server going away, or
// letting the account go. Called before LeaveTurn, which lets go of the footer.
func (ps *WorkspaceServer) TurnMoves(ctx context.Context, t agentlink.CutTurn) {
	ps.agentTelemetryMessagesMu.RLock()
	footer, known := ps.agentTelemetryMessages[agentTelemetryMessageKey(t.TaskID, agentTelemetryKindUsage)]
	ps.agentTelemetryMessagesMu.RUnlock()
	if !known || ps.updateMessageMetadata == nil {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, sessionEndedUpdateTimeout)
	defer cancel()
	if err := ps.updateMessageMetadata(ctx, t.TaskID, footer, map[string]any{messageMetadataMoved: turnMark(t)}); err != nil {
		zlog.Warn().Err(err).Int64("task_id", t.TaskID).Msg("could not record that a turn moves to another server")
	}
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
		return agentlink.TurnUnread
	case !marked, !now.StartedAt.Equal(t.StartedAt): // over, or replaced by a later turn
		return agentlink.TurnOver
	case !t.Held(now):
		return agentlink.TurnOthers
	}
	return agentlink.TurnMine
}

// EndAgentTurn marks the turn t ended, and reports whether its end is the
// caller's to post: false only when another took the turn, since a mark that
// is gone (the person's Stop) or cannot be read must not cost the answer.
// marked is whether the mark was there, and this ended it.
func (ps *WorkspaceServer) EndAgentTurn(ctx context.Context, t agentlink.CutTurn) (ours, marked bool) {
	if ps.agentSessions == nil {
		return true, false
	}
	ended, err := ps.agentSessions.EndTurn(ctx, t)
	if err != nil {
		zlog.Warn().Err(err).Int64("task_id", t.TaskID).Msg("could not mark the task's agent turn ended")
		return true, false
	}
	return ended || ps.HolderOfTurn(ctx, t) != agentlink.TurnOthers, ended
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
		// A turn's start is its message's time as a queue keeps it.
		// One a Stop held is the person's to send.
		if m.Sender == "agent" || m.NotDelivered || !m.CreatedAt.Truncate(time.Microsecond).After(after) || m.CreatedAt.After(until) {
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
		written = append(written, agentlink.Message{ID: m.ID, Text: text, At: m.CreatedAt, Attachments: ps.linkAttachments(taskID, m.Attachments)})
	}
	return written, nil
}

// CloseLeftTurns closes the marked turns nobody here runs or is to carry on:
// their agent never came back, or their task moved on without it. One whose
// task is still ongoing keeps its mark, for its agent to carry on some day.
func (ps *WorkspaceServer) CloseLeftTurns(ctx context.Context) {
	if ps.agentSessions == nil {
		return
	}
	marked, err := ps.agentSessions.MarkedTurns(ctx)
	if err != nil {
		zlog.Warn().Err(err).Msg("could not list the turns left running")
	}
	here := map[int64]bool{}
	for _, l := range ps.agentLinks() {
		if info := ps.reportedAgent(l.ID()); info != nil && info.Name != "" {
			here[ps.agentSessions.AgentID(info.Name)] = true
		}
	}
	for _, m := range marked {
		if _, held := ps.linkHolding(m.Turn.TaskID); held {
			continue
		}
		task, err := ps.getTask(ctx, m.Turn.TaskID)
		if err != nil {
			continue
		}
		waits := task.Status == "ongoing" && task.Assignee == "agent"
		if waits && here[m.AgentID] || ps.HolderOfTurn(ctx, m.Turn) != agentlink.TurnMine {
			continue
		}
		ps.CloseCutTurn(ctx, m.Turn, true)
		if waits {
			continue
		}
		if _, ended := ps.EndAgentTurn(ctx, m.Turn); ended && task.Assignee == "agent" {
			ps.tellTurnLost(ctx, m, task)
		}
	}
}

// The notes posted for a turn nobody took over in a task its agent had closed or
// blocked: no carry-on finishes what it was saying. A server that was killed
// records nothing, so its turns get noteTurnCut.
const (
	noteTurnMoved     = "⚠️ The agent stopped: AgentRQ moved to another server, and this turn was cut off. Reply to have it go on."
	noteTurnRestarted = "⚠️ The agent stopped: AgentRQ restarted, and this turn was cut off. Reply to have it go on."
	noteTurnCut       = "⚠️ The agent stopped: its connection to AgentRQ was lost, and this turn was cut off. Reply to have it go on."
)

// lostTurnNote is what the task is still to be told of its cut turn t, "" for
// nothing: it has a note from the turn on why the agent stopped. An ended footer
// alone is no such word, as CloseCutTurn and a message skipped behind the turn
// end it too; nor is a note from before the turn was taken over.
func (ps *WorkspaceServer) lostTurnNote(t agentlink.CutTurn, task entity.Task) string {
	moved, ended, noted, since := false, false, time.Time{}, t.Since()
	for _, m := range oldestFirst(task) {
		if c := cardOf(m); c.Type == MessageTypeAgentUsage {
			moved = moved || c.MovedTurn == turnMark(t)
			ended = c.TurnStartedAt == ""
			if c.TakenOverAt.After(since) {
				since = c.TakenOverAt
			}
		}
		if m.Sender == "agent" && m.CreatedAt.After(noted) && strings.HasPrefix(m.Text, agentlink.NotePrefix+"stopped") {
			noted = m.CreatedAt
		}
	}
	switch {
	case moved && ps.routed:
		return noteTurnMoved
	case moved:
		return noteTurnRestarted
	case ended && !noted.Before(since):
		return ""
	}
	return noteTurnCut
}

// tellTurnLost says that a turn of the task was cut off, unless the task says
// so already, or somebody took it from its agent: they ended it.
func (ps *WorkspaceServer) tellTurnLost(ctx context.Context, m agentlink.MarkedTurn, t entity.Task) {
	if t.Status == "notstarted" {
		return // it is offered whole again
	}
	note := ps.lostTurnNote(m.Turn, t)
	if note == "" {
		return
	}
	if closing, _ := ps.takenBy(ctx, t.ID); closing != 0 {
		return
	}
	ctx = entity.WithTaskAgent(ctx, entity.TaskAgent{ID: m.AgentID})
	if _, err := ps.reply(ctx, monoflake.ID(t.ID).String(), note, nil, nil); err != nil {
		zlog.Warn().Err(err).Int64("task_id", t.ID).Msg("could not say that a turn was cut off")
	}
}

// turnMoves reports whether a task's turn is marked as running and no link
// here runs it, or one is still being told it: what it waits on is on its way,
// or may be.
func (ps *WorkspaceServer) turnMoves(ctx context.Context, taskID int64) (bool, error) {
	_, moves, err := ps.movingTurn(ctx, taskID)
	return moves, err
}

// movingTurn is turnMoves, and the turn.
func (ps *WorkspaceServer) movingTurn(ctx context.Context, taskID int64) (agentlink.CutTurn, bool, error) {
	if ps.agentSessions == nil || taskID == 0 {
		return agentlink.CutTurn{}, false, nil
	}
	if l, held := ps.linkHolding(taskID); held {
		r, ok := l.(interface{ Replays(taskID int64) bool })
		if !ok || !r.Replays(taskID) {
			return agentlink.CutTurn{}, false, nil
		}
	}
	t, marked, err := ps.agentSessions.Turn(ctx, taskID)
	return t, marked && err == nil, err
}

// pendingQuestion is a task's question still waiting for an answer.
func (ps *WorkspaceServer) pendingQuestion(ctx context.Context, taskID int64, requestID string) (int64, cardMetadata, bool, error) {
	t, err := ps.getTask(ctx, taskID)
	if err != nil {
		return 0, cardMetadata{}, false, err
	}
	for _, m := range t.Messages {
		if c := cardOf(m); c.Type == messageTypeElicitation && c.RequestID == requestID && c.Status == "pending" {
			return m.ID, c, true, nil
		}
	}
	return 0, cardMetadata{}, false, nil
}

// movingCall is the call of a card this server never saw, which waits in a task
// whose turn is on its way here: the answer is then kept on the card for
// whoever takes the turn over. match picks the card the verdict v is for.
//
// Only in cluster mode: without it, a turn no link here runs may well be
// running on another server, which would never read the answer off the card.
func (ps *WorkspaceServer) movingCall(ctx context.Context, v entity.PermissionVerdict, match func(entity.Message, cardMetadata) bool) (*permissionCall, error) {
	if !ps.routed {
		return nil, errExpired(v)
	}
	moves, err := ps.turnMoves(ctx, v.TaskID)
	if err != nil {
		return nil, fmt.Errorf("could not read the turn of a verdict: %w", err)
	}
	if !moves {
		return nil, errExpired(v)
	}
	t, err := ps.getTask(ctx, v.TaskID)
	if err != nil {
		return nil, fmt.Errorf("could not read the card of a verdict: %w", err)
	}
	for _, m := range slices.Backward(oldestFirst(t)) {
		if c := cardOf(m); c.Type == messageTypePermission && nativeRequest(c.RequestID) && match(m, c) {
			call, err := ps.pendingCall(ctx, v.TaskID, m.ID)
			if err != nil {
				return nil, fmt.Errorf("could not read the card of a verdict: %w", err)
			}
			if call != nil {
				return call, nil
			}
		}
	}
	return nil, errExpired(v)
}

// HoldElicitationAnswer keeps the answer to a question nobody here waits on, on
// its card, for whoever takes over the turn that asked it. False when the
// turn is not on its way, or the card no longer waits, and ErrQuestionLeft when
// this closed it, as nobody waits on it anywhere. Outside cluster mode no
// answer is kept, as the agent may wait on another server, which would not read
// it: a question that still waits is ErrNotHeld. Any other error is a database
// that did not say or keep it, and the question waits on.
func (ps *WorkspaceServer) HoldElicitationAnswer(ctx context.Context, taskID int64, requestID, action string, content map[string]any) (bool, error) {
	if ps.updateMessageMetadata == nil {
		return false, nil
	}
	if ps.routed {
		moves, err := ps.turnMoves(ctx, taskID)
		if err != nil {
			return false, err
		}
		if !moves {
			return false, ps.closeLeftQuestion(ctx, taskID, requestID)
		}
	}
	ps.takingMu.Lock()
	defer ps.takingMu.Unlock()
	switch err := ps.RespondToElicitation(ctx, requestID, action, content); {
	case err == nil:
		return true, nil // its turn was taken over a moment ago
	case errors.Is(err, ErrAnsweredBefore):
		return false, err
	}
	msgID, c, ok, err := ps.pendingQuestion(ctx, taskID, requestID)
	if err != nil {
		return false, err
	}
	if !ok || time.Now().After(c.ExpiresAt) {
		return false, nil
	}
	if !ps.routed {
		return false, ErrNotHeld
	}
	if !c.Native {
		return false, nil
	}
	update := map[string]any{"status": action, messageMetadataHeld: true, messageMetadataAnswered: time.Now()}
	if content != nil {
		update["content"] = content
	}
	err = ps.updateMessageMetadata(entity.WithAnswer(ctx, entity.GetPerson(ctx)), taskID, msgID, update)
	if !written(err) {
		return false, err
	}
	return err == nil, nil
}

// closeLeftQuestion closes an MCP agent's question that nobody waits on, its
// server having ended, for an answer to it: left pending it would ask the person
// for good. Only in cluster mode, where every answer reaches the server that
// holds the question.
func (ps *WorkspaceServer) closeLeftQuestion(ctx context.Context, taskID int64, requestID string) error {
	msgID, c, ok, err := ps.pendingQuestion(ctx, taskID, requestID)
	if err != nil || !ok || c.Native || ps.awaitsAnswer(requestID) {
		return err
	}
	switch err := ps.patchMessage(ctx, taskID, msgID, map[string]any{"status": "cancel"}); {
	case err == nil:
		return ErrQuestionLeft
	case !written(err):
		return err
	}
	return nil
}

// CloseCutTurn closes what a cut turn left for the next one to take over, when
// that is not coming: its cards, which nobody waits on any more, and with
// ended the footer, which would hold the composer once an agent is back.
func (ps *WorkspaceServer) CloseCutTurn(ctx context.Context, t agentlink.CutTurn, ended bool) {
	ps.awaitPosting(func(c *permissionCall) bool { return c.taskID == t.TaskID })
	// Read before the cards: an answer that arrives meanwhile is still listed.
	kept := ps.unheardWhere(func(v *unheardVerdict) bool { return v.taskID == t.TaskID })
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
	var refused []agentlink.ToolCall
	for _, m := range oldestFirst(task) {
		c := cardOf(m)
		switch {
		case c.Type == MessageTypeAgentUsage:
			footer, marked = m.ID, c.TurnStartedAt != ""
		case m.CreatedAt.Before(t.Since()):
		case c.Held && slices.ContainsFunc(kept, func(v *unheardVerdict) bool { return v.cardID == m.ID }):
		case c.Held: // nobody comes for it
			if !permits(c.Status) {
				update(m.ID, map[string]any{messageMetadataHeld: nil})
				break
			}
			if c.Type == messageTypeElicitation {
				update(m.ID, map[string]any{"status": "cancel", messageMetadataHeld: nil})
				break
			}
			update(m.ID, map[string]any{"status": "cancelled", messageMetadataHeld: nil})
			ps.closeLeftRow(ctx, t.TaskID, m.ID, "allowed", "cancelled")
		// Refused by the close, and perhaps by a server that runs its turn and
		// is yet to say so: no cancel of this one's is to take that over.
		case c.Type == messageTypePermission && c.Status == "deny" && c.TaskClosed != "":
			refused = append(refused, agentlink.ToolCall{ToolName: c.ToolName, Description: c.Description, InputPreview: c.InputPreview})
		case c.Status != "pending":
		case c.Type == messageTypePermission && nativeRequest(c.RequestID): // an MCP agent waits on its own
			asked = true
			if call, _ := ps.pendingCall(ctx, t.TaskID, m.ID); call != nil {
				ps.closeCall(ctx, call)
			}
		case c.Type == messageTypeElicitation && !ps.awaitsAnswer(c.RequestID):
			update(m.ID, map[string]any{"status": "cancel"})
		}
	}
	if ended && marked { // only a native agent's turn marks it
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
				status := "cancelled"
				if slices.ContainsFunc(refused, c.Records) {
					status = "denied"
				}
				ps.SetToolCallStatus(ctx, c.Row, status, "")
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
