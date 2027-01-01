// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package noticerepo

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
)

var errCut = errors.New("FATAL: terminating connection due to administrator command (SQLSTATE 57P01)")

// cut is a repository whose first reads fail.
type cut struct {
	base.Repository
	fails, reads int
	err          error
}

func (c *cut) read() error {
	if c.reads++; c.reads <= c.fails {
		return c.err
	}
	return nil
}

func (c *cut) SystemGetWorkspace(_ context.Context, id int64) (model.Workspace, error) {
	return model.Workspace{ID: id}, c.read()
}

func (c *cut) SystemGetTask(_ context.Context, id int64) (model.Task, error) {
	return model.Task{ID: id}, c.read()
}

func (c *cut) SystemGetMessage(_ context.Context, id int64) (model.Message, error) {
	return model.Message{ID: id}, c.read()
}

func (c *cut) SystemGetUser(_ context.Context, id int64) (model.User, error) {
	return model.User{ID: id}, c.read()
}

func (c *cut) LatestOngoingAgentTasks(_ context.Context, id int64) (map[int64]int64, error) {
	return map[int64]int64{0: id}, c.read()
}

func (c *cut) GetSlackWorkspaceLink(_ context.Context, id int64) (model.SlackWorkspaceLink, error) {
	return model.SlackWorkspaceLink{WorkspaceID: id}, c.read()
}

func (c *cut) GetSlackTaskThreadByTask(_ context.Context, id int64) (model.SlackTaskThread, error) {
	return model.SlackTaskThread{TaskID: id}, c.read()
}

func (c *cut) ListPushSubscriptionsByUserAndWorkspace(_ context.Context, _, id int64) ([]model.PushSubscription, error) {
	return []model.PushSubscription{{WorkspaceID: id}}, c.read()
}

// reads are the reads a notice is made of, each answering the id it was asked
// for.
var reads = map[string]func(context.Context, base.Repository) (int64, error){
	"workspace": func(ctx context.Context, r base.Repository) (int64, error) {
		w, err := r.SystemGetWorkspace(ctx, 7)
		return w.ID, err
	},
	"task": func(ctx context.Context, r base.Repository) (int64, error) {
		v, err := r.SystemGetTask(ctx, 7)
		return v.ID, err
	},
	"message": func(ctx context.Context, r base.Repository) (int64, error) {
		v, err := r.SystemGetMessage(ctx, 7)
		return v.ID, err
	},
	"user": func(ctx context.Context, r base.Repository) (int64, error) {
		v, err := r.SystemGetUser(ctx, 7)
		return v.ID, err
	},
	"ongoing tasks": func(ctx context.Context, r base.Repository) (int64, error) {
		v, err := r.LatestOngoingAgentTasks(ctx, 7)
		return v[0], err
	},
	"slack channel": func(ctx context.Context, r base.Repository) (int64, error) {
		v, err := r.GetSlackWorkspaceLink(ctx, 7)
		return v.WorkspaceID, err
	},
	"slack thread": func(ctx context.Context, r base.Repository) (int64, error) {
		v, err := r.GetSlackTaskThreadByTask(ctx, 7)
		return v.TaskID, err
	},
	"push subscriptions": func(ctx context.Context, r base.Repository) (int64, error) {
		v, err := r.ListPushSubscriptionsByUserAndWorkspace(ctx, 1, 7)
		return v[0].WorkspaceID, err
	},
}

func TestANoticeReadsAgain(t *testing.T) {
	for name, read := range reads {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				c := &cut{fails: 3, err: errCut}
				if id, err := read(Event(t.Context()), New(c)); err != nil || id != 7 || c.reads != 4 {
					t.Errorf("read %d, %v after %d reads", id, err, c.reads)
				}
				c = &cut{fails: 1, err: base.ErrNotFound}
				if _, err := read(Event(t.Context()), New(c)); !errors.Is(err, base.ErrNotFound) || c.reads != 1 {
					t.Errorf("a row that is gone: %v after %d reads", err, c.reads)
				}
				c = &cut{fails: 1, err: errCut} // Slack, say, waits 3s for an answer
				if _, err := read(t.Context(), New(c)); !errors.Is(err, errCut) || c.reads != 1 {
					t.Errorf("a request somebody waits on: %v after %d reads", err, c.reads)
				}
			})
		})
	}
}

// However many reads an event takes, they share its time.
func TestAnEventIsGivenUpAsAWhole(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		start, ctx, repo := time.Now(), Event(t.Context()), New(&cut{fails: 1000, err: errCut})
		for range 3 {
			if _, err := repo.SystemGetTask(ctx, 7); !errors.Is(err, errCut) {
				t.Error(err)
			}
		}
		if took := time.Since(start); took < eventWait-mostWait || took > eventWait {
			t.Errorf("given up after %v", took)
		}
	})
}

func TestAnEventEndsWithItsContext(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		start := time.Now()
		if _, err := New(&cut{fails: 1000, err: errCut}).SystemGetTask(Event(ctx), 7); !errors.Is(err, errCut) || time.Since(start) != time.Second {
			t.Errorf("%v after %v", err, time.Since(start))
		}
	})
}
