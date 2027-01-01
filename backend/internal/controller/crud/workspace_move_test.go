// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"testing"

	"github.com/golang/mock/gomock"
	"github.com/mustafaturan/monoflake"
	"gorm.io/gorm"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/audit"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/agentrq/agentrq/backend/internal/service/eventinstruction"
)

var moveTo = testUserID + 1

// A move tells both accounts of the workspace and of its forks, ends the Slack
// tokens it had, and is in the audit log under the add-on that asked.
func TestMoveWorkspace(t *testing.T) {
	e := newDeletionEnv(t)
	l := captureAudit(t)
	links := linkedWorkspaces(testUserID)
	e.c.slackLinks = links
	e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(3), testUserID).Return(model.Workspace{ID: 3, UserID: testUserID, Name: "app"}, nil)
	e.repo.EXPECT().MoveWorkspace(gomock.Any(), int64(3), testUserID, moveTo, gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ context.Context, _, _, _ int64, check base.AccountCheck, body func(int64, string) string) (model.MovedWorkspace, error) {
			if check(nil) != errDBDown {
				t.Error("the add-on's check was not passed on")
			}
			publish := eventinstruction.Build(eventinstruction.Params{EventName: "done", TaskID: monoflake.ID(9).String()})
			if got := body(9, "Do it."+publish); got != "Do it." {
				t.Errorf("a task that publishes an event left behind says %q", got)
			}
			return model.MovedWorkspace{WorkspaceIDs: []int64{3, 4}, SlackLinks: []model.SlackWorkspaceLink{{WorkspaceID: 3}}}, nil
		})
	move := AddOnMoveWorkspace(func() WorkspaceController { return e.c }, "mover")
	if err := move(context.Background(), 3, testUserID, moveTo, func(*gorm.DB) error { return errDBDown }); err != nil {
		t.Fatal(err)
	}
	l.only(t, audit.WorkspaceMove, map[string]any{"user_id": monoflake.ID(testUserID).String(), "addon": "mover",
		"workspace_id": monoflake.ID(3).String(), "to_account_id": monoflake.ID(moveTo).String(), "forks": float64(1)})
	if !slices.Equal(links.replaced, []int64{3}) {
		t.Errorf("ended the Slack tokens of %v", links.replaced)
	}
	var told []string
	for _, ev := range *e.events {
		if ev.Action != entity.ActionWorkspaceMove || ev.ResourceType != entity.ResourceWorkspace || ev.ResourceID != ev.WorkspaceID || !ev.NotStored {
			t.Errorf("event %+v", ev)
		}
		told = append(told, fmt.Sprintf("%d to %d", ev.WorkspaceID, ev.UserID-testUserID))
	}
	if !slices.Equal(told, []string{"3 to 0", "3 to 1", "4 to 0", "4 to 1"}) {
		t.Errorf("told %q", told)
	}
}

func TestMoveWorkspace_Refused(t *testing.T) {
	own := model.Workspace{ID: 3, UserID: testUserID, Name: "app"}
	notTheirs := errors.New("not theirs")
	for name, c := range map[string]struct {
		w       model.Workspace
		readErr error
		to      int64
		moveErr error
		refusal string
		want    error
	}{
		"not there":         {readErr: base.ErrNotFound, to: moveTo, want: addon.ErrNotFound},
		"a fork":            {w: model.Workspace{ForkOfID: 2}, to: moveTo, refusal: entity.ErrMoveFork.Message},
		"the supervisor":    {w: model.Workspace{Name: model.SupervisorWorkspaceName}, to: moveTo, refusal: entity.ErrMoveSupervisor.Message},
		"to its own":        {w: own, to: testUserID, refusal: entity.ErrMoveSameAccount.Message},
		"its agent runs":    {w: own, to: moveTo, moveErr: base.ErrAgentRunning, refusal: entity.ErrMoveAgentRunning.Message},
		"its tasks wait":    {w: own, to: moveTo, moveErr: base.ErrTasksWait, refusal: entity.ErrMoveTasksWait.Message},
		"the check says no": {w: own, to: moveTo, moveErr: notTheirs, want: notTheirs},
		"the database down": {w: own, to: moveTo, moveErr: errDBDown, want: errDBDown},
	} {
		t.Run(name, func(t *testing.T) {
			e := newDeletionEnv(t)
			e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(3), testUserID).Return(c.w, c.readErr)
			if c.moveErr != nil {
				e.repo.EXPECT().MoveWorkspace(gomock.Any(), int64(3), testUserID, c.to, gomock.Any(), gomock.Any()).DoAndReturn(
					func(_ context.Context, _, _, _ int64, check base.AccountCheck, body func(int64, string) string) (model.MovedWorkspace, error) {
						return model.MovedWorkspace{}, errors.Join(check(nil), c.moveErr)
					})
			}
			check := func(*gorm.DB) error {
				if c.moveErr == notTheirs {
					return notTheirs
				}
				return nil
			}
			err := AddOnMoveWorkspace(func() WorkspaceController { return e.c }, "mover")(context.Background(), 3, testUserID, c.to, check)
			var refusal *addon.Refusal
			if c.refusal != "" {
				if !errors.As(err, &refusal) || refusal.Status != http.StatusConflict || refusal.Message != c.refusal {
					t.Errorf("answered %v, want a refusal %q", err, c.refusal)
				}
			} else if !errors.Is(err, c.want) {
				t.Errorf("answered %v, want %v", err, c.want)
			}
			if len(*e.events) != 0 {
				t.Errorf("told %+v", *e.events)
			}
		})
	}
	e := newDeletionEnv(t)
	if err := e.c.MoveWorkspace(context.Background(), 3, testUserID, moveTo, "mover", nil); !errors.Is(err, errNoCheck) {
		t.Errorf("without a check: %v", err)
	}
}
