// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Package mcp provides a dynamic per-workspace MCP server manager.
package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/agentrq/agentrq/backend/internal/controller/agentlink"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/service/recovery"
)

// Manager holds a registry of per-workspace MCP servers.
type Manager struct {
	mu      sync.RWMutex
	servers map[int64]*WorkspaceServer
	newFn   func(workspaceID int64, userID string) *WorkspaceServer

	routed bool        // see SetRouted
	away   func() bool // see SetAway
	// telling is the servers let go that still have their agents to tell.
	telling []<-chan struct{}

	// up is servers again, read without mu: that is held while a server is
	// built, which reads the database.
	up sync.Map

	openStreams  atomic.Int64
	looks        looks
	stopping     chan struct{} // closed by CloseQuestions
	stoppingOnce sync.Once
}

// looks are the pollers' looks for a task on every server, one removed since
// included: each holds underWay while it looks, and none begins once stopped.
type looks struct {
	// paused is whether none is to be offered now: nil, never.
	paused   func() bool
	underWay sync.RWMutex
	stopped  atomic.Bool
}

func NewManager(newFn func(workspaceID int64, userID string) *WorkspaceServer) *Manager {
	return &Manager{
		servers: make(map[int64]*WorkspaceServer),
		newFn:   newFn,

		stopping: make(chan struct{}),
	}
}

// UpdateMetadata tells a workspace's running server what the workspace is
// called now. One built later reads it.
func (m *Manager) UpdateMetadata(workspaceID int64, name, description, icon string) {
	m.mu.RLock()
	srv := m.servers[workspaceID]
	m.mu.RUnlock()
	if srv != nil {
		srv.UpdateMetadata(name, description, icon)
	}
}

func closed(told <-chan struct{}) bool {
	select {
	case <-told:
		return true
	default:
		return false
	}
}

// SetRouted says that every answer reaches the server holding its request, as
// cluster mode does. Called before the first workspace server is made.
func (m *Manager) SetRouted() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.routed = true
}

// SetPaused has the pollers offer no task while paused says so: maintenance
// mode refuses the agent that takes one. Called before the first workspace
// server is made.
func (m *Manager) SetPaused(paused func() bool) { m.looks.paused = paused }

// SetAway hands the manager cluster mode's word on whether this instance has
// lost the database and does not serve its accounts yet (see letGo).
func (m *Manager) SetAway(away func() bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.away = away
}

func (m *Manager) isAway() bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.away != nil && m.away()
}

// tellWait is how long a shutdown waits for agents to be told what servers let
// go forget.
var tellWait = 5 * time.Second

// CloseQuestions closes every question an agent here is waiting on, and
// refuses new ones, as the server shuts down. Left waiting, they would hold
// the drain to its deadline and stay pending, for an agent that is gone.
func (m *Manager) CloseQuestions() {
	m.stoppingOnce.Do(func() { close(m.stopping) })
	// Their streams are closed next: an agent of a server let go is told first.
	m.mu.RLock()
	telling := slices.Clone(m.telling)
	m.mu.RUnlock()
	late := time.After(tellWait)
	for _, told := range telling {
		select {
		case <-told:
		case <-late:
			return
		}
	}
}

// StopPolling stops every server here from looking for tasks and pinging, and
// returns once the looks under way are done, as the server shuts down.
func (m *Manager) StopPolling() {
	// First, so that Get closes a server made after those here are read.
	m.looks.stopped.Store(true)
	for _, srv := range m.all() {
		srv.Close()
	}
	m.looks.underWay.Lock()
	defer m.looks.underWay.Unlock()
}

// Get returns an existing server or creates one lazily.
func (m *Manager) Get(workspaceID int64, userID string) *WorkspaceServer {
	m.mu.RLock()
	srv, ok := m.servers[workspaceID]
	m.mu.RUnlock()
	if ok && srv.serves(userID) {
		return srv
	}

	// left is the server of the account a move took the workspace from.
	var left *WorkspaceServer
	m.mu.Lock()
	defer func() {
		m.mu.Unlock()
		if left != nil {
			left.end()
		}
	}()
	// double-check after acquiring write lock
	if srv, ok = m.servers[workspaceID]; ok {
		if srv.serves(userID) {
			return srv
		}
		left = srv
	}
	srv = m.newFn(workspaceID, userID)
	if srv != nil {
		srv.stopping = m.stopping
		srv.openStreams = &m.openStreams
		srv.looks = &m.looks
		srv.cardHeld = m.cardHeld
		srv.routed = m.routed
		srv.dbAway = m.isAway
		if m.looks.stopped.Load() {
			srv.Close()
		}
	}
	m.servers[workspaceID] = srv
	m.up.Store(workspaceID, srv)
	return srv
}

