// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package agenttask

import (
	"context"
	"sync/atomic"
	"testing"

	"github.com/golang/mock/gomock"
	"github.com/mustafaturan/monoflake"
	"gorm.io/datatypes"

	"github.com/agentrq/agentrq/backend/internal/controller/issuelink"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
)

// copied records the links each copy was given.
type copied struct{ got []base.IssueLinkCopy }

func (c *copied) CopyIssueLinks(_ context.Context, in base.IssueLinkCopy) (int64, int, error) {
	c.got = append(c.got, in)
	return 1, 0, nil
}

type linkIDs struct{ n atomic.Int64 }

func (s *linkIDs) NextID() int64 { return 900 + s.n.Add(1) }

// withLinks is e's controller copying links into the returned record.
func withLinks(e env) (Controller, *copied) {
	rec := &copied{}
	c := e.c
	c.Links = issuelink.New(issuelink.Params{Repository: rec, IDGen: &linkIDs{}, Origin: "https://x.io"})
	return c, rec
}

// A reply, an edit and a card updated in place on a task working on an
// issue each give the issue the links they hold, as the agent's.
func TestMessagesOnAnIssueCopyTheirLinks(t *testing.T) {
	ctx := context.Background()
	row := model.Task{ID: 101, WorkspaceID: memParent, UserID: memUser, Status: "ongoing", IssueID: 30}
	pr := "https://github.com/o/r/pull/7"
	// one checks the issue was given url once, from the task, written by
	// workspace ws.
	one := func(t *testing.T, rec *copied, url string, ws int64) {
		t.Helper()
		if len(rec.got) != 1 || rec.got[0].IssueID != 30 || len(rec.got[0].Links) != 1 || rec.got[0].Links[0].URL != url {
			t.Fatalf("copied %+v", rec.got)
		}
		if l := rec.got[0].Links[0]; l.FromTaskID != 101 || l.ByWorkspaceID != ws {
			t.Errorf("the link %+v", l)
		}
	}

	t.Run("a reply", func(t *testing.T) {
		e := newEnv(t, model.Workspace{})
		c, rec := withLinks(e)
		e.repo.EXPECT().SystemGetTask(gomock.Any(), int64(101)).Return(row, nil)
		e.ids.EXPECT().NextID().Return(int64(8))
		e.repo.EXPECT().CreateMessage(gomock.Any(), gomock.Any()).Return(nil)
		e.repo.EXPECT().GetTask(gomock.Any(), memParent, int64(101), memUser).Return(row, nil)
		if _, err := c.Reply(ctx, monoflake.ID(101).String(), "opened "+pr, nil, nil); err != nil {
			t.Fatal(err)
		}
		one(t, rec, pr, memParent)
	})

	t.Run("an edit", func(t *testing.T) {
		e := newEnv(t, model.Workspace{})
		c, rec := withLinks(e)
		e.repo.EXPECT().SystemGetTask(ctx, int64(101)).Return(row, nil)
		e.repo.EXPECT().EditMessage(ctx, int64(101), int64(555), gomock.Any()).DoAndReturn(func(_ context.Context, _, _ int64, f func(model.Message) (string, []byte, error)) error {
			_, _, err := f(model.Message{ID: 555, TaskID: 101, Sender: "agent", Text: "old"})
			return err
		})
		e.repo.EXPECT().GetTask(ctx, memParent, int64(101), memUser).Return(row, nil)
		if err := c.EditMessage(ctx, 101, 555, func(entity.Message) (string, []byte, error) { return "now " + pr, nil, nil }); err != nil {
			t.Fatal(err)
		}
		one(t, rec, pr, 0)
	})

	t.Run("a card updated in place", func(t *testing.T) {
		e := newEnv(t, model.Workspace{})
		c, rec := withLinks(e)
		e.repo.EXPECT().SystemGetMessage(ctx, int64(555)).Return(model.Message{ID: 555, TaskID: 101, Sender: "agent", Metadata: datatypes.JSON(`{}`)}, nil)
		e.repo.EXPECT().UpdateMessageMetadata(ctx, int64(101), int64(555), gomock.Any()).Return(nil)
		e.repo.EXPECT().GetTask(ctx, memParent, int64(101), memUser).Return(row, nil)
		card := map[string]any{"messages": []any{map[string]any{"createSurface": map[string]any{"components": []any{
			map[string]any{"component": "Text", "text": "merged " + pr}}}}}}
		if err := c.UpdateMessageMetadata(ctx, 101, 555, card); err != nil {
			t.Fatal(err)
		}
		one(t, rec, pr, 0)
	})

	// An update with no card copies nothing again: the message's text and
	// its earlier card were copied when written.
	t.Run("an update with no card", func(t *testing.T) {
		e := newEnv(t, model.Workspace{})
		c, rec := withLinks(e)
		old := `{"messages":[{"createSurface":{"components":[{"component":"Text","text":"` + pr + `"}]}}]}`
		e.repo.EXPECT().SystemGetMessage(ctx, int64(555)).Return(model.Message{ID: 555, TaskID: 101, Sender: "agent", Text: pr, Metadata: datatypes.JSON(old)}, nil)
		e.repo.EXPECT().UpdateMessageMetadata(ctx, int64(101), int64(555), gomock.Any()).Return(nil)
		e.repo.EXPECT().GetTask(ctx, memParent, int64(101), memUser).Return(row, nil)
		if err := c.UpdateMessageMetadata(ctx, 101, 555, map[string]any{"usage": 1}); err != nil {
			t.Fatal(err)
		}
		if len(rec.got) != 0 {
			t.Errorf("copied %+v", rec.got)
		}
	})

	// A message of another task, which the update does not reach, gives
	// this task's issue none of its links.
	t.Run("another task's message", func(t *testing.T) {
		e := newEnv(t, model.Workspace{})
		c, rec := withLinks(e)
		e.repo.EXPECT().SystemGetMessage(ctx, int64(556)).Return(model.Message{ID: 556, TaskID: 202, Sender: "human", Text: "secret " + pr}, nil)
		e.repo.EXPECT().UpdateMessageMetadata(ctx, int64(101), int64(556), gomock.Any()).Return(nil)
		e.repo.EXPECT().GetTask(ctx, memParent, int64(101), memUser).Return(row, nil)
		card := map[string]any{"messages": []any{map[string]any{"createSurface": map[string]any{"components": []any{
			map[string]any{"component": "Text", "text": pr}}}}}}
		if err := c.UpdateMessageMetadata(ctx, 101, 556, card); err != nil {
			t.Fatal(err)
		}
		if len(rec.got) != 0 {
			t.Errorf("copied %+v", rec.got)
		}
	})
}
