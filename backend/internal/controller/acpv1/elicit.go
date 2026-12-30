// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package acpv1

import (
	"context"
	"encoding/json"
	"strconv"

	"github.com/agentrq/agentrq/backend/internal/controller/agentlink"
)

// createElicitation puts the agent's question to the human. A question tied to
// a session with a task goes to that task; one asked before any task existed
// — a login's device code — gets a task of its own, as the gateway does, so it
// shows up as an active task rather than nowhere.
func (e *engineV1) createElicitation(ctx context.Context, params json.RawMessage) (any, *rpcError) {
	var req createElicitationRequest
	if err := json.Unmarshal(params, &req); err != nil {
		return nil, &rpcError{Code: codeInvalidParams, Message: "the question could not be read"}
	}
	// AgentRQ advertised form and url; the spec answers any other mode
	// -32602.
	if req.Mode != "form" && req.Mode != "url" {
		return nil, &rpcError{Code: codeInvalidParams, Message: "elicitation mode " + strconv.Quote(req.Mode) + " was not advertised"}
	}
	// A url question registers before its task is made, so a second one
	// reusing an open id is refused without leaving a task behind.
	if req.Mode == "url" && req.ElicitationID != "" {
		var stop context.CancelCauseFunc
		ctx, stop = context.WithCancelCause(ctx)
		defer stop(nil)
		e.mu.Lock()
		_, open := e.urlQuestions[req.ElicitationID]
		if !open {
			e.urlQuestions[req.ElicitationID] = stop
		}
		e.mu.Unlock()
		if open {
			return nil, &rpcError{Code: codeInvalidParams, Message: "elicitation " + strconv.Quote(req.ElicitationID) + " is already open"}
		}
		defer func() {
			e.mu.Lock()
			delete(e.urlQuestions, req.ElicitationID)
			e.mu.Unlock()
		}()
	}
	cancel := createElicitationResponse{Action: "cancel"}
	// A closed account's person is asked nothing, and no task is made for it.
	if e.ws.AccountClosed() {
		return cancel, nil
	}
	question := agentlink.Question{Mode: req.Mode, Message: req.Message, RequestedSchema: req.RequestedSchema, URL: req.URL, Reaches: e.c.reaches, LinkID: e.linkID}
	var taskID int64
	s := e.sessionByID(req.SessionID)
	if s == nil && req.SessionID == "" {
		s = e.promptedSession(req.RequestID)
	}
	if s != nil {
		taskID = e.taskOf(s)
		if e.stoppedReplay(ctx, s) {
			return cancel, nil
		}
		if turn := e.turnOf(s); turn != nil && isReplayed(ctx) {
			question.Card = e.ws.TakenQuestion(ctx, *turn, question)
			if question.Card == nil && e.stoppedReplay(ctx, s) { // stopped while it was looked for
				return cancel, nil
			}
		}
	}
	if c := question.Card; c != nil && c.Answer != nil {
		return e.elicited(*c.Answer), nil
	}
	if taskID == 0 {
		id, err := e.ws.CreateHumanTask(ctx, req.Message, req.Message)
		if err != nil {
			return cancel, nil
		}
		taskID = id
	}
	// A completion notice ends the wait with agentlink.ErrQuestionCompleted,
	// and AskHuman answers it as accepted.
	ctx, done := e.waiting(ctx, taskID)
	defer done()
	ans, err := e.ws.AskHuman(ctx, taskID, question)
	if err != nil {
		return cancel, nil
	}
	return e.elicited(ans), nil
}

// elicited is a person's answer to a question, which the workspace may take
// back until the agent's side has it.
func (e *engineV1) elicited(ans agentlink.Answer) any {
	if ans.ID == "" {
		return elicited(ans)
	}
	return standing{
		shut:   func() bool { return ans.Action == "accept" && e.ws.AccountClosed() },
		result: elicited(ans),
		now: func(ctx context.Context) any {
			action, ok := e.ws.AnswerNow(ctx, e.linkID, ans.ID)
			if !ok && ans.Action == "accept" && e.ws.AccountClosed() {
				action, ok = "cancel", true
			}
			if ok && action != ans.Action {
				return createElicitationResponse{Action: action}
			}
			return elicited(ans)
		},
		had:  func() { e.ws.AgentHasAnswer(context.WithoutCancel(e.ctx), e.linkID, ans.ID) },
		left: func() { e.ws.AgentLeftRequest(context.WithoutCancel(e.ctx), e.linkID, ans.ID) },
	}
}

// elicited is a person's answer as the agent is told it.
func elicited(ans agentlink.Answer) createElicitationResponse {
	out := createElicitationResponse{Action: ans.Action}
	if ans.Action == "accept" {
		out.Content = ans.Content
	}
	return out
}

// completeElicitation closes a url question the agent no longer waits on — a
// login it finished by itself while the card was still open.
func (e *engineV1) completeElicitation(params json.RawMessage) {
	var n completeElicitationNotification
	if json.Unmarshal(params, &n) != nil {
		return
	}
	e.mu.Lock()
	stop := e.urlQuestions[n.ElicitationID]
	e.mu.Unlock()
	if stop != nil {
		stop(agentlink.ErrQuestionCompleted)
	}
}