// serves reports whether ps works for the account userID; none to run works
// for any.
func (ps *WorkspaceServer) serves(userID string) bool {
	return ps == nil || ps.userID == userID
}

// Running is the workspace's server if one is up, nil otherwise: unlike Get it
// reads nothing, and waits for no server being built.
func (m *Manager) Running(workspaceID int64) *WorkspaceServer {
	srv, _ := m.up.Load(workspaceID)
	running, _ := srv.(*WorkspaceServer)
	return running
}

// cardHeld reports whether a server here has the request that waits on a card. A
// task moved to another workspace takes its cards there, and leaves their
// requests with the server that was asked.
func (m *Manager) cardHeld(cardID int64) bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, srv := range m.servers {
		if srv != nil && len(srv.callsWhere(func(c *permissionCall) bool { return c.cardID == cardID })) > 0 {
			return true
		}
	}
	return false
}

// HoldsCard reports whether a request or a question here still waits on a card,
// or an answer to one is kept for its agent.
func (m *Manager) HoldsCard(cardID int64) bool {
	return m.cardHeld(cardID) || slices.ContainsFunc(m.all(), func(srv *WorkspaceServer) bool {
		return len(srv.questionsWhere(func(q askedQuestion) bool { return q.cardID == cardID })) > 0 ||
			len(srv.unheardWhere(func(v *unheardVerdict) bool { return v.cardID == cardID })) > 0
	})
}

// RefuseCardRequest refuses the request, or cancels the question, that waits on
// a card, when the card, by its metadata, was closed because its task was
// closed or moved. On whichever server here holds it: a moved task leaves what
// it waits on with the server that was asked.
func (m *Manager) RefuseCardRequest(ctx context.Context, cardID int64, metadata []byte) {
	var card cardMetadata
	if json.Unmarshal(metadata, &card) != nil {
		return
	}
	if card.TaskClosed != "" {
		for _, srv := range m.all() {
			srv.refuseUnheardOn(ctx, cardID, card.Status)
		}
	}
	switch {
	case card.Type == messageTypeElicitation && card.TaskClosed != "":
		for _, srv := range m.all() {
			for _, id := range srv.questionsWhere(func(q askedQuestion) bool { return q.cardID == cardID }) {
				srv.endQuestion(id, card.TaskClosed)
			}
		}
	case card.closedByTask():
		m.refuse(ctx, card.stopped(), func(c *permissionCall) bool { return c.cardID == cardID })
	}
}

// RefuseTaskRequests refuses every request, and cancels every question, that
// waits on a task, as the task was deleted.
func (m *Manager) RefuseTaskRequests(ctx context.Context, taskID int64) {
	m.cancelQuestions(func(q askedQuestion) bool { return q.taskID == taskID })
	m.refuse(ctx, false, func(c *permissionCall) bool { return c.taskID == taskID })
}

// all is the servers here. Read before they are told anything: what they tell
// an agent may take long.
func (m *Manager) all() []*WorkspaceServer {
	m.mu.RLock()
	defer m.mu.RUnlock()
	servers := make([]*WorkspaceServer, 0, len(m.servers))
	for _, srv := range m.servers {
		if srv != nil {
			servers = append(servers, srv)
		}
	}
	return servers
}

// refuse refuses the calls that which picks, stopped ones as refuseIfOpen has
// it.
func (m *Manager) refuse(ctx context.Context, stopped bool, which func(*permissionCall) bool) {
	for _, srv := range m.all() {
		srv.refuse(ctx, stopped, which)
	}
}

func (ps *WorkspaceServer) refuse(ctx context.Context, stopped bool, which func(*permissionCall) bool) {
	for _, call := range ps.callsWhere(which) {
		ps.refuseIfOpen(ctx, call, stopped)
	}
}

// cancelQuestions answers "cancel" to the waiting questions that which picks.
func (m *Manager) cancelQuestions(which func(askedQuestion) bool) {
	for _, srv := range m.all() {
		srv.cancelQuestions(which)
	}
}

