// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"context"
	"errors"
	"fmt"

	"github.com/agentrq/agentrq/backend/internal/data/model"
)

// activeSessions lists a workspace's sessions that have not finished.
type activeSessions interface {
	ActiveSessionsForWorkspace(ctx context.Context, workspaceID, userID int64) ([]model.Session, error)
}

// terminalInput types into a session's terminal on its machine.
type terminalInput interface {
	SendInput(machineID int64, sessionID uint64, data []byte) error
}

// claudeClear types /clear into one workspace's Claude Code.
type claudeClear struct {
	repo                activeSessions
	relay               terminalInput
	workspaceID, userID int64
}

// clear types /clear into the workspace's Claude Code. Only Claude Code is
// asked: /clear is its command, and typing it at another agent, which may be
// running beside it, would put five stray characters into whatever that agent
// is doing.
func (c claudeClear) clear(ctx context.Context) error {
	sess, err := claudeCodeSession(ctx, c.repo, c.workspaceID, c.userID)
	if err != nil {
		return err
	}
	if sess.Status != "running" {
		return fmt.Errorf("session is %s, not running", sess.Status)
	}
	return c.relay.SendInput(sess.MachineID, uint64(sess.ID), []byte(clearCommand))
}

// errNoClaudeCode is a workspace with no Claude Code in a terminal to type
// into: no agent at all, or only others.
var errNoClaudeCode = errors.New("no Claude Code session for this workspace")

// claudeCodeSession finds the workspace's Claude Code in a terminal, the
// newest when there are several. Another agent may run beside it, so the
// newest session is not necessarily Claude Code's.
func claudeCodeSession(ctx context.Context, repo activeSessions, workspaceID, userID int64) (model.Session, error) {
	active, err := repo.ActiveSessionsForWorkspace(ctx, workspaceID, userID)
	if err != nil {
		return model.Session{}, fmt.Errorf("no running session for this workspace: %w", err)
	}
	for _, s := range active {
		if s.Kind == machineKindClaudeCode {
			return s, nil
		}
	}
	return model.Session{}, errNoClaudeCode
}
