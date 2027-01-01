// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package agenttask

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/golang/mock/gomock"
	"github.com/mustafaturan/monoflake"
	"gorm.io/datatypes"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/internal/data/attribution"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
)

// hearing is the env with the add-ons hearing its messages.
func hearing(t *testing.T) (env, *[]addon.Message) {
	e := newEnv(t, model.Workspace{})
	heard := &[]addon.Message{}
	e.c.Messages = func(_ context.Context, m addon.Message) { *heard = append(*heard, m) }
	return e, heard
}

// The add-ons hear the agent's reply, its edit, and a card it updates in
// place, put down to the agent that wrote it.
func TestTheAddOnsHearTheAgentsMessages(t *testing.T) {
	ctx := attribution.WithAgent(entity.WithAgentWorkspace(context.Background(), memParent), attribution.Agent{ID: 3})
	row := model.Task{ID: 101, WorkspaceID: memParent, UserID: memUser, Status: "ongoing"}

	e, heard := hearing(t)
	e.repo.EXPECT().SystemGetTask(gomock.Any(), int64(101)).Return(row, nil)
	e.ids.EXPECT().NextID().Return(int64(8))
	e.repo.EXPECT().CreateMessage(gomock.Any(), gomock.Any()).Return(nil)
	e.repo.EXPECT().GetTask(gomock.Any(), memParent, int64(101), memUser).Return(row, nil)
	if _, err := e.c.Reply(ctx, monoflake.ID(101).String(), "done", nil, nil); err != nil {
		t.Fatal(err)
	}
	want := addon.Message{ID: 8, TaskID: 101, UserID: memUser, WorkspaceID: memParent, Sender: "agent", Text: "done", ByWorkspaceID: memParent, AgentID: 3}
	if len(*heard) != 1 || !reflect.DeepEqual((*heard)[0], want) {
		t.Errorf("heard %+v, want %+v", *heard, want)
	}

	e, heard = hearing(t)
	e.repo.EXPECT().SystemGetTask(gomock.Any(), int64(101)).Return(row, nil)
	e.repo.EXPECT().EditMessage(gomock.Any(), int64(101), int64(555), gomock.Any()).DoAndReturn(func(_ context.Context, _, _ int64, f func(model.Message) (string, []byte, error)) error {
		_, _, err := f(model.Message{ID: 555, TaskID: 101, Sender: "agent", Text: "draft"})
		return err
	})
	e.repo.EXPECT().GetTask(gomock.Any(), memParent, int64(101), memUser).Return(row, nil)
	card := []byte(`{"type":"a2ui","surfaceId":"s"}`)
	if err := e.c.EditMessage(ctx, 101, 555, func(entity.Message) (string, []byte, error) { return "final", card, nil }); err != nil {
		t.Fatal(err)
	}
	if len(*heard) != 1 || (*heard)[0].ID != 555 || (*heard)[0].Text != "final" || string((*heard)[0].Card) != string(card) {
		t.Errorf("heard the edit as %+v", *heard)
	}

	// A card updated in place carries only the card; any other update, or
	// one of another task's message, is not heard.
	e, heard = hearing(t)
	stored := model.Message{ID: 555, TaskID: 101, Sender: "agent", ByWorkspaceID: memParent, AgentID: 4, Text: "card", Metadata: datatypes.JSON(`{"type":"a2ui","surfaceId":"s"}`)}
	e.repo.EXPECT().MergeMessageMetadata(gomock.Any(), int64(101), int64(555), gomock.Any()).DoAndReturn(merges(stored, new(string))).Times(2)
	e.repo.EXPECT().MergeMessageMetadata(gomock.Any(), int64(102), int64(555), gomock.Any()).Return(model.Message{}, base.ErrNotFound)
	e.repo.EXPECT().GetTask(gomock.Any(), memParent, int64(101), memUser).Return(row, nil).Times(2)
	if err := e.c.UpdateMessageMetadata(ctx, 101, 555, map[string]any{"type": "a2ui", "surfaceId": "s", "messages": []int{1}}); err != nil {
		t.Fatal(err)
	}
	if err := e.c.UpdateMessageMetadata(ctx, 101, 555, map[string]any{"sessionEnded": true}); err != nil {
		t.Fatal(err)
	}
	if err := e.c.UpdateMessageMetadata(ctx, 102, 555, map[string]any{"type": "a2ui"}); !errors.Is(err, base.ErrNotFound) {
		t.Fatalf("another task's message: %v", err)
	}
	want = addon.Message{ID: 555, TaskID: 101, UserID: memUser, WorkspaceID: memParent, Sender: "agent", ByWorkspaceID: memParent, AgentID: 4}
	if len(*heard) != 1 || string((*heard)[0].Card) != `{"messages":[1],"surfaceId":"s","type":"a2ui"}` {
		t.Fatalf("heard the updates as %+v", *heard)
	}
	(*heard)[0].Card = nil
	if !reflect.DeepEqual((*heard)[0], want) {
		t.Errorf("heard %+v, want %+v", (*heard)[0], want)
	}
}