func (ps *WorkspaceServer) cancelQuestions(which func(askedQuestion) bool) {
	for _, requestID := range ps.questionsWhere(which) {
		// An error is a question answered or given up meanwhile.
		_ = ps.RespondToElicitation(context.Background(), requestID, "cancel", nil)
	}
}

// Remove tears down a workspace's MCP server, stopping its background goroutines.
func (m *Manager) Remove(workspaceID int64) {
	if srv := m.take(workspaceID); srv != nil {
		srv.Close() // stop StartPing/StartPoller so they don't leak
	}
}

func (m *Manager) take(workspaceID int64) *WorkspaceServer {
	m.mu.Lock()
	defer m.mu.Unlock()
	srv := m.servers[workspaceID]
	delete(m.servers, workspaceID)
	m.up.Delete(workspaceID)
	return srv
}

// Delete is Remove for a workspace that was deleted, and its tasks with it:
// nobody can answer what waits here any more, so its agent is told no. Not for
// one that only got a new id, whose cards wait for its agent to come back.
func (m *Manager) Delete(workspaceID int64) {
	if srv := m.take(workspaceID); srv != nil {
		srv.end()
	}
}

// end closes a server whose workspace is its account's no more, as Delete says.
func (ps *WorkspaceServer) end() {
	// Before the close, which tells an agent to ask again.
	ps.cancelQuestions(func(askedQuestion) bool { return true })
	ps.Close()
	recovery.Go("mcp: refusing for a deleted workspace", func() {
		ps.refuse(context.Background(), false, func(*permissionCall) bool { return true })
	})
}

// Accounts are the user ids that own a server here.
func (m *Manager) Accounts() []string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	seen := map[string]struct{}{}
	var out []string
	for _, srv := range m.servers {
		if srv == nil {
			continue
		}
		if _, ok := seen[srv.userID]; !ok {
			seen[srv.userID] = struct{}{}
			out = append(out, srv.userID)
		}
	}
	return out
}

// RemoveAccount tears down every server of the workspaces userID owns, as
// Remove does one, and returns how many it removed.
func (m *Manager) RemoveAccount(userID string) int {
	removed := m.takeAccount(userID)
	for _, srv := range removed {
		srv.Close()
	}
	return len(removed)
}

// LetGoAccount is RemoveAccount for an account this instance serves no longer:
// a server left here would poll and offer its tasks. With the database away
// each first tells its agents what it forgets (letGo), in the background. After
// a move the next server does: what is sent here races the stream being cut.
func (m *Manager) LetGoAccount(userID string) int {
	if !m.isAway() {
		return m.RemoveAccount(userID)
	}
	removed := m.takeAccount(userID)
	for _, srv := range removed {
		if told := srv.letGo(); told != nil {
			m.mu.Lock()
			m.telling = append(slices.DeleteFunc(m.telling, closed), told)
			m.mu.Unlock()
		}
	}
	return len(removed)
}

// takeAccount takes the servers of an account out of the manager.
func (m *Manager) takeAccount(userID string) []*WorkspaceServer {
	m.mu.Lock()
	var removed []*WorkspaceServer
	for id, srv := range m.servers {
		if srv != nil && srv.userID == userID {
			removed = append(removed, srv)
			delete(m.servers, id)
			m.up.Delete(id)
		}
	}
	m.mu.Unlock()
	return removed
}

// IsAgentConnected returns true if any agent is currently connected to the workspace server.
func (m *Manager) IsAgentConnected(workspaceID int64) bool {
	m.mu.RLock()
	srv, ok := m.servers[workspaceID]
	m.mu.RUnlock()
	if !ok {
		return false
	}
	return srv.IsAgentConnected()
}

// ConnectionCount includes requests still open after their server leaves the registry.
func (m *Manager) ConnectionCount() int {
	return int(m.openStreams.Load())
}

// SendPermissionVerdict dispatches a permission request verdict to the appropriate WorkspaceServer.
func (m *Manager) SendPermissionVerdict(ctx context.Context, workspaceID int64, userID string, v entity.PermissionVerdict) error {
	m.mu.RLock()
	srv, ok := m.servers[workspaceID]
	m.mu.RUnlock()
	if !ok {
		// If the server isn't running or loaded, try loading it using Get
		srv = m.Get(workspaceID, userID)
	}
	if srv == nil {
		return fmt.Errorf("mcp manager: workspace server %d not found or couldn't be loaded", workspaceID)
	}
	return srv.SendPermissionVerdict(ctx, v)
}

