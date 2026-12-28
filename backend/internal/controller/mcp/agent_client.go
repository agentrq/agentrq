// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"context"
	"slices"
	"strings"

	"github.com/mustafaturan/monoflake"
	zlog "github.com/rs/zerolog/log"

	"github.com/agentrq/agentrq/backend/internal/controller/agentlink"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"

	"github.com/agentrq/agentrq/backend/internal/service/eventbus"
	svclog "github.com/agentrq/agentrq/backend/internal/service/log"
	"github.com/agentrq/agentrq/backend/internal/service/mcp"
)

// HandleAgentIdentity records which agent a native link says it is driving.
//
// Keyed by the link, deliberately, and *not* by the payload's session_id — the
// trap agent_commands.go documents at length. The two are different
// namespaces: the link is this server's connection to the gateway, while
// session_id is the gateway's own ACP session with the agent behind it.
//
// A nameless report is ignored rather than recorded. The name is the entire
// point of it, and an empty one would replace a perfectly good name with
// nothing.
func (ps *WorkspaceServer) HandleAgentIdentity(ctx context.Context, sessionID string, p agentlink.IdentityReport) {
	name := strings.TrimSpace(p.Name)
	if name == "" {
		zlog.Debug().Str("session_id", svclog.Mark(sessionID)).Msg("ignoring an agent notification that named nobody")
		return
	}

	ps.agentIdentitiesMu.Lock()
	agent := strings.TrimSpace(p.Agent)
	if agent == "" {
		agent = name
	}
	info := agentlink.ClientInfo{
		Agent:   agent,
		Name:    name,
		Title:   strings.TrimSpace(p.Title),
		Version: strings.TrimSpace(p.Version),
	}
	changed := ps.agentIdentities[sessionID] != info
	ps.agentIdentities[sessionID] = info
	// Same housekeeping as the commands next door: nothing else drops these, so
	// a long-lived workspace whose gateway reconnects repeatedly would collect
	// one entry per session for the life of the process.
	pruneAgentIdentities(ps.agentIdentities, ps.liveSessionIDs())
	ps.agentIdentitiesMu.Unlock()

	zlog.Debug().Str("session_id", svclog.Mark(sessionID)).Str("agent", name).Msg("recorded the agent behind the gateway")
	if changed {
		ps.publishAgents()
	}
}

// reportedAgent returns what a session said it was driving, if anything.
func (ps *WorkspaceServer) reportedAgent(sessionID string) *agentlink.ClientInfo {
	ps.agentIdentitiesMu.RLock()
	defer ps.agentIdentitiesMu.RUnlock()
	if info, ok := ps.agentIdentities[sessionID]; ok {
		return &info
	}
	return nil
}

// AgentClient reports what is attached to this workspace, or nil when nothing
// is.
//
// The first session that named itself wins. More than one client can attach to
// a workspace, but the interface has one line to say what is connected, and the
// session order the server reports is at least stable between two calls — the
// same reason pickAgentCommands iterates the live list rather than a map.
//
// An MCP session that no longer holds a stream is passed over. Sessions linger
// after their stream drops, so without this the workspace would keep naming an
// agent that left, beside an "agent offline" indicator.
//
// An MCP session is named by its handshake. Native links come after every MCP
// session, and are named only by what they reported: a link has no handshake
// of its own to fall back on.
func (ps *WorkspaceServer) AgentClient() *agentlink.ClientInfo {
	_, info := ps.agentSession(0)
	return info
}

// cliClientName is what agentrq-ws, the workspace's command-line client, calls
// itself in its handshake. An agent runs it to act for itself, so it is never
// an agent, and what it does on a task is the task's agent's.
const cliClientName = "agentrq-ws"

// isCLI reports whether a client is agentrq-ws.
func isCLI(info *agentlink.ClientInfo) bool {
	return info != nil && info.Name == cliClientName
}

