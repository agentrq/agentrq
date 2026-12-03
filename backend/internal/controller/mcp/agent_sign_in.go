// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"context"
	"errors"
	"net/url"
	"time"

	"github.com/agentrq/agentrq/backend/internal/controller/agentlink"
	"github.com/agentrq/agentrq/backend/internal/service/eventbus"
	"github.com/mustafaturan/monoflake"
)

// signInRequiredNote is the metadata type of the note a turn ends with when
// the agent needs a sign-in AgentRQ cannot run: the page offers Sign in on it.
const signInRequiredNote = "sign_in_required"

// PostSignInRequired ends a turn the agent refused for want of a sign-in with
// a note naming the agent, so the page can offer its sign-in methods.
func (ps *WorkspaceServer) PostSignInRequired(ctx context.Context, linkID string, taskID int64, text, agent string) (int64, error) {
	if ps.isArchived() {
		return 0, ErrWorkspaceArchived
	}
	return ps.reply(ps.linkTaskAgentContext(ctx, linkID), monoflake.ID(taskID).String(), text, nil,
		map[string]any{"type": signInRequiredNote, "agent": agent})
}

// AskToSignIn shows a link the agent asked the human to sign in at, before
// any task existed, on the workspace, and waits for Done or Cancel. A second
// one replaces the first, which is cancelled: the page shows one.
func (ps *WorkspaceServer) AskToSignIn(ctx context.Context, q agentlink.Question) (agentlink.Answer, error) {
	if q.Mode != "url" || q.Message == "" || !webLink(q.URL) {
		return agentlink.Answer{}, ErrBadQuestion
	}
	timeout := questionTimeout(q.Timeout)
	req := &agentlink.SignInRequest{
		RequestID: monoflake.ID(ps.idgen.NextID()).String(),
		Message:   q.Message,
		URL:       q.URL,
		ExpiresAt: time.Now().Add(timeout).UTC().Truncate(time.Second),
	}
	// Answered the way an elicit card is, so one route closes either.
	ch := make(chan elicitationResponse, 1)
	ps.elicitationsMu.Lock()
	if ps.elicitations == nil {
		ps.elicitations = make(map[string]chan elicitationResponse)
	}
	ps.elicitations[req.RequestID] = ch
	ps.elicitationsMu.Unlock()

	ps.signInMu.Lock()
	prev := ps.signIn
	ps.signIn = req
	ps.signInMu.Unlock()
	if prev != nil {
		_ = ps.RespondToElicitation(prev.RequestID, "cancel", nil)
	}
	ps.publishAgentSignIn(req)
	defer func() {
		ps.elicitationsMu.Lock()
		delete(ps.elicitations, req.RequestID)
		ps.elicitationsMu.Unlock()
		ps.signInMu.Lock()
		current := ps.signIn == req
		if current {
			ps.signIn = nil
		}
		ps.signInMu.Unlock()
		if current {
			ps.publishAgentSignIn(nil)
		}
	}()

	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case resp := <-ch:
		return agentlink.Answer{Action: resp.Action}, nil
	case <-timer.C:
		return agentlink.Answer{Action: "cancel"}, nil
	case <-ctx.Done():
		// The agent finished the sign-in by itself, or stopped waiting.
		if errors.Is(context.Cause(ctx), agentlink.ErrQuestionCompleted) {
			return agentlink.Answer{Action: "accept"}, nil
		}
		return agentlink.Answer{}, errAskCancelled
	}
}

// webLink is a link the page may open: http or https, with a host. The agent
// wrote it, and a javascript: or file: link would run in the page or reach
// the person's own machine.
func webLink(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && (u.Scheme == "https" || u.Scheme == "http") && u.Host != ""
}

// AgentSignIn is the sign-in shown on the workspace, nil for none.
func (ps *WorkspaceServer) AgentSignIn() *agentlink.SignInRequest {
	ps.signInMu.Lock()
	defer ps.signInMu.Unlock()
	return ps.signIn
}

// publishAgentSignIn tells every open page the workspace's sign-in, null once
// it is answered or gone, in the shape the workspace payload carries.
func (ps *WorkspaceServer) publishAgentSignIn(req *agentlink.SignInRequest) {
	ps.bus.Publish(ps.workspaceID, ps.userID, eventbus.Event{
		Type: "agent.signIn",
		Payload: map[string]any{
			"workspaceId": monoflake.ID(ps.workspaceID).String(),
			"signIn":      agentSignInPayload(req),
		},
	})
}

// agentSignInPayload is a sign-in as the workspace payload carries it, nil
// for none.
func agentSignInPayload(req *agentlink.SignInRequest) map[string]any {
	if req == nil {
		return nil
	}
	return map[string]any{
		"requestId": req.RequestID,
		"message":   req.Message,
		"url":       req.URL,
		"expiresAt": req.ExpiresAt.Format(time.RFC3339),
	}
}
