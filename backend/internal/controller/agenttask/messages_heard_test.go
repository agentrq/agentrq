// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package agenttask

import (
	"context"
	"strings"
	"testing"

	"github.com/golang/mock/gomock"
	"github.com/mustafaturan/monoflake"
	"gorm.io/datatypes"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
)

// heard records the messages the observer was given.
type heard struct {
	tasks []model.Task
	got   []model.Message
}

func (h *heard) FromMessage(_ context.Context, t model.Task, m model.Message) {
	h.tasks, h.got = append(h.tasks, t), append(h.got, m)
}

// withObserver is e's controller telling the returned record of messages.
func withObserver(e env) (Controller, *heard) {
	rec := &heard{}
	c := e.c
	c.Messages = rec
	return c, rec
}

// A reply, an edit and a card updated in place each tell the observer of
// the message, with the task it is on.
func TestMessagesAreHeard(t *testing.T) {
	ctx := context.Background()
	row := model.Task{ID: 101, WorkspaceID: memParent, UserID: memUser, Status: "ongoing", IssueID: 30}
	pr := "https://github.com/o/r/pull/7"
	// one checks the observer heard once of a message on the task holding
	// url, in its text or its card.
	one := func(t *testing.T, rec *heard, url string) {
		t.Helper()
		if len(rec.got) != 1 || rec.tasks[0].ID != 101 || rec.tasks[0].IssueID != 30 {
			t.Fatalf("heard %+v on %+v", rec.got, rec.tasks)
		}
		if m := rec.got[0]; !strings.Contains(m.Text, url) && !strings.Contains(string(m.Metadata), url) {
			t.Errorf("the message %+v", m)
		}
	}

	t.Run("a reply", func(t *testing.T) {
		e := newEnv(t, model.Workspace{})
		c, rec := withObserver(e)
		e.repo.EXPECT().SystemGetTask(gomock.Any(), int64(101)).Return(row, nil)
		e.ids.EXPECT().NextID().Return(int64(8))
		e.repo.EXPECT().CreateMessage(gomock.Any(), gomock.Any()).Return(nil)
		e.repo.EXPECT().GetTask(gomock.Any(), memParent, int64(101), memUser).Return(row, nil)
		if _, err := c.Reply(ctx, monoflake.ID(101).String(), "opened "+pr, nil, nil); err != nil {
			t.Fatal(err)
		}
		one(t, rec, pr)
	})

	t.Run("an edit", func(t *testing.T) {
		e := newEnv(t, model.Workspace{})
		c, rec := withObserver(e)
		e.repo.EXPECT().SystemGetTask(ctx, int64(101)).Return(row, nil)
		e.repo.EXPECT().EditMessage(ctx, int64(101), int64(555), gomock.Any()).DoAndReturn(func(_ context.Context, _, _ int64, f func(model.Message) (string, []byte, error)) error {
			_, _, err := f(model.Message{ID: 555, TaskID: 101, Sender: "agent", Text: "old"})
			return err
		})
		e.repo.EXPECT().GetTask(ctx, memParent, int64(101), memUser).Return(row, nil)
		if err := c.EditMessage(ctx, 101, 555, func(entity.Message) (string, []byte, error) { return "now " + pr, nil, nil }); err != nil {
			t.Fatal(err)
		}
		one(t, rec, pr)
	})

	t.Run("a card updated in place", func(t *testing.T) {
		e := newEnv(t, model.Workspace{})
		c, rec := withObserver(e)
		e.repo.EXPECT().SystemGetMessage(ctx, int64(555)).Return(model.Message{ID: 555, TaskID: 101, Sender: "agent", Metadata: datatypes.JSON(`{}`)}, nil)
		e.repo.EXPECT().UpdateMessageMetadata(ctx, int64(101), int64(555), gomock.Any()).Return(nil)
		e.repo.EXPECT().GetTask(ctx, memParent, int64(101), memUser).Return(row, nil)
		card := map[string]any{"messages": []any{map[string]any{"createSurface": map[string]any{"components": []any{
			map[string]any{"component": "Text", "text": "merged " + pr}}}}}}
		if err := c.UpdateMessageMetadata(ctx, 101, 555, card); err != nil {
			t.Fatal(err)
		}
		one(t, rec, pr)
	})

	// An update with no card tells only of what changed, not the message's
	// text and earlier card again: they were heard when written.
	t.Run("an update with no card", func(t *testing.T) {
		e := newEnv(t, model.Workspace{})
		c, rec := withObserver(e)
		old := `{"messages":[{"createSurface":{"components":[{"component":"Text","text":"` + pr + `"}]}}]}`
		e.repo.EXPECT().SystemGetMessage(ctx, int64(555)).Return(model.Message{ID: 555, TaskID: 101, Sender: "agent", Text: pr, Metadata: datatypes.JSON(old)}, nil)
		e.repo.EXPECT().UpdateMessageMetadata(ctx, int64(101), int64(555), gomock.Any()).Return(nil)
		e.repo.EXPECT().GetTask(ctx, memParent, int64(101), memUser).Return(row, nil)
		if err := c.UpdateMessageMetadata(ctx, 101, 555, map[string]any{"usage": 1}); err != nil {
			t.Fatal(err)
		}
		if len(rec.got) != 1 || rec.got[0].Text != "" || strings.Contains(string(rec.got[0].Metadata), pr) {
			t.Errorf("heard %+v", rec.got)
		}
	})

	// A message of another task, which the update does not reach, is not
	// heard as this task's.
	t.Run("another task's message", func(t *testing.T) {
		e := newEnv(t, model.Workspace{})
		c, rec := withObserver(e)
		e.repo.EXPECT().SystemGetMessage(ctx, int64(556)).Return(model.Message{ID: 556, TaskID: 202, Sender: "human", Text: "secret " + pr}, nil)
		e.repo.EXPECT().UpdateMessageMetadata(ctx, int64(101), int64(556), gomock.Any()).Return(nil)
		e.repo.EXPECT().GetTask(ctx, memParent, int64(101), memUser).Return(row, nil)
		card := map[string]any{"messages": []any{map[string]any{"createSurface": map[string]any{"components": []any{
			map[string]any{"component": "Text", "text": pr}}}}}}
		if err := c.UpdateMessageMetadata(ctx, 101, 556, card); err != nil {
			t.Fatal(err)
		}
		if len(rec.got) != 0 {
			t.Errorf("heard %+v", rec.got)
		}
	})
}
