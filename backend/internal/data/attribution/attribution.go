// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Package attribution carries who made a request down to the rows that
// record it: the person who is signed in, or the workspace whose agent asked
// and that agent's registered ids. It imports nothing of ours, so the repository can read it without
// knowing the controllers' entities, whose context helpers set it.
package attribution

import "context"

type key int

const (
	workspaceKey key = iota
	agentKey
	personKey
	answerKey
	agentPersonKey
	agentAtKey
	clientOfKey
)

// Agent is the registered agent behind a request: the ids of its row, of the
// model it was running and of its reasoning effort. Zero is none.
type Agent struct {
	ID       int64
	ModelID  int64
	EffortID int64
}

// WithWorkspace says which workspace's agent made the request.
func WithWorkspace(ctx context.Context, workspaceID int64) context.Context {
	return context.WithValue(ctx, workspaceKey, workspaceID)
}

// Workspace is the workspace WithWorkspace attached, or 0.
func Workspace(ctx context.Context) int64 {
	if ctx == nil {
		return 0
	}
	id, _ := ctx.Value(workspaceKey).(int64)
	return id
}

// WithAgent says which registered agent made the request.
func WithAgent(ctx context.Context, a Agent) context.Context {
	return context.WithValue(ctx, agentKey, a)
}

// AgentOf is the agent WithAgent attached, or the zero value.
func AgentOf(ctx context.Context) Agent {
	if ctx == nil {
		return Agent{}
	}
	a, _ := ctx.Value(agentKey).(Agent)
	return a
}

// WithPerson says which signed-in person made the request. Only an entry
// point that read it from the session sets it, never from what was sent.
func WithPerson(ctx context.Context, personID int64) context.Context {
	return context.WithValue(ctx, personKey, personID)
}

// Person is the person WithPerson attached, or 0: also for what a workspace's
// agent does under their request, which stays the agent's.
func Person(ctx context.Context) int64 {
	if ctx == nil || Workspace(ctx) != 0 {
		return 0
	}
	id, _ := ctx.Value(personKey).(int64)
	return id
}

// WithAnswer says that what is written under ctx is personID's answer to a
// card; 0 is an answer no person gave, as allow-all's. It is named apart from
// the request's person: an answer kept for an agent is written again on that
// agent's own connection.
func WithAnswer(ctx context.Context, personID int64) context.Context {
	return context.WithValue(WithPerson(ctx, personID), answerKey, personID)
}

// Answer is whether WithAnswer marked ctx, and who answered.
func Answer(ctx context.Context) (personID int64, is bool) {
	if ctx == nil {
		return 0, false
	}
	personID, is = ctx.Value(answerKey).(int64)
	return personID, is
}

// WithAgentPerson says whose agent makes the request, as its token names them.
// What it writes stays the agent's, but is work of that person's.
func WithAgentPerson(ctx context.Context, personID int64) context.Context {
	return context.WithValue(ctx, agentPersonKey, personID)
}

// WorkOf is whose work the request's writes are: the person's whose agent
// asked, or the signed-in one's; 0 when neither is known.
func WorkOf(ctx context.Context) int64 {
	if ctx == nil {
		return 0
	}
	if id, _ := ctx.Value(agentPersonKey).(int64); id != 0 {
		return id
	}
	return Person(ctx)
}

// WithClientOf says that the request comes from the own client of the account's
// person: on no task of the workspace's, it works for them.
func WithClientOf(ctx context.Context, personID int64) context.Context {
	return context.WithValue(ctx, clientOfKey, personID)
}

// ClientOf is the person WithClientOf attached, or 0.
func ClientOf(ctx context.Context) int64 {
	if ctx == nil {
		return 0
	}
	id, _ := ctx.Value(clientOfKey).(int64)
	return id
}

// At is where the agent that asked is at work: its workspace, the task its
// session is on and its registered id, 0 for what is not known.
type At struct{ WorkspaceID, TaskID, AgentID int64 }

// WithAt says where the agent that asked is at work. It tells whose work its
// writes are, and changes nothing about who they are put down to.
func WithAt(ctx context.Context, at At) context.Context {
	return context.WithValue(ctx, agentAtKey, at)
}

// AtOf is where the agent that asked is at work, no more than its workspace
// when only WithWorkspace was called, or the zero value for no agent.
func AtOf(ctx context.Context) At {
	if ctx == nil {
		return At{}
	}
	if at, ok := ctx.Value(agentAtKey).(At); ok {
		return at
	}
	return At{WorkspaceID: Workspace(ctx)}
}