// agentSession is the first attached session running the agent agentID
// names, in AgentClient's order, and what it names; any agent's for 0, and ""
// and nil when there is none.
func (ps *WorkspaceServer) agentSession(agentID int64) (string, *agentlink.ClientInfo) {
	if ps.mcpServer != nil {
		for sess := range ps.mcpServer.Sessions() {
			if !ps.isStreaming(sess.ID()) {
				continue
			}
			if info := clientInfoFrom(sess.InitializeParams()); info != nil && !isCLI(info) && ps.runsAgent(info, agentID) {
				return sess.ID(), info
			}
		}
	}
	for _, id := range ps.linkIDs() {
		if agent := ps.reportedAgent(id); agent != nil && ps.runsAgent(agent, agentID) {
			return id, agent
		}
	}
	return "", nil
}

// Agents lists every agent attached to this workspace, one per session that
// named itself, in AgentClient's order: MCP sessions holding a stream, then
// native links. Several can run at once, each its own agent, so a reader that
// needs to know which are here, and not only the first, reads this. Each
// carries what its own session offered, where AgentModels and the like pick
// one session's for the whole workspace.
func (ps *WorkspaceServer) Agents() []agentlink.AgentState {
	var agents []agentlink.AgentState
	if ps.mcpServer != nil {
		for sess := range ps.mcpServer.Sessions() {
			if !ps.isStreaming(sess.ID()) {
				continue
			}
			if info := clientInfoFrom(sess.InitializeParams()); info != nil {
				agents = append(agents, ps.agentState(sess.ID(), *info))
			}
		}
	}
	for _, id := range ps.linkIDs() {
		if agent := ps.reportedAgent(id); agent != nil {
			agents = append(agents, ps.agentState(id, *agent))
		}
	}
	return agents
}

// agentState is one session's agent with what that session last offered.
func (ps *WorkspaceServer) agentState(sessionID string, info agentlink.ClientInfo) agentlink.AgentState {
	st := agentlink.AgentState{ClientInfo: info}
	ps.agentModelsMu.RLock()
	if s, ok := ps.agentModels[sessionID]; ok && len(s.Models) > 0 {
		st.Models = &s
	}
	ps.agentModelsMu.RUnlock()
	ps.agentEffortMu.RLock()
	if s, ok := ps.agentEffort[sessionID]; ok && len(s.Efforts) > 0 {
		st.Effort = &s
	}
	ps.agentEffortMu.RUnlock()
	ps.agentModeMu.RLock()
	if s, ok := ps.agentMode[sessionID]; ok && len(s.Modes) > 0 {
		st.Mode = &s
	}
	ps.agentModeMu.RUnlock()
	ps.agentCommandsMu.RLock()
	if s, ok := ps.agentCommands[sessionID]; ok && len(s.Commands) > 0 {
		st.Commands = &s
	}
	ps.agentCommandsMu.RUnlock()
	return st
}

// agentSessionIDs lists the live sessions a model or effort switch may reach:
// every one, or with an agent named the native links running it. Only a link
// offers models or reasoning levels, so only a link is named.
func (ps *WorkspaceServer) agentSessionIDs(agent string) []string {
	live := ps.streamingSessionIDs()
	if agent == "" {
		return live
	}
	return slices.DeleteFunc(live, func(id string) bool {
		reported := ps.reportedAgent(id)
		return reported == nil || reported.Agent != agent
	})
}

// publishAgents tells the open pages which agents are attached, when one
// arrives, leaves or names itself. A change to what one offers goes out on
// agent.models, agent.effort or agent.commands, each carrying the same list.
// It also carries the workspace's supportsStop and endsTurns, which change
// only as agents arrive and leave: a page loaded earlier would otherwise keep
// the answers its last load fetched.
func (ps *WorkspaceServer) publishAgents() {
	ps.bus.Publish(ps.workspaceID, ps.userID, eventbus.Event{
		Type: "agent.agents",
		Payload: map[string]any{
			"agents":       ps.agentsPayload(),
			"supportsStop": ps.SupportsStop(),
			"endsTurns":    ps.EndsTurns(),
			"workspaceId":  monoflake.ID(ps.workspaceID).String(),
		},
	})
}

