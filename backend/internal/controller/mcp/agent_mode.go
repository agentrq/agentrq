// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"context"
	"slices"

	"github.com/agentrq/agentrq/backend/audit"
	"github.com/mustafaturan/monoflake"
	zlog "github.com/rs/zerolog/log"

	"github.com/agentrq/agentrq/backend/internal/controller/agentlink"
	"github.com/agentrq/agentrq/backend/internal/service/eventbus"
)

const (
	ErrModeSelectUnsupported err = "the connected agent does not offer a choice of mode"
	ErrModeNotOffered        err = "the connected agent does not offer that mode"
	ErrModeSetNotDelivered   err = "the connected agent could not be reached"
)

// HandleAgentMode keeps the modes a session offers, and tells the workspace's
// pages when they changed.
func (ps *WorkspaceServer) HandleAgentMode(_ context.Context, sessionID string, p agentlink.ModeReport) {
	snapshot := agentlink.ModeSnapshot{SessionID: p.SessionID, CurrentMode: p.CurrentMode, Modes: p.Modes}
	ps.agentModeMu.Lock()
	previous, had := ps.agentMode[sessionID]
	changed := !had || !sameAgentMode(previous, snapshot)
	ps.agentMode[sessionID] = snapshot
	pruneAgentMode(ps.agentMode, ps.liveSessionIDs())
	ps.agentModeMu.Unlock()
	if changed {
		ps.publishAgentMode(snapshot)
	}
}

func sameAgentMode(a, b agentlink.ModeSnapshot) bool {
	return a.CurrentMode == b.CurrentMode && slices.Equal(a.Modes, b.Modes)
}

// publishAgentMode sends agent.mode with every agent's own modes. A report
// that withdraws its offer publishes what another live session offers.
func (ps *WorkspaceServer) publishAgentMode(reported agentlink.ModeSnapshot) {
	published := reported
	if len(published.Modes) == 0 {
		published = agentlink.ModeSnapshot{}
		if snapshot := ps.AgentMode(); snapshot != nil {
			published = *snapshot
		}
	}
	payload := modePayload(published)
	payload["workspaceId"] = monoflake.ID(ps.workspaceID).String()
	payload["agents"] = ps.agentsPayload()
	ps.bus.Publish(ps.workspaceID, ps.userID, eventbus.Event{Type: "agent.mode", Payload: payload})
}

func modePayload(s agentlink.ModeSnapshot) map[string]any {
	modes := s.Modes
	if modes == nil {
		modes = []agentlink.Mode{}
	}
	return map[string]any{"currentMode": s.CurrentMode, "modes": modes}
}

// AgentMode is what the first live session offering modes offers, nil when
// none does.
func (ps *WorkspaceServer) AgentMode() *agentlink.ModeSnapshot {
	ps.agentModeMu.RLock()
	defer ps.agentModeMu.RUnlock()
	_, snapshot := pickAgentModeSession(ps.agentMode, ps.streamingSessionIDs())
	return snapshot
}

func pickAgentModeSession(snapshots map[string]agentlink.ModeSnapshot, live []string) (string, *agentlink.ModeSnapshot) {
	for _, id := range live {
		if snapshot, ok := snapshots[id]; ok && len(snapshot.Modes) > 0 {
			return id, &snapshot
		}
	}
	return "", nil
}

// SetAgentMode asks the named agent, else the first one offering modes, to
// switch its session to modeID, one of the modes it offers.
func (ps *WorkspaceServer) SetAgentMode(ctx context.Context, agent, modeID string) error {
	live := ps.agentSessionIDs(agent)
	ps.agentModeMu.RLock()
	sessID, snapshot := pickAgentModeSession(ps.agentMode, live)
	ps.agentModeMu.RUnlock()
	if snapshot == nil {
		return ErrModeSelectUnsupported
	}
	if !slices.ContainsFunc(snapshot.Modes, func(m agentlink.Mode) bool { return m.ID == modeID }) {
		return ErrModeNotOffered
	}
	link, ok := ps.agentLink(sessID)
	if !ok || !link.SetMode(ctx, snapshot.SessionID, modeID) {
		return ErrModeSetNotDelivered
	}
	ps.auditAgentOption(ctx, audit.AgentModeSet, sessID).Str("mode", modeID).Msg("agent mode switched")
	zlog.Info().
		Int64("workspace_id", ps.workspaceID).
		Str("session_id", sessID).
		Str("mode", modeID).
		Msg("asked the connected agent to switch mode")
	return nil
}

func pruneAgentMode(snapshots map[string]agentlink.ModeSnapshot, live []string) {
	if len(live) == 0 {
		return
	}
	keep := make(map[string]bool, len(live))
	for _, id := range live {
		keep[id] = true
	}
	for id := range snapshots {
		if !keep[id] {
			delete(snapshots, id)
		}
	}
}
