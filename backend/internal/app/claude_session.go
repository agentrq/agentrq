// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"cmp"
	"context"
	"errors"
	"fmt"

	"github.com/agentrq/agentrq/backend/internal/controller/agentlaunch"
	"github.com/agentrq/agentrq/backend/internal/controller/mcp"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/mustafaturan/monoflake"
	zlog "github.com/rs/zerolog/log"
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

// claudeOptions types /model or /effort into a workspace's Claude Code: the
// launch's own switch, which checks what it types and records it on the
// session, so the chip shows it.
type claudeOptions interface {
	SetClaudeOption(ctx context.Context, rq agentlaunch.ClaudeOptionRequest) (*entity.SessionView, error)
}

// claudeTerminal readies one workspace's Claude Code for a task.
type claudeTerminal struct {
	claudeClear
	// options is the launch, read when it is needed: it is built after the
	// workspace servers that call this.
	options func() claudeOptions
}

// launchOptions reads the launch through l once it is built, and nil until
// then: a nil *Launcher in the interface would not compare as nil.
func launchOptions(l **agentlaunch.Launcher) func() claudeOptions {
	return func() claudeOptions {
		if *l == nil {
			return nil
		}
		return *l
	}
}

// prepare types what the task asks for into Claude Code's terminal: /clear
// first, so the switches are not wiped with the context, then the model and
// the level, each only if Claude Code is not already on it. It fails only
// when nothing was typed, so the push tries again; once something was, a
// later failure is logged and the rest is let go, as a second /clear would
// wipe what the first one cleared for.
func (c claudeTerminal) prepare(ctx context.Context, prep mcp.TerminalPrep) error {
	typed := false
	if prep.Clear {
		if err := c.clear(ctx); err != nil {
			return err
		}
		typed = true
	}
	if prep.Model == "" && prep.Effort == "" {
		return nil
	}
	sess, err := claudeCodeSession(ctx, c.repo, c.workspaceID, c.userID)
	if err != nil {
		return unlessTyped(typed, err)
	}
	opts := c.options()
	if opts == nil {
		return unlessTyped(typed, errors.New("agent launch not ready"))
	}
	var switches []agentlaunch.ClaudeOptionRequest
	ids := agentlaunch.ClaudeOptionRequest{UserID: monoflake.ID(c.userID).String(), WorkspaceID: monoflake.ID(c.workspaceID).String()}
	// A session launched on Claude Code's default keeps no model.
	if on := cmp.Or(sess.Model, claudeDefaultModel); prep.Model != "" && prep.Model != on {
		rq := ids
		rq.Model = prep.Model
		switches = append(switches, rq)
	}
	if prep.Effort != "" && prep.Effort != sess.Effort {
		rq := ids
		rq.Effort = prep.Effort
		switches = append(switches, rq)
	}
	for _, rq := range switches {
		if _, err := opts.SetClaudeOption(ctx, rq); err != nil {
			if !typed {
				return err
			}
			zlog.Warn().Err(err).Int64("workspace_id", c.workspaceID).Msg("could not switch Claude Code for its next task")
			continue
		}
		typed = true
	}
	return nil
}

// claudeDefaultModel is what Claude Code's /model calls its default.
const claudeDefaultModel = "default"

// unlessTyped is err when nothing was typed yet, else nil.
func unlessTyped(typed bool, err error) error {
	if typed {
		zlog.Warn().Err(err).Msg("could not switch Claude Code for its next task")
		return nil
	}
	return err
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