// agentsPayload is Agents as a page reads it: the workspace payload's agents
// list.
func (ps *WorkspaceServer) agentsPayload() []map[string]any {
	agents := []map[string]any{}
	for _, a := range ps.Agents() {
		entry := map[string]any{"agent": a.Agent, "name": a.Name, "title": a.Title, "version": a.Version}
		if a.Models != nil {
			entry["models"] = modelsPayload(*a.Models)
		}
		if a.Effort != nil {
			entry["effort"] = effortPayload(*a.Effort)
		}
		if a.Mode != nil {
			entry["mode"] = modePayload(*a.Mode)
		}
		if a.Commands != nil {
			entry["commands"] = map[string]any{"commands": a.Commands.Commands}
		}
		agents = append(agents, entry)
	}
	return agents
}

// callingAgent names the agent behind a tool call, and the model it last said
// it was running, for the task history to record.
//
// The same precedence as AgentClient, but for the calling session only: a
// status change belongs to whoever made it, not to whichever agent happens to
// be listed first.
func (ps *WorkspaceServer) callingAgent(req *mcp.CallToolRequest) entity.TaskAgent {
	if req == nil || req.Session == nil {
		return entity.TaskAgent{}
	}
	return ps.sessionAgent(req.Session.ID(), clientInfoFrom(req.Session.InitializeParams()))
}

// callerInfo is the agent behind a tool call: what its session reported, else
// what its client named itself in the handshake.
func (ps *WorkspaceServer) callerInfo(req *mcp.CallToolRequest) *agentlink.ClientInfo {
	if req == nil || req.Session == nil {
		return nil
	}
	if reported := ps.reportedAgent(req.Session.ID()); reported != nil {
		return reported
	}
	if info := clientInfoFrom(req.Session.InitializeParams()); !isCLI(info) {
		return info
	}
	return nil
}

// readerOf is callerInfo, or the native agent whose tools the session is for.
func (ps *WorkspaceServer) readerOf(req *mcp.CallToolRequest) *agentlink.ClientInfo {
	if req != nil && req.Session != nil {
		if l := ps.linkOf(req.Session.ID()); l != nil {
			return ps.reportedAgent(l.ID())
		}
	}
	return ps.callerInfo(req)
}

// sessionAgent names the agent behind one session, and the model and
// reasoning level it last said it was running: what a native link reported, else an MCP client's own name.
// info is nil for a native link, which has no handshake.
func (ps *WorkspaceServer) sessionAgent(id string, info *agentlink.ClientInfo) entity.TaskAgent {
	var agent entity.TaskAgent
	if reported := ps.reportedAgent(id); reported != nil {
		agent.Name = reported.Name
	} else if info != nil {
		agent.Name = info.Name
	}
	if agent.Name == "" {
		return agent
	}

	ps.agentModelsMu.RLock()
	snapshot, ok := ps.agentModels[id]
	ps.agentModelsMu.RUnlock()
	if ok {
		agent.Model = snapshot.CurrentModelName()
	}
	ps.agentEffortMu.RLock()
	effort, ok := ps.agentEffort[id]
	ps.agentEffortMu.RUnlock()
	if ok {
		agent.Effort = effort.CurrentEffortName()
	}
	return agent
}

// withTaskAgent attaches the calling agent, registered, for a status change or
// a reply on the task to record. A call from agentrq-ws is the task's agent's.
func (ps *WorkspaceServer) withTaskAgent(ctx context.Context, req *mcp.CallToolRequest, taskID int64) context.Context {
	if req != nil && req.Session != nil && isCLI(clientInfoFrom(req.Session.InitializeParams())) {
		if agent, ok := ps.taskOwnAgent(ctx, taskID); ok {
			return entity.WithTaskAgent(ctx, agent)
		}
		return ctx
	}
	agent := ps.callingAgent(req)
	if agent.Name == "" || ps.registerTaskAgent == nil {
		return ctx
	}
	return entity.WithTaskAgent(ctx, ps.registerTaskAgent(ctx, agent))
}

