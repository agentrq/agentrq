// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"context"

	"github.com/agentrq/agentrq/backend/internal/controller/agentlink"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
)

// fileAsked files a call as session asked it, on a card already posted (0 for
// none).
func fileAsked(ps *WorkspaceServer, session string, taskID, cardID int64, p agentlink.PermissionRequest) *permissionCall {
	call, _, _, _ := ps.fileCall(context.Background(), session, taskID, p, false)
	ps.placeCall(call, taskID, cardID)
	call.unlock()
	return call
}

// fileID is fileAsked for a call only its request id matters of.
func fileID(ps *WorkspaceServer, session string, taskID, cardID int64, requestID string) *permissionCall {
	return fileAsked(ps, session, taskID, cardID, agentlink.PermissionRequest{RequestID: requestID})
}

func callsNamed(ps *WorkspaceServer, requestID string) []*permissionCall {
	return ps.callsWhere(func(c *permissionCall) bool { return c.p.RequestID == requestID })
}

// callNamed is the one open call with a request id, nil for none.
func callNamed(ps *WorkspaceServer, requestID string) *permissionCall {
	if calls := callsNamed(ps, requestID); len(calls) == 1 {
		return calls[0]
	}
	return nil
}

// askedBy is the connection the open call with a request id waits on.
func (ps *WorkspaceServer) askedBy(requestID string) string {
	call := callNamed(ps, requestID)
	if call == nil {
		return ""
	}
	session, _ := ps.waitsOn(call)
	return session
}

// keptAnswer is the answer an open call keeps for its agent, "" for none.
func keptAnswer(ps *WorkspaceServer, requestID string) string {
	call := callNamed(ps, requestID)
	if call == nil {
		return ""
	}
	call.lock(nil)
	defer call.unlock()
	return call.answer.Behavior
}

// byID is an answer as a client from before card ids sends it.
func byID(taskID int64, requestID, behavior string) entity.PermissionVerdict {
	return entity.PermissionVerdict{TaskID: taskID, RequestID: requestID, Behavior: behavior}
}

func byExtension(taskID int64, requestID, behavior, name string) entity.PermissionVerdict {
	v := byID(taskID, requestID, behavior)
	v.DecidedBy = name
	return v
}

// onCard is an answer that names its card.
func onCard(taskID, cardID int64, behavior string) entity.PermissionVerdict {
	return entity.PermissionVerdict{TaskID: taskID, CardID: cardID, Behavior: behavior}
}
