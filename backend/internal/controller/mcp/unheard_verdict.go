// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"context"
	"slices"

	"github.com/agentrq/agentrq/backend/internal/controller/agentlink"
	"github.com/agentrq/agentrq/backend/internal/service/mcp"
)

// maxUnheardVerdicts is how many a workspace keeps, for clients that never
// come back.
const maxUnheardVerdicts = 100

// unheardVerdict is an answer written to an MCP client that is not known to
// have it: a write to a dead connection succeeds too. It is written again as
// the session's next stream opens.
type unheardVerdict struct {
	sessID   string
	taskID   int64
	p        agentlink.PermissionRequest
	behavior string

	// Under confirmingMu: where it was written last.
	sess   *mcp.ServerSession
	stream uint64
}

// tellVerdict gives the connection waiting for a call its answer, and has an
// MCP client asked whether it has it.
func (ps *WorkspaceServer) tellVerdict(ctx context.Context, sessID string, call *permissionCall, behavior string) bool {
	sess := ps.mcpSession(sessID)
	if _, native := ps.agentLink(sessID); native || sess == nil || ps.waiting == nil {
		return ps.deliverVerdict(ctx, sessID, call.p, behavior)
	}
	taskID, _ := ps.cardPlace(call)
	v := &unheardVerdict{sessID: sessID, taskID: taskID, p: call.p, behavior: behavior, sess: sess, stream: sess.PushStream()}
	// Listed before it is written, or a stream opening meanwhile misses it.
	ps.confirmingMu.Lock()
	ps.unheard = append(ps.unheard, v)
	ps.unheard = ps.unheard[max(0, len(ps.unheard)-maxUnheardVerdicts):]
	ps.confirmingMu.Unlock()
	if !ps.deliverVerdict(ctx, sessID, call.p, behavior) {
		ps.forgetVerdicts(func(o *unheardVerdict) bool { return o == v }) // its call keeps it
		return false
	}
	ps.confirm(sess, sent{stream: v.stream, verdict: v})
	return true
}

// tellUnheard writes the answers a session's streams before this one may have
// lost.
func (ps *WorkspaceServer) tellUnheard(ctx context.Context, sessID string) {
	sess := ps.mcpSession(sessID)
	if sess == nil {
		return
	}
	stream := sess.PushStream()
	ps.confirmingMu.Lock()
	var lost []*unheardVerdict
	for _, v := range ps.unheard {
		if v.sessID == sessID && (v.sess != sess || v.stream != stream) {
			v.sess, v.stream = sess, stream
			lost = append(lost, v)
		}
	}
	ps.confirmingMu.Unlock()
	for _, v := range lost {
		if ps.isUnheard(v) && ps.deliverVerdict(ctx, sessID, v.p, v.behavior) {
			ps.confirm(sess, sent{stream: stream, verdict: v})
		}
	}
}

func (ps *WorkspaceServer) isUnheard(v *unheardVerdict) bool {
	ps.confirmingMu.Lock()
	defer ps.confirmingMu.Unlock()
	return slices.Contains(ps.unheard, v)
}

// forgetVerdicts has the answers that which picks written no more: the client
// has them, or their request is closed.
func (ps *WorkspaceServer) forgetVerdicts(which func(*unheardVerdict) bool) {
	ps.confirmingMu.Lock()
	defer ps.confirmingMu.Unlock()
	ps.unheard = slices.DeleteFunc(ps.unheard, which)
}

// mcpSession is the MCP session with an id, or nil.
func (ps *WorkspaceServer) mcpSession(sessID string) *mcp.ServerSession {
	if ps.mcpServer == nil {
		return nil
	}
	for sess := range ps.mcpServer.Sessions() {
		if sess.ID() == sessID {
			return sess
		}
	}
	return nil
}
