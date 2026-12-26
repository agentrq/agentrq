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
	"testing/synctest"
	"time"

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
	errCommit := errors.Join(base.ErrCommit, errStore)
	errSilent := errors.New("no answer before the look's time is up")
	everything := []string{"tasks", "told", "add-on"}
	for name, tc := range map[string]struct {
		list, store error
		// looks are what the looks for the tasks answer, the last one again
		// and again.
		looks []error
		want  error
		made  []string
	}{
		"stored":                              {made: everything},
		"triggers unread":                     {list: errRead, want: errRead},
		"tasks refused, so no look is needed": {store: errStore, want: errStore},
		"the commit failed":                   {store: errCommit, looks: []error{base.ErrNotFound}, want: errStore},
		"the commit's reply was lost":         {store: errCommit, looks: []error{nil}, made: everything},
		"and the database came back":          {store: errCommit, looks: []error{errRead, errRead, nil}, made: everything},
		"and the commit landed late":          {store: errCommit, looks: []error{base.ErrNotFound, base.ErrNotFound, nil}, made: everything},
		"and a look got no answer":            {store: errCommit, looks: []error{errSilent, nil}, made: everything},
		"and it did not":                      {store: errCommit, looks: []error{errRead}, want: ErrUnknown},
	} {
		// In a bubble, where waiting takes no time.
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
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
					if tc.want == nil {
						made = append(made, "tasks")
					}
					return tc.store
				}).MaxTimes(1)
				looks := 0
				repo.EXPECT().SystemGetTask(gomock.Any(), int64(111)).DoAndReturn(func(ctx context.Context, _ int64) (model.Task, error) {
					looks++
					err := tc.looks[min(looks, len(tc.looks))-1]
					if err == errSilent {
						<-ctx.Done()
					}
					return model.Task{}, err
				}).AnyTimes()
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
				if errors.Is(tc.want, ErrUnknown) != errors.Is(err, ErrUnknown) {
					t.Errorf("err %q, want %q", err, tc.want)
				}
			})
		})
	}
}

// A database, or an add-on, that does not answer does not keep the agent
// waiting: one that gives up on its answer publishes again. An add-on's work
// still gets done, and a commit cut off is never said to have failed.
func TestPublishEndsWhatGetsNoAnswer(t *testing.T) {
	silent := func(ctx context.Context) error {
		<-ctx.Done()
		return ctx.Err()
	}
	answers := func(context.Context) error { return nil }
	breaks := func(context.Context) error {
		time.Sleep(publishTimeout - time.Second)
		return errRead
	}
	slow := func(ctx context.Context) error {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(10 * time.Minute):
			return nil
		}
	}
	for name, tc := range map[string]struct {
		read, store, fire func(context.Context) error
		look, want        error
		told, made        int
	}{
		"the read":                                      {read: silent, store: answers, fire: answers, want: context.DeadlineExceeded},
		"the commit, which stored them":                 {read: answers, store: silent, fire: answers, told: 1, made: 3},
		"the commit, which may land yet":                {read: answers, store: silent, fire: answers, look: base.ErrNotFound, want: ErrUnknown},
		"the looks, after a commit that failed in time": {read: answers, store: breaks, fire: answers, look: base.ErrNotFound, want: errRead},
		"the add-ons, after the tasks":                  {read: answers, store: answers, fire: slow, told: 1, made: 3},
		"the commit and then the add-ons":               {read: answers, store: silent, fire: slow, told: 1, made: 3},
	} {
		t.Run(name, func(t *testing.T) {
			told, made := 0, 0
			synctest.Test(t, func(t *testing.T) {
				c, repo, ps, ids := newTestController(t)
				c.targets = []*addon.TriggerTarget{{Kind: "box", Fire: func(ctx context.Context, _ addon.Trigger, _, _ string) error {
					err := tc.fire(ctx)
					if err == nil {
						made++
					}
					return err
				}}}
				box := model.EventTrigger{ID: 1, EventID: 42, UserID: 100, TargetKind: "box", TargetID: 7, Title: "an issue"}
				repo.EXPECT().SystemListEventTriggersByEventID(gomock.Any(), int64(42)).DoAndReturn(func(ctx context.Context, _ int64) ([]model.EventTrigger, error) {
					return []model.EventTrigger{box, box, box, {ID: 2, EventID: 42, UserID: 100, WorkspaceID: 20, Title: "a task"}}, tc.read(ctx)
				})
				repo.EXPECT().SystemGetWorkspace(gomock.Any(), int64(20)).Return(model.Workspace{ID: 20, UserID: 100}, nil).MaxTimes(1)
				ids.EXPECT().NextID().Return(int64(111)).MaxTimes(1)
				repo.EXPECT().CreateTasks(gomock.Any(), gomock.Len(1)).DoAndReturn(func(ctx context.Context, _ []model.Task) error {
					if err := tc.store(ctx); err != nil {
						return errors.Join(base.ErrCommit, err)
					}
					return nil
				}).MaxTimes(1)
				repo.EXPECT().SystemGetTask(gomock.Any(), int64(111)).Return(model.Task{}, tc.look).AnyTimes()
				ps.EXPECT().Publish(gomock.Any(), gomock.Any()).DoAndReturn(func(context.Context, pubsub.PublishRequest) (*pubsub.PublishResponse, error) {
					told++
					return nil, nil
				}).MaxTimes(1)

				start := time.Now()
				err := c.Publish(entity.EventPublishedPayload{EventID: 42})
				if !errors.Is(err, tc.want) || (tc.want == nil && err != nil) || errors.Is(err, ErrUnknown) != errors.Is(tc.want, ErrUnknown) {
					t.Errorf("err %v, want %v", err, tc.want)
				}
				if waited := time.Since(start); waited < publishTimeout || waited > 45*time.Second {
					t.Errorf("the agent waited %v", waited)
				}
				time.Sleep(time.Hour) // for the add-ons' work
			})
			if told != tc.told || made != tc.made {
				t.Errorf("told of %d tasks and made %d add-on works; want %d, %d", told, made, tc.told, tc.made)
			}
		})
	}
}
