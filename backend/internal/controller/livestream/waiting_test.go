// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package livestream

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/glebarez/sqlite"
	"github.com/mustafaturan/monoflake"
	"gorm.io/gorm"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/agentrq/agentrq/backend/internal/service/eventbus"
	"github.com/agentrq/agentrq/backend/internal/service/pubsub"
)

// unreadLinks is a repository whose reads of links fail.
type unreadLinks struct{ base.Repository }

func (unreadLinks) CountOpenBlockers(context.Context, []int64) (map[int64]int, error) {
	return nil, errors.New("boom")
}

func (unreadLinks) ListWaitingTasks(context.Context, int64) ([]model.Task, error) {
	return nil, errors.New("boom")
}

// published keeps the events put on the topic.
type published []entity.CRUDEvent

func (p *published) Publish(_ context.Context, req pubsub.PublishRequest) (*pubsub.PublishResponse, error) {
	*p = append(*p, req.Event.(entity.CRUDEvent))
	return nil, nil
}

// A change of a task's status publishes one of each unfinished task waiting on
// it, for open pages and add-ons alike; a page is sent what it still waits on.
func TestRefreshWaitingTasks(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file::memory:"), &gorm.Config{TranslateError: true})
	if err != nil {
		t.Fatal(err)
	}
	err = db.AutoMigrate(&model.Workspace{}, &model.MergedWorkspace{}, &model.Task{}, &model.TaskBlocker{}, &model.Message{})
	const other = memParent + 1
	for _, row := range []any{
		&model.Workspace{ID: memParent, UserID: memUser}, &model.Workspace{ID: other, UserID: memUser},
		&model.Task{ID: 1, WorkspaceID: memParent, UserID: memUser, Status: "completed"},
		&model.Task{ID: 2, WorkspaceID: memParent, UserID: memUser, Status: "ongoing"},
		&model.Task{ID: 3, WorkspaceID: memParent, UserID: memUser, Status: "notstarted"},
		&model.Task{ID: 4, WorkspaceID: other, UserID: memUser, Status: "notstarted"},
		&model.Task{ID: 5, WorkspaceID: memParent, UserID: memUser, Status: "completed"},
		&model.TaskBlocker{TaskID: 3, BlockerID: 1, UserID: memUser}, &model.TaskBlocker{TaskID: 3, BlockerID: 2, UserID: memUser},
		&model.TaskBlocker{TaskID: 4, BlockerID: 1, UserID: memUser}, &model.TaskBlocker{TaskID: 5, BlockerID: 1, UserID: memUser},
	} {
		err = errors.Join(err, db.Create(row).Error)
	}
	if err != nil {
		t.Fatal(err)
	}
	repo := base.New(sqliteConn{db: db})
	owner := monoflake.ID(memUser).String()
	sent := func(run func(*eventbus.Bus)) (got []string) {
		t.Helper()
		bus := eventbus.New()
		ch := bus.Subscribe(0, owner, owner)
		run(bus)
		for {
			select {
			case line := <-ch:
				var evt struct {
					Type    string `json:"type"`
					Payload struct {
						ID        string           `json:"id"`
						WaitingOn *json.RawMessage `json:"waitingOn"`
					} `json:"payload"`
				}
				if err := json.Unmarshal([]byte(strings.TrimSpace(strings.TrimPrefix(string(line), "data: "))), &evt); err != nil {
					t.Fatal(err)
				}
				n := "unsaid"
				if evt.Payload.WaitingOn != nil {
					n = string(*evt.Payload.WaitingOn)
				}
				got = append(got, evt.Type+" "+strings.TrimLeft(evt.Payload.ID, "0")+" waits on "+n)
			default:
				return got
			}
		}
	}

	changed := entity.CRUDEvent{WorkspaceID: memParent, UserID: memUser, ResourceType: entity.ResourceTask, Action: entity.ActionTaskUpdate, ResourceID: 1, StatusChanged: true, Actor: entity.ActorAgent, Origin: entity.OriginMCP}
	// Its own status did not change, so nobody is notified of it and it
	// refreshes no other; nor is it counted, as nobody made it.
	refreshed := func(workspace, task int64) entity.CRUDEvent {
		return entity.CRUDEvent{WorkspaceID: workspace, UserID: memUser, ResourceType: entity.ResourceTask, Action: entity.ActionTaskUpdate, ResourceID: task,
			Actor: entity.ActorAgent, Origin: entity.OriginMCP, NotStored: true}
	}
	edited, message := changed, changed
	edited.StatusChanged = false
	message.ResourceType = entity.ResourceMessage
	for _, tc := range []struct {
		name string
		repo base.Repository
		ev   entity.CRUDEvent
		want []entity.CRUDEvent
	}{
		{"a changed status", repo, changed, []entity.CRUDEvent{refreshed(memParent, 3), refreshed(other, 4)}},
		{"an edit", repo, edited, nil},
		{"a message", repo, message, nil},
		{"unread", unreadLinks{repo}, changed, nil},
	} {
		var got published
		if RefreshWaitingTasks(context.Background(), tc.repo, &got, tc.ev); !slices.Equal(got, tc.want) {
			t.Errorf("%s published %+v, want %+v", tc.name, got, tc.want)
		}
	}

	// A task under way waits for nothing, and a count not read is not said.
	linked := entity.CRUDEvent{WorkspaceID: memParent, ResourceType: entity.ResourceTask, Action: entity.ActionTaskBlockersUpdate, ResourceID: 3}
	started := linked
	started.ResourceID = 2
	for _, tc := range []struct {
		repo base.Repository
		ev   entity.CRUDEvent
		want string
	}{
		{repo, linked, "task.updated 3 waits on 1"},
		{repo, refreshed(other, 4), "task.updated 4 waits on 0"},
		{repo, started, "task.updated 2 waits on unsaid"},
		{unreadLinks{repo}, linked, "task.updated 3 waits on unsaid"},
	} {
		if got := sent(func(b *eventbus.Bus) { ForwardCRUDEvent(context.Background(), tc.repo, nil, b, tc.ev) }); !slices.Equal(got, []string{tc.want}) {
			t.Errorf("sent %q, want %q", got, tc.want)
		}
	}
}