// atWork says which task the calling agent is on, so that what it makes is work
// of the same people's. It names no agent: a new task's history has none.
func (ps *WorkspaceServer) atWork(ctx context.Context, req *mcp.CallToolRequest) context.Context {
	var agentID int64
	if name := launchName(ps.callerInfo(req)); name != "" && ps.agentSessions != nil {
		agentID = ps.agentSessions.AgentID(name)
	}
	// agentrq-ws acts for the agent at work here, whoever its token is of.
	if req != nil && req.Session != nil && isCLI(clientInfoFrom(req.Session.InitializeParams())) {
		ctx = entity.WithoutClientOf(ctx)
	}
	sessID := sessionIDOf(req)
	on := ps.placeOf(sessID).taskID
	// Agents of one name share an id, so another's task is not taken for this
	// session's.
	if on != 0 && agentID != 0 && ps.attachedElsewhere(sessID, agentID) {
		agentID = 0
	}
	return entity.WithAgentAt(ctx, ps.workspaceID, on, agentID)
}

// taskOwnAgent is the agent a task names: the attached session running it,
// with the model and level it runs now, else the agent, model and level the
// task records. false when the task names none, or cannot be read.
func (ps *WorkspaceServer) taskOwnAgent(ctx context.Context, taskID int64) (entity.TaskAgent, bool) {
	if ps.getTask == nil {
		return entity.TaskAgent{}, false
	}
	t, err := ps.getTask(ctx, taskID)
	if err != nil || t.ChosenAgentID == 0 {
		return entity.TaskAgent{}, false
	}
	if id, info := ps.agentSession(t.ChosenAgentID); info != nil && ps.registerTaskAgent != nil {
		return ps.registerTaskAgent(ctx, ps.sessionAgent(id, info)), true
	}
	return entity.TaskAgent{ID: t.ChosenAgentID, ModelID: t.ChosenModelID, EffortID: t.ChosenEffortID}, true
}

// linkTaskAgentContext attributes work done for a link to the agent behind
// it, as withTaskAgent does for an MCP tool call.
func (ps *WorkspaceServer) linkTaskAgentContext(ctx context.Context, linkID string) context.Context {
	agent := ps.sessionAgent(linkID, nil)
	if agent.Name == "" || ps.registerTaskAgent == nil {
		return ctx
	}
	return entity.WithTaskAgent(ctx, ps.registerTaskAgent(ctx, agent))
}

// clientInfoFrom reads a client's identity out of the initialize handshake.
//
// This is the handshake SEP-2575 eventually replaces with per-request metadata,
// which is why the telemetry path deliberately does not read it. It is still
// the right source here: this server is pinned below that revision for as long
// as it needs to push notifications, and the question being asked — "what is
// attached to this workspace" — is about the session rather than about any one
// request. When the handshake goes, this reads whatever replaces it; until
// then, a request-scoped identity would answer a different question.
func clientInfoFrom(p *mcp.InitializeParams) *agentlink.ClientInfo {
	if p == nil || p.ClientInfo == nil {
		return nil
	}
	name := strings.TrimSpace(p.ClientInfo.Name)
	if name == "" {
		return nil
	}
	return &agentlink.ClientInfo{Agent: name, Name: name, Version: strings.TrimSpace(p.ClientInfo.Version)}
}

// pruneAgentIdentities drops what sessions that have gone away reported.
//
// No live sessions at all means the server is between connections rather than
// that every entry is stale, so nothing is dropped there — the same reasoning
// pruneAgentCommands records, and the same reason: an early call can observe
// the map before its own session is visible.
//
// The caller must hold the write lock.
func pruneAgentIdentities(identities map[string]agentlink.ClientInfo, live []string) {
	if len(live) == 0 {
		return
	}

	keep := make(map[string]bool, len(live))
	for _, id := range live {
		keep[id] = true
	}
	for id := range identities {
		if !keep[id] {
			delete(identities, id)
		}
	}
}
