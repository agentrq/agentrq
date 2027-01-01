// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/golang/mock/gomock"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	mock_pubsub "github.com/agentrq/agentrq/backend/internal/service/mocks/pubsub"
	"github.com/agentrq/agentrq/backend/internal/service/pubsub"
)

// publishedBy has e record the CRUD events its controller publishes.
func publishedBy(t *testing.T, e *testEnv) *[]entity.CRUDEvent {
	events := &[]entity.CRUDEvent{}
	ps := mock_pubsub.NewMockService(gomock.NewController(t))
	ps.EXPECT().Publish(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, req pubsub.PublishRequest) (*pubsub.PublishResponse, error) {
		*events = append(*events, req.Event.(entity.CRUDEvent))
		return &pubsub.PublishResponse{}, nil
	}).AnyTimes()
	e.controller.(*controller).pubsub = ps
	return events
}

func readsTask(e *testEnv, task model.Task) {
	e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(1), testUserID).Return(activeWorkspace(), nil)
	e.repo.EXPECT().GetTaskRow(gomock.Any(), int64(1), int64(10), testUserID).Return(task, nil)
}

func respondWith(e *testEnv, action, clientKey string, atts ...entity.Attachment) (*entity.RespondToTaskResponse, error) {
	return e.controller.RespondToTask(context.Background(), entity.RespondToTaskRequest{
		WorkspaceID: 1, TaskID: 10, Action: action, UserID: testUserIDStr, ClientKey: clientKey, Attachments: atts,
	})
}

// A completed or rejected task takes no approval and no rejection, and nothing
// of one is written.
func TestAClosedTaskIsNotApprovedOrRejected(t *testing.T) {
	for _, status := range []string{"completed", "rejected"} {
		for _, action := range []string{"allow", "allow_all", "reject"} {
			t.Run(status+"/"+action, func(t *testing.T) {
				e := newTestController(t)
				events := publishedBy(t, e)
				readsTask(e, model.Task{ID: 10, WorkspaceID: 1, Status: status})
				_, err := respondWith(e, action, "", entity.Attachment{Data: "aGk="})
				var closed *entity.TaskClosedError
				if !errors.As(err, &closed) || closed.Status != status {
					t.Fatalf("err = %v", err)
				}
				if want := "This task is already " + status + ", so nothing was changed. Reopen it first."; err.Error() != want {
					t.Errorf("says %q, want %q", err, want)
				}
				if len(*events) != 0 {
					t.Errorf("published %+v", *events)
				}
			})
		}
	}
}

// Closed between the read and the write: the database refuses, and the files
// this request saved go.
func TestATaskClosedMeanwhileIsNotApproved(t *testing.T) {
	task := model.Task{ID: 10, WorkspaceID: 1, Status: "notstarted"}
	for name, tc := range map[string]struct {
		key       string
		stored    bool
		unread    error
		duplicate bool
	}{
		"another's close":                  {},
		"its own first sending":            {key: "k1", stored: true, duplicate: true},
		"another's, of a keyed answer":     {key: "k1"},
		"whether it was stored is unknown": {key: "k1", stored: true, unread: errDBDown},
	} {
		t.Run(name, func(t *testing.T) {
			e := newTestController(t)
			events := publishedBy(t, e)
			readsTask(e, task)
			e.idgen.EXPECT().NextID().Return(int64(100))
			e.idgen.EXPECT().NextID().Return(int64(101))
			e.storage.EXPECT().Save(gomock.Any(), "aGk=").Return(nil)
			e.storage.EXPECT().Delete(gomock.Any()).Return(nil)
			e.repo.EXPECT().DecideTask(gomock.Any(), gomock.Any(), gomock.Any(), "Status").Return(model.Task{}, &base.TaskClosedError{Status: "rejected"})
			if tc.key != "" {
				gomock.InOrder(
					e.repo.EXPECT().HasMessage(gomock.Any(), int64(10), tc.key).Return(false, nil),
					e.repo.EXPECT().HasMessage(gomock.Any(), int64(10), tc.key).Return(tc.stored, tc.unread),
				)
			}
			if tc.duplicate {
				e.repo.EXPECT().GetTask(gomock.Any(), int64(1), int64(10), testUserID).Return(task, nil)
			}
			rs, err := respondWith(e, "reject", tc.key, entity.Attachment{Data: "aGk="})
			if tc.duplicate {
				if err != nil || !rs.Duplicate {
					t.Fatalf("got %+v, %v; want a duplicate", rs, err)
				}
			} else {
				var closed *entity.TaskClosedError
				if !errors.As(err, &closed) || closed.Status != "rejected" {
					t.Fatalf("err = %v", err)
				}
			}
			if len(*events) != 0 {
				t.Errorf("published %+v", *events)
			}
		})
	}
}

// The permission cards a rejection or a completion closed are announced, so
// open pages and Slack take their buttons away.
func TestClosedCardsAreAnnounced(t *testing.T) {
	closed := model.Task{ID: 10, WorkspaceID: 1, UserID: testUserID, Status: "rejected", ClosedCards: []int64{7, 8}}
	for name, call := range map[string]func(*testEnv) error{
		"a rejection": func(e *testEnv) error {
			e.idgen.EXPECT().NextID().Return(int64(101))
			e.repo.EXPECT().DecideTask(gomock.Any(), gomock.Any(), gomock.Any(), "Status").Return(closed, nil)
			e.repo.EXPECT().GetTask(gomock.Any(), int64(1), int64(10), testUserID).Return(closed, nil)
			_, err := respondWith(e, "reject", "")
			return err
		},
		"a status set": func(e *testEnv) error {
			e.repo.EXPECT().UpdateTask(gomock.Any(), gomock.Any(), "Status").Return(closed, nil)
			// From Slack too: it is not Slack's own change to leave alone.
			_, err := e.controller.UpdateTaskStatus(entity.WithOrigin(context.Background(), entity.OriginSlack), entity.UpdateTaskStatusRequest{WorkspaceID: 1, TaskID: 10, Status: "rejected", UserID: testUserIDStr})
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			e := newTestController(t)
			events := publishedBy(t, e)
			readsTask(e, model.Task{ID: 10, WorkspaceID: 1, Status: "notstarted"})
			if err := call(e); err != nil {
				t.Fatal(err)
			}
			var told []int64
			for _, ev := range *events {
				if ev.Action != entity.ActionMessageUpdate {
					continue
				}
				if ev.ResourceType != entity.ResourceMessage || ev.WorkspaceID != 1 || ev.UserID != testUserID || ev.Origin != entity.OriginAPI {
					t.Errorf("published %+v", ev)
				}
				told = append(told, ev.ResourceID)
			}
			if !slices.Equal(told, closed.ClosedCards) {
				t.Errorf("announced %v, want %v", told, closed.ClosedCards)
			}
		})
	}
}
