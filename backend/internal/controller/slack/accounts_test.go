// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package slack

import (
	"context"
	"errors"
	"testing"

	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	mock_repo "github.com/agentrq/agentrq/backend/internal/service/mocks/repository"
	"github.com/golang/mock/gomock"
	"github.com/mustafaturan/monoflake"
)

const (
	accountsAccount   int64 = 482467435371298817
	accountsWorkspace int64 = 482467435371298900
)

func accountsMention() SlackEventPayload {
	var p SlackEventPayload
	p.Type = "event_callback"
	p.Event.Type = "app_mention"
	p.Event.Channel = "C1"
	p.Event.ThreadTS = "1.2"
	return p
}

// Accounts finds what the Slack controller acts for, 0 for a call that
// names nothing, or nothing that is found.
func TestAccounts(t *testing.T) {
	repo := mock_repo.NewMockRepository(gomock.NewController(t))
	a := Accounts{Repository: repo}
	ctx := context.Background()
	ws62 := monoflake.ID(accountsWorkspace).String()
	repo.EXPECT().GetSlackTaskThreadByChannel(gomock.Any(), "C1", "1.2").Return(model.SlackTaskThread{WorkspaceID: accountsWorkspace}, nil)
	repo.EXPECT().ListSlackWorkspaceLinksByChannel(gomock.Any(), "C1").Return([]model.SlackChannelLink{{SlackWorkspaceLink: model.SlackWorkspaceLink{WorkspaceID: accountsWorkspace, TeamID: "T1"}}}, nil)
	repo.EXPECT().SystemGetWorkspace(gomock.Any(), accountsWorkspace).Return(model.Workspace{UserID: accountsAccount}, nil).Times(3)
	if got, err := a.Event(ctx, accountsMention()); got != accountsAccount || err != nil {
		t.Errorf("Event = %d, %v", got, err)
	}
	if got, err := a.Command(ctx, SlackCommand{ChannelID: "C1", TeamID: "T1"}); got != accountsAccount || err != nil {
		t.Errorf("Command = %d, %v", got, err)
	}
	if got, err := a.Action(ctx, "task_respond:"+ws62+":t:allow"); got != accountsAccount || err != nil {
		t.Errorf("Action = %d, %v", got, err)
	}

	notThread := accountsMention()
	notThread.Event.ThreadTS = ""
	for name, find := range map[string]func() (int64, error){
		"a mention outside a thread": func() (int64, error) { return a.Event(ctx, notThread) },
		"another event":              func() (int64, error) { return a.Event(ctx, SlackEventPayload{}) },
		"a short action id":          func() (int64, error) { return a.Action(ctx, "task_respond") },
		"no workspace":               func() (int64, error) { return a.workspaceOwner(ctx, 0) },
	} {
		if got, err := find(); got != 0 || err != nil {
			t.Errorf("%s: %d, %v", name, got, err)
		}
	}
}

// A row that is not there names no account; a lookup that failed is an
// error, never account 0.
func TestAccountsNotFoundAndFailed(t *testing.T) {
	repo := mock_repo.NewMockRepository(gomock.NewController(t))
	a := Accounts{Repository: repo}
	ctx := context.Background()
	failed := errors.New("connection refused")
	repo.EXPECT().GetSlackTaskThreadByChannel(gomock.Any(), "C9", "1.2").Return(model.SlackTaskThread{}, base.ErrNotFound)
	repo.EXPECT().ListSlackWorkspaceLinksByChannel(gomock.Any(), "C9").Return(nil, nil)
	repo.EXPECT().SystemGetWorkspace(gomock.Any(), int64(5)).Return(model.Workspace{}, base.ErrNotFound)
	other := accountsMention()
	other.Event.Channel = "C9"
	if got, err := a.Event(ctx, other); got != 0 || err != nil {
		t.Errorf("an unknown thread: %d, %v", got, err)
	}
	if got, err := a.Command(ctx, SlackCommand{ChannelID: "C9", TeamID: "T1"}); got != 0 || err != nil {
		t.Errorf("an unknown channel: %d, %v", got, err)
	}
	if got, err := a.workspaceOwner(ctx, 5); got != 0 || err != nil {
		t.Errorf("an unknown workspace: %d, %v", got, err)
	}

	repo.EXPECT().GetSlackTaskThreadByChannel(gomock.Any(), "C1", "1.2").Return(model.SlackTaskThread{}, failed)
	repo.EXPECT().ListSlackWorkspaceLinksByChannel(gomock.Any(), "C1").Return(nil, failed)
	repo.EXPECT().SystemGetWorkspace(gomock.Any(), int64(6)).Return(model.Workspace{}, failed)
	if _, err := a.Event(ctx, accountsMention()); !errors.Is(err, failed) {
		t.Errorf("a failed thread lookup: %v", err)
	}
	if _, err := a.Command(ctx, SlackCommand{ChannelID: "C1", TeamID: "T1"}); !errors.Is(err, failed) {
		t.Errorf("a failed channel lookup: %v", err)
	}
	if _, err := a.workspaceOwner(ctx, 6); !errors.Is(err, failed) {
		t.Errorf("a failed workspace lookup: %v", err)
	}
}
