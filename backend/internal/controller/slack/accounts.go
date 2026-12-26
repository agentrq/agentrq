// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package slack

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/mustafaturan/monoflake"
)

// Accounts finds the account a Slack call acts for, as the Slack controller
// does: the owner of the call's workspace; 0 when it names none, or names
// one that is not found. An error is a lookup that failed, which says
// nothing about the account. Cluster mode uses it to find a request's
// owner, and on the owner to check the request is the stamped account's.
type Accounts struct {
	Repository base.Repository
}

// Event is the account of an event: a mention in a task's thread.
func (a Accounts) Event(ctx context.Context, payload SlackEventPayload) (int64, error) {
	ev := payload.Event
	if ev.Type != "app_mention" || ev.ThreadTS == "" {
		return 0, nil
	}
	thread, err := a.Repository.GetSlackTaskThreadByChannel(ctx, ev.Channel, ev.ThreadTS)
	if err != nil {
		return 0, notFound(err)
	}
	return a.workspaceOwner(ctx, thread.WorkspaceID)
}

// Command is the account of a slash command: the workspace its own Slack team
// linked to the channel.
func (a Accounts) Command(ctx context.Context, cmd SlackCommand) (int64, error) {
	links, err := a.Repository.ListSlackWorkspaceLinksByChannel(ctx, cmd.ChannelID)
	if err != nil {
		return 0, err
	}
	link, found, shared := commandLink(links, cmd)
	if i := slices.IndexFunc(links, noTeam); !found && !shared && i >= 0 {
		link, found = links[i].SlackWorkspaceLink, true // its team is learnt where the command runs
	}
	if !found {
		return 0, nil
	}
	return a.workspaceOwner(ctx, link.WorkspaceID)
}

// Action is the account of a button's workspace, the second field of its
// action id.
func (a Accounts) Action(ctx context.Context, actionID string) (int64, error) {
	parts := strings.SplitN(actionID, ":", 3)
	if len(parts) < 3 {
		return 0, nil
	}
	return a.workspaceOwner(ctx, monoflake.IDFromBase62(parts[1]).Int64())
}

// workspaceOwner is the account the Slack controller acts as for a
// workspace; 0 when it is not found.
func (a Accounts) workspaceOwner(ctx context.Context, workspaceID int64) (int64, error) {
	if workspaceID == 0 {
		return 0, nil
	}
	ws, err := a.Repository.SystemGetWorkspace(ctx, workspaceID)
	if err != nil {
		return 0, notFound(err)
	}
	return ws.UserID, nil
}

// notFound is nil for a row that is not there, which names no account, and
// err for a lookup that failed.
func notFound(err error) error {
	if errors.Is(err, base.ErrNotFound) {
		return nil
	}
	return err
}