// AllowOutstandingRequests allows what a task is waiting on, once allow-all
// is turned on for it, on the workspace's server if this instance runs one:
// a request is waited on only where it was asked.
func (m *Manager) AllowOutstandingRequests(ctx context.Context, workspaceID, taskID int64) int {
	m.mu.RLock()
	srv, ok := m.servers[workspaceID]
	m.mu.RUnlock()
	if !ok || srv == nil {
		return 0
	}
	return srv.AllowOutstandingRequests(ctx, taskID)
}

// RecheckRequests looks again at what waits as a task's status changed, on the
// workspace's server if this instance runs one.
func (m *Manager) RecheckRequests(ctx context.Context, workspaceID int64) {
	m.mu.RLock()
	srv := m.servers[workspaceID]
	m.mu.RUnlock()
	if srv != nil {
		srv.RecheckRequests(ctx)
	}
}

// TaskGoing notes a task about to be deleted from the workspace or moved out of
// it, on the workspace's server if this instance runs one.
func (m *Manager) TaskGoing(workspaceID int64, t entity.Task) {
	m.mu.RLock()
	srv := m.servers[workspaceID]
	m.mu.RUnlock()
	if srv != nil {
		srv.TaskGoing(t)
	}
}

// EndTurn ends the agent's turn on a task a person took from it. As Stop, it
// makes the server if there is none yet: after a restart a turn is on record
// with nobody connected, and left there it would be handed back.
func (m *Manager) EndTurn(ctx context.Context, workspaceID int64, userID string, taskID int64) {
	if srv := m.Get(workspaceID, userID); srv != nil {
		srv.EndTakenTurn(ctx, taskID)
	}
}

// EndMovedTurn ends the turn on a task moved out of the workspace, and has its
// agent let go of it. True for an agent that cannot be stopped, and may still
// be on it.
func (m *Manager) EndMovedTurn(ctx context.Context, workspaceID int64, userID string, taskID int64) bool {
	srv := m.Get(workspaceID, userID)
	if srv == nil {
		return false
	}
	out := srv.endMoved(ctx, taskID)
	srv.ReleaseTask(ctx, taskID)
	return !out.Stopped && !out.NothingRunning && srv.IsAgentConnected()
}

// EndWorkspaceTurns is EndTurn for every task of an archived workspace.
func (m *Manager) EndWorkspaceTurns(ctx context.Context, workspaceID int64, userID string) {
	if srv := m.Get(workspaceID, userID); srv != nil {
		srv.EndWorkspaceTurns(ctx)
	}
}

// SupportsStop reports whether anything connected to the workspace can be asked
// to stop a task. False for a workspace with no server running: there is
// nothing connected to it, so there is nothing to ask.
func (m *Manager) SupportsStop(workspaceID int64) bool {
	m.mu.RLock()
	srv, ok := m.servers[workspaceID]
	m.mu.RUnlock()
	if !ok || srv == nil {
		return false
	}
	return srv.SupportsStop()
}

// EndsTurns reports whether every agent connected to the workspace ends each
// turn with the usage footer; false with no server running.
func (m *Manager) EndsTurns(workspaceID int64) bool {
	m.mu.RLock()
	srv, ok := m.servers[workspaceID]
	m.mu.RUnlock()
	if !ok || srv == nil {
		return false
	}
	return srv.EndsTurns()
}

// AgentModels reports the models the workspace's connected agent offers, or nil
// when there is no server running for it or nothing has reported any.
func (m *Manager) AgentModels(workspaceID int64) *agentlink.ModelsSnapshot {
	m.mu.RLock()
	srv, ok := m.servers[workspaceID]
	m.mu.RUnlock()
	if !ok || srv == nil {
		return nil
	}
	return srv.AgentModels()
}

// AgentEffort reports the reasoning levels the workspace's connected agent
// offers, or nil when there is no server running for it or nothing offers any.
func (m *Manager) AgentEffort(workspaceID int64) *agentlink.EffortSnapshot {
	m.mu.RLock()
	srv, ok := m.servers[workspaceID]
	m.mu.RUnlock()
	if !ok || srv == nil {
		return nil
	}
	return srv.AgentEffort()
}

// AgentDraft reports the answer the workspace's agent is writing for a task,
// or nil when there is no server running for it or no turn is writing one.
func (m *Manager) AgentDraft(workspaceID, taskID int64) *agentlink.DraftSnapshot {
	m.mu.RLock()
	srv, ok := m.servers[workspaceID]
	m.mu.RUnlock()
	if !ok || srv == nil {
		return nil
	}
	return srv.AgentDraft(taskID)
}

