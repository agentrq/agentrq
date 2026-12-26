// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package event

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/golang/mock/gomock"

	"github.com/agentrq/agentrq/backend/addon"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/agentrq/agentrq/backend/internal/service/pubsub"
)

// An event into a workspace and into an add-on: what Publish answers, and what
// was made by then. An error means nothing was made, so the agent can publish
// again, unless it is ErrUnknown.
func TestPublishAnswersForWhatItMade(t *testing.T) {
	errStore := errors.New("the connection broke")
	for name, tc := range map[string]struct {
		list, store, look error
		want              error
		made              []string
	}{
		"stored":                     {made: []string{"tasks", "told", "add-on"}},
		"triggers unread":            {list: errRead, want: errRead},
		"tasks refused":              {store: errStore, look: base.ErrNotFound, want: errStore},
		"refused, and cannot look":   {store: errStore, look: errRead, want: ErrUnknown},
		"stored, the answer is lost": {store: errStore, made: []string{"tasks", "told", "add-on"}},
	} {
		t.Run(name, func(t *testing.T) {
			c, repo, ps, ids := newTestController(t)
			var made []string
			c.targets = []*addon.TriggerTarget{{Kind: "box", Fire: func(context.Context, addon.Trigger, string, string) error {
				made = append(made, "add-on")
				return errors.New("the add-on's error is not the publish's")
			}}}
			repo.EXPECT().SystemListEventTriggersByEventID(gomock.Any(), int64(42)).Return([]model.EventTrigger{
				{ID: 1, EventID: 42, UserID: 100, TargetKind: "box", TargetID: 7, Title: "an issue"},
				{ID: 2, EventID: 42, UserID: 100, WorkspaceID: 20, Title: "a task"},
			}, tc.list)
			repo.EXPECT().SystemGetWorkspace(gomock.Any(), int64(20)).Return(model.Workspace{ID: 20, UserID: 100}, nil).MaxTimes(1)
			ids.EXPECT().NextID().Return(int64(111)).MaxTimes(1)
			repo.EXPECT().CreateTasks(gomock.Any(), gomock.Len(1)).DoAndReturn(func(context.Context, []model.Task) error {
				if tc.look == nil {
					made = append(made, "tasks")
				}
				return tc.store
			}).MaxTimes(1)
			repo.EXPECT().SystemGetTask(gomock.Any(), int64(111)).Return(model.Task{ID: 111}, tc.look).MaxTimes(1)
			ps.EXPECT().Publish(gomock.Any(), gomock.Any()).DoAndReturn(func(context.Context, pubsub.PublishRequest) (*pubsub.PublishResponse, error) {
				made = append(made, "told")
				return nil, nil
			}).MaxTimes(1)

			err := c.Publish(entity.EventPublishedPayload{EventID: 42})
			if !errors.Is(err, tc.want) || !slices.Equal(made, tc.made) {
				t.Errorf("err %v, made %v; want %v, %v", err, made, tc.want, tc.made)
			}
			// The log keeps why the tasks could not be stored.
			if tc.store != nil && err != nil && !strings.Contains(err.Error(), errStore.Error()) {
				t.Errorf("err %q leaves out its cause", err)
			}
		})
	}
}
