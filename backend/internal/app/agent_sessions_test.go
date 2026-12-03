// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/golang/mock/gomock"
	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/internal/controller/agentlink"
	"github.com/agentrq/agentrq/backend/internal/controller/taskagent"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/agentrq/agentrq/backend/internal/service/kv"
	mock_repository "github.com/agentrq/agentrq/backend/internal/service/mocks/repository"
)

// newAgentSessionStore is a store over a mock repository, whose names are
// filed by a real taskagent controller over the same mock.
func newAgentSessionStore(t *testing.T) (agentSessionStore, *mock_repository.MockRepository, taskagent.Controller) {
	t.Helper()
	repo := mock_repository.NewMockRepository(gomock.NewController(t))
	names := taskagent.New(taskagent.Params{Repository: repo, KV: kv.New(), Interval: time.Hour})
	return agentSessionStore{repo: repo, names: names, workspaceID: memParent, owner: monoflake.ID(memUser).String()}, repo, names
}

// A session is saved as IDs, and read back with its model and level named.
func TestAgentSessionStoreSaveAndGet(t *testing.T) {
	s, repo, names := newAgentSessionStore(t)
	ctx := context.Background()
	var saved model.TaskAgentSession
	repo.EXPECT().SaveTaskAgentSession(ctx, gomock.Any(), memParent, memUser).DoAndReturn(
		func(_ context.Context, m model.TaskAgentSession, _, _ int64) error {
			saved = m
			return nil
		})
	if err := s.Save(ctx, 101, agentlink.Session{Agent: "claude-acp", SessionID: "s-1", Model: "opus", Effort: "high"}); err != nil {
		t.Fatal(err)
	}
	named := names.Register(ctx, entity.TaskAgent{Name: "claude-acp", Model: "opus"})
	if saved.ID != 101 || saved.SessionID != "s-1" || saved.AgentID != named.ID || saved.ModelID != named.ModelID ||
		saved.EffortID != names.RegisterEffort(ctx, "high") || time.Since(saved.UpdatedAt) > time.Minute {
		t.Fatalf("saved %+v, want task 101's session as IDs, stamped now", saved)
	}

	repo.EXPECT().GetTaskAgentSession(ctx, int64(101), memParent, memUser).Return(saved, nil).Times(2)
	got, ok := s.Get(ctx, 101, "claude-acp")
	if want := (agentlink.Session{Agent: "claude-acp", SessionID: "s-1", Model: "opus", Effort: "high"}); !ok || got != want {
		t.Fatalf("Get = %+v, %v; want %+v", got, ok, want)
	}
	if _, ok := s.Get(ctx, 101, "gemini"); ok {
		t.Fatal("another agent was handed the session")
	}
}

// A model or level whose name cannot be read leaves it empty: the session is
// still taken up.
func TestAgentSessionStoreGetWithoutNames(t *testing.T) {
	s, repo, names := newAgentSessionStore(t)
	ctx := context.Background()
	repo.EXPECT().GetTaskAgentSession(ctx, int64(101), memParent, memUser).Return(
		model.TaskAgentSession{ID: 101, AgentID: names.AgentID("claude-acp"), SessionID: "s-1", ModelID: 7, EffortID: 8}, nil)
	repo.EXPECT().ListAgentModels(ctx, []int64{7}).Return(nil, errors.New("database unavailable"))
	repo.EXPECT().ListAgentEfforts(ctx, []int64{8}).Return(nil, errors.New("database unavailable"))
	got, ok := s.Get(ctx, 101, "claude-acp")
	if want := (agentlink.Session{Agent: "claude-acp", SessionID: "s-1"}); !ok || got != want {
		t.Fatalf("Get = %+v, %v; want %+v", got, ok, want)
	}
}

// No session, or one that cannot be read, is none.
func TestAgentSessionStoreGetMisses(t *testing.T) {
	s, repo, _ := newAgentSessionStore(t)
	ctx := context.Background()
	repo.EXPECT().GetTaskAgentSession(ctx, int64(101), memParent, memUser).Return(model.TaskAgentSession{}, base.ErrNotFound)
	repo.EXPECT().GetTaskAgentSession(ctx, int64(102), memParent, memUser).Return(model.TaskAgentSession{}, errors.New("database unavailable"))
	for _, id := range []int64{101, 102} {
		if _, ok := s.Get(ctx, id, "claude-acp"); ok {
			t.Errorf("task %d: found a session, want none", id)
		}
	}
}