// AgentCommands reports the slash commands the workspace's connected agent
// offers, or nil when there is no server running for it or nothing has reported
// any.
func (m *Manager) AgentCommands(workspaceID int64) *agentlink.CommandsSnapshot {
	m.mu.RLock()
	srv, ok := m.servers[workspaceID]
	m.mu.RUnlock()
	if !ok || srv == nil {
		return nil
	}
	return srv.AgentCommands()
}

// AgentClient reports what is attached to the workspace, or nil when there is
// no server running for it or nothing has connected.
func (m *Manager) AgentClient(workspaceID int64) *agentlink.ClientInfo {
	m.mu.RLock()
	srv, ok := m.servers[workspaceID]
	m.mu.RUnlock()
	if !ok || srv == nil {
		return nil
	}
	return srv.AgentClient()
}

// IsAgentConnectedAs reports whether an agent attached to the workspace is the
// one named, as a launch names it.
func (m *Manager) IsAgentConnectedAs(workspaceID int64, agent string) bool {
	for _, a := range m.Agents(workspaceID) {
		if a.Agent == agent {
			return true
		}
	}
	return false
}

// MachineSessionOf is WorkspaceServer.MachineSessionOf.
func (m *Manager) MachineSessionOf(workspaceID int64, agent string) int64 {
	m.mu.RLock()
	srv := m.servers[workspaceID]
	m.mu.RUnlock()
	if srv == nil {
		return 0
	}
	return srv.MachineSessionOf(agent)
}

// HasRoomFor is WorkspaceServer.HasRoomFor; a workspace with no server has room.
func (m *Manager) HasRoomFor(ctx context.Context, workspaceID int64, userID string, taskID int64) bool {
	srv := m.Get(workspaceID, userID)
	return srv == nil || srv.HasRoomFor(ctx, taskID)
}

// HoldTask is WorkspaceServer.HoldTask.
func (m *Manager) HoldTask(workspaceID int64, userID string, taskID int64) (release func()) {
	srv := m.Get(workspaceID, userID)
	if srv == nil {
		return func() {}
	}
	return srv.HoldTask(taskID)
}

// OfferNextTask is WorkspaceServer.OfferNextTask.
func (m *Manager) OfferNextTask(ctx context.Context, workspaceID int64, userID string) {
	if srv := m.Get(workspaceID, userID); srv != nil {
		srv.OfferNextTask(ctx)
	}
}

// CloseMovedTurn closes what a turn between two connections left open on a
// task moved from one workspace to another, nil for none. One an agent is
// still on is its own to end.
func (m *Manager) CloseMovedTurn(ctx context.Context, from, to int64, userID string, t *agentlink.CutTurn) {
	if t == nil {
		return
	}
	left, now := m.Get(from, userID), m.Get(to, userID)
	if now == nil || left != nil && left.RunsTask(t.TaskID) {
		return
	}
	now.CloseCutTurn(ctx, *t, true)
}

// Agents lists every agent attached to the workspace, none when no server
// runs for it.
func (m *Manager) Agents(workspaceID int64) []agentlink.AgentState {
	m.mu.RLock()
	srv, ok := m.servers[workspaceID]
	m.mu.RUnlock()
	if !ok || srv == nil {
		return nil
	}
	return srv.Agents()
}

// AgentTaskBody is a task's body as the workspace's agent is handed it: see
// WorkspaceServer.AgentTaskBody.
func (m *Manager) AgentTaskBody(ctx context.Context, workspaceID int64, userID string, taskID, agentNoteID int64, body string) string {
	srv := m.Get(workspaceID, userID)
	if srv == nil {
		return body
	}
	return srv.AgentTaskBody(ctx, taskID, agentNoteID, body)
}

// SendChannelNotification forwards a channel notification to the appropriate WorkspaceServer.
func (m *Manager) SendChannelNotification(ctx context.Context, workspaceID int64, userID string, taskID int64, content string, attachments ...entity.Attachment) {
	m.mu.RLock()
	srv, ok := m.servers[workspaceID]
	m.mu.RUnlock()
	if !ok {
		srv = m.Get(workspaceID, userID)
	}
	if srv != nil {
		srv.SendChannelNotification(ctx, taskID, content, attachments...)
	}
}
