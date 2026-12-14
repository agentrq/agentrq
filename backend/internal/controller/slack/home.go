// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package slack

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/agentrq/agentrq/backend/internal/service/clusterclient"
	"github.com/mustafaturan/monoflake"
)

// The owner's internal paths a Slack call is re-sent to, one per call.
const (
	HomeEvents      = "/internal/v1/slack/events"
	HomeCommands    = "/internal/v1/slack/commands"
	HomeApprovals   = "/internal/v1/slack/approvals"
	HomePermissions = "/internal/v1/slack/permissions"
)

// Where a Slack call ran, as Observe is told: here, as the account's owner
// or for no account; re-sent to the owner; or re-sent here by another
// instance.
const (
	HomeLocal     = "local"
	HomeForwarded = "forwarded"
	HomeReceived  = "received"
)

// HomeCommandDeadline bounds a re-sent slash command, whose answer is
// Slack's reply: Slack gives up after 3 s, and does not retry a command.
const HomeCommandDeadline = 2500 * time.Millisecond

// homeUnreachable is the slash command's answer when the owner did not.
const homeUnreachable = "⚠️ AgentRQ could not reach your workspace in time. Please try again."

// SlashCommand is a /t command re-sent to the account's owner.
type SlashCommand struct {
	ChannelID string `json:"channelId"`
	Text      string `json:"text"`
}

// SlashAnswer is the owner's answer to it, Slack's reply.
type SlashAnswer struct {
	Text      string `json:"text"`
	Ephemeral bool   `json:"ephemeral"`
	Error     string `json:"error,omitempty"`
}

// HomeParams wires Home.
type HomeParams struct {
	Repository base.Repository
	// Owns says whether the proxy routes the account to this instance.
	Owns  func(account int64) bool
	Proxy clusterclient.Service
	// Observe, if set, is told where each call ran.
	Observe func(path, where string)
}

// home runs each inbound Slack call on the instance that owns its account,
// which holds the account's workspace servers and per-person caps. Slack's
// requests carry no AgentRQ credential, so the proxy sends them anywhere.
type home struct {
	Controller
	repo    base.Repository
	owns    func(int64) bool
	proxy   clusterclient.Service
	observe func(string, string)
}

// Home wraps inner for cluster mode. Each inbound call finds its account
// first, before anything touches memory or spends a cap: an account owned
// elsewhere is re-sent to its owner, whose internal route calls inner
// itself, so a call is re-sent at most once.
func Home(inner Controller, p HomeParams) Controller {
	observe := p.Observe
	if observe == nil {
		observe = func(string, string) {}
	}
	return &home{Controller: inner, repo: p.Repository, owns: p.Owns, proxy: p.Proxy, observe: observe}
}

func (h *home) HandleSlackEvent(ctx context.Context, payload SlackEventPayload) error {
	var account int64
	if ev := payload.Event; ev.Type == "app_mention" && ev.ThreadTS != "" {
		if thread, err := h.repo.GetSlackTaskThreadByChannel(ctx, ev.Channel, ev.ThreadTS); err == nil {
			account = h.workspaceOwner(ctx, thread.WorkspaceID)
		}
	}
	if h.local(account, HomeEvents) {
		return h.Controller.HandleSlackEvent(ctx, payload)
	}
	_, err := h.send(ctx, account, HomeEvents, payload)
	return err
}

func (h *home) HandleSlashCommand(ctx context.Context, channelID string, text string) (string, bool, error) {
	var account int64
	if link, err := h.repo.GetSlackWorkspaceLinkByChannel(ctx, channelID); err == nil {
		account = h.workspaceOwner(ctx, link.WorkspaceID)
	}
	if h.local(account, HomeCommands) {
		return h.Controller.HandleSlashCommand(ctx, channelID, text)
	}
	ctx, cancel := context.WithTimeout(ctx, HomeCommandDeadline)
	defer cancel()
	body, err := h.send(ctx, account, HomeCommands, SlashCommand{ChannelID: channelID, Text: text})
	var answer SlashAnswer
	if err == nil {
		err = json.Unmarshal(body, &answer)
	}
	if err != nil {
		return homeUnreachable, true, err
	}
	if answer.Error != "" {
		err = errors.New(answer.Error)
	}
	return answer.Text, answer.Ephemeral, err
}

func (h *home) HandleTaskApproval(ctx context.Context, action SlackBlockAction) error {
	account := h.actionAccount(ctx, action.ActionID)
	if h.local(account, HomeApprovals) {
		return h.Controller.HandleTaskApproval(ctx, action)
	}
	_, err := h.send(ctx, account, HomeApprovals, action)
	return err
}

func (h *home) HandleMCPPermission(ctx context.Context, action SlackBlockAction) error {
	account := h.actionAccount(ctx, action.ActionID)
	if h.local(account, HomePermissions) {
		return h.Controller.HandleMCPPermission(ctx, action)
	}
	_, err := h.send(ctx, account, HomePermissions, action)
	return err
}

// local says whether the call runs here: its account is owned here, or it
// has none, and the wrapped controller answers it as it always has.
func (h *home) local(account int64, path string) bool {
	if account == 0 || h.owns(account) {
		h.observe(path, HomeLocal)
		return true
	}
	h.observe(path, HomeForwarded)
	return false
}

// actionAccount is the account of a button's workspace, the second field of
// its action id; 0 when it names none.
func (h *home) actionAccount(ctx context.Context, actionID string) int64 {
	parts := strings.SplitN(actionID, ":", 3)
	if len(parts) < 3 {
		return 0
	}
	return h.workspaceOwner(ctx, monoflake.IDFromBase62(parts[1]).Int64())
}

// workspaceOwner is the account the Slack controller acts as for a
// workspace; 0 when it is not found.
func (h *home) workspaceOwner(ctx context.Context, workspaceID int64) int64 {
	if workspaceID == 0 {
		return 0
	}
	ws, err := h.repo.SystemGetWorkspace(ctx, workspaceID)
	if err != nil {
		return 0
	}
	return ws.UserID
}

// send re-sends a call to the account's owner through the proxy.
func (h *home) send(ctx context.Context, account int64, path string, call any) ([]byte, error) {
	body, _ := json.Marshal(call) // plain structs of strings: never fails
	res, err := h.proxy.Route(ctx, clusterclient.Request{Account: strconv.FormatInt(account, 10), Path: path, Body: body})
	if err != nil {
		return nil, fmt.Errorf("slack: re-send %s to the account's owner: %w", path, err)
	}
	return res.Body, nil
}
