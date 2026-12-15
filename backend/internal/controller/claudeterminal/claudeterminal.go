// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Package claudeterminal readies a workspace's Claude Code for a task, by
// typing into its terminal.
package claudeterminal

import (
	"cmp"
	"context"
	"fmt"

	"github.com/mustafaturan/monoflake"
	zlog "github.com/rs/zerolog/log"

	"github.com/agentrq/agentrq/backend/internal/controller/agentlaunch"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
)

type err string

func (e err) Error() string { return string(e) }

const (
	errLaunchNotReady err = "agent launch not ready"
)

// Sessions lists a workspace's sessions that have not finished.
type Sessions interface {
	ActiveSessionsForWorkspace(ctx context.Context, workspaceID, userID int64) ([]model.Session, error)
}

// Input types into a session's terminal on its machine.
type Input interface {
	SendInput(machineID int64, sessionID uint64, data []byte) error
}

// Options types /model or /effort into a workspace's Claude Code: the
// launch's own switch, which checks what it types and records it on the
// session, so the chip shows it.
type Options interface {
	SetClaudeOption(ctx context.Context, rq agentlaunch.ClaudeOptionRequest) (*entity.SessionView, error)
}

// Deps is what a Terminal types through.
type Deps struct {
	Sessions Sessions
	Relay    Input
	// Options is the launch, read when it is needed: it is built after the
	// workspace servers that call this. Nil until then.
	Options func() Options
}

// Terminal is one workspace's Claude Code in a terminal.
type Terminal struct {
	Deps
	workspaceID, userID int64
}

// New is the Claude Code terminal of the workspace userID owns.
func New(d Deps, workspaceID, userID int64) Terminal {
	return Terminal{Deps: d, workspaceID: workspaceID, userID: userID}
}

// kindClaudeCode is the session kind that understands /clear.
const kindClaudeCode = "claude-code"

// clearCommand is what gets typed into the terminal.
//
// Carriage return, not newline: this is a PTY in raw mode, and \r is what the
// Enter key actually produces — the same bytes the browser's terminal sends.
// A \n would leave the command sitting on the prompt, unsent.
const clearCommand = "/clear\r"

// errNoClaudeCode is a workspace with no Claude Code in a terminal to type
// into: no agent at all, or only others.
const errNoClaudeCode err = "no Claude Code session for this workspace"

// Clear types /clear into the workspace's Claude Code. Only Claude Code is
// asked: /clear is its command, and typing it at another agent, which may be
// running beside it, would put five stray characters into whatever that agent
// is doing.
func (c Terminal) Clear(ctx context.Context) error {
	sess, err := c.session(ctx)
	if err != nil {
		return err
	}
	if sess.Status != "running" {
		return fmt.Errorf("session is %s, not running", sess.Status)
	}
	return c.Relay.SendInput(sess.MachineID, uint64(sess.ID), []byte(clearCommand))
}

// Prepare types what the task asks for into Claude Code's terminal: /clear
// first, so the switches are not wiped with the context, then the model and
// the level, each only if Claude Code is not already on it. It fails only
// when nothing was typed, so the push tries again; once something was, a
// later failure is logged and the rest is let go, as a second /clear would
// wipe what the first one cleared for.
func (c Terminal) Prepare(ctx context.Context, prep entity.TerminalPrep) error {
	typed := false
	if prep.Clear {
		if err := c.Clear(ctx); err != nil {
			return err
		}
		typed = true
	}
	if prep.Model == "" && prep.Effort == "" {
		return nil
	}
	sess, err := c.session(ctx)
	if err != nil {
		return unlessTyped(typed, err)
	}
	opts := c.Options()
	if opts == nil {
		return unlessTyped(typed, errLaunchNotReady)
	}
	var switches []agentlaunch.ClaudeOptionRequest
	ids := agentlaunch.ClaudeOptionRequest{UserID: monoflake.ID(c.userID).String(), WorkspaceID: monoflake.ID(c.workspaceID).String()}
	// A session launched on Claude Code's default keeps no model.
	if on := cmp.Or(sess.Model, defaultModel); prep.Model != "" && prep.Model != on {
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

// defaultModel is what Claude Code's /model calls its default.
const defaultModel = "default"

// unlessTyped is err when nothing was typed yet, else nil.
func unlessTyped(typed bool, err error) error {
	if typed {
		zlog.Warn().Err(err).Msg("could not switch Claude Code for its next task")
		return nil
	}
	return err
}

// session finds the workspace's Claude Code in a terminal, the newest when
// there are several. Another agent may run beside it, so the newest session
// is not necessarily Claude Code's.
func (c Terminal) session(ctx context.Context) (model.Session, error) {
	active, err := c.Sessions.ActiveSessionsForWorkspace(ctx, c.workspaceID, c.userID)
	if err != nil {
		return model.Session{}, fmt.Errorf("no running session for this workspace: %w", err)
	}
	for _, s := range active {
		if s.Kind == kindClaudeCode {
			return s, nil
		}
	}
	return model.Session{}, errNoClaudeCode
}
