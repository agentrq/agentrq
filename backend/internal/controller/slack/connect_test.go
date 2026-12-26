// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package slack

import (
	"context"
	"errors"
	"testing"
	"time"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/golang/mock/gomock"
	"github.com/mustafaturan/monoflake"
)

// A connect is finished by the account that started it, for the workspace it
// started from. Any other return leaves the state to be spent by its own.
func TestConnectWorkspaceIsForWhoStartedIt(t *testing.T) {
	other := connect42
	other.UserID = "u8"
	elsewhere := connect42
	elsewhere.WorkspaceID = 43
	garbled := connect42
	garbled.State = "x"
	down := errors.New("database unavailable")
	for _, tc := range []struct {
		name string
		req  entity.ConnectSlackRequest
		crud *accessCRUD
		want error
	}{
		{"another account", other, nil, entity.ErrSlackConnectAccount},
		{"another workspace", elsewhere, nil, entity.ErrSlackConnectExpired},
		{"no state of ours", garbled, nil, entity.ErrSlackConnectExpired},
		{"a workspace the account lost meanwhile", connect42, &accessCRUD{}, entity.ErrNotFound},
		{"access cannot be read", connect42, &accessCRUD{err: down}, down},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFlowFixture(t) // its repository expects no call
			if tc.crud != nil {
				f.params.Crud = tc.crud
			}
			if err := f.controller().ConnectWorkspace(context.Background(), tc.req); !errors.Is(err, tc.want) {
				t.Errorf("err = %v, want %v", err, tc.want)
			}
		})
	}
}

// Switched off while the person was at Slack: it says so, and spends nothing.
func TestConnectWorkspaceWithSlackSwitchedOff(t *testing.T) {
	f := newFlowFixture(t) // its repository expects no call
	f.slack.disabled = true
	if err := f.controller().ConnectWorkspace(context.Background(), connect42); !errors.Is(err, entity.ErrSlackConnectOff) {
		t.Errorf("err = %v, want %v", err, entity.ErrSlackConnectOff)
	}
}

func TestConnectWorkspaceCountsOnce(t *testing.T) {
	down := errors.New("database unavailable")
	for _, tc := range []struct {
		name  string
		first bool
		err   error
		want  error
	}{
		{"spent already", false, nil, entity.ErrSlackConnectUsed},
		{"cannot be spent", false, down, down},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFlowFixture(t)
			f.slack.exchangeErr = errors.New("Slack was asked")
			f.repo.EXPECT().SystemGetWorkspace(gomock.Any(), int64(42)).Return(model.Workspace{ID: 42}, nil)
			f.repo.EXPECT().RedeemOAuthCode(gomock.Any(), gomock.Any(), gomock.Any()).
				DoAndReturn(func(_ context.Context, r model.OAuthCodeRedemption, expired time.Time) (bool, error) {
					if r.CodeID != connect42.State || r.RedeemedAt.Sub(expired) != keepSpentStates {
						t.Errorf("spent %+v, forgetting those before %v", r, expired)
					}
					return tc.first, tc.err
				})
			if err := f.controller().ConnectWorkspace(context.Background(), connect42); !errors.Is(err, tc.want) {
				t.Errorf("err = %v, want %v", err, tc.want)
			}
		})
	}
}

// The link is for the person who reads it alone.
func TestSlackConfigLinkFinishesForItsReader(t *testing.T) {
	f := newFlowFixture(t)
	f.repo.EXPECT().GetSlackWorkspaceLink(gomock.Any(), int64(42)).Return(model.SlackWorkspaceLink{}, errNotFound)
	c := f.controller()
	if _, err := c.GetWorkspaceSlackConfig(context.Background(), 42, "u7"); err != nil {
		t.Fatal(err)
	}
	state, err := c.startedConnect(connect42)
	if err != nil || state.UserID != "u7" || state.WorkspaceID != monoflake.ID(42).String() {
		t.Errorf("state = %+v, %v", state, err)
	}
}
