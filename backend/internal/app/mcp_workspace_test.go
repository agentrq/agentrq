// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"

	"github.com/golang/mock/gomock"
	"github.com/mustafaturan/monoflake"
	"gorm.io/gorm"

	"github.com/agentrq/agentrq/backend/internal/data/model"
	mock_repository "github.com/agentrq/agentrq/backend/internal/service/mocks/repository"
)

type sqliteConn struct{ db *gorm.DB }

func (c sqliteConn) Conn(context.Context) *gorm.DB { return c.db }
func (c sqliteConn) Close(context.Context)         {}

type countingIDs struct{ n atomic.Int64 }

func (c *countingIDs) NextID() int64        { return 5000 + c.n.Add(1) }
func (c *countingIDs) NextIDString() string { return monoflake.ID(c.NextID()).String() }

const (
	memUser   = int64(482467435371298817)
	memParent = int64(10)
	memFork   = int64(20)
)

func TestMCPWorkspaceResolvesAForkToItsParent(t *testing.T) {
	ctrl := gomock.NewController(t)
	repo := mock_repository.NewMockRepository(ctrl)
	owner := monoflake.ID(memUser).String()

	repo.EXPECT().SystemGetWorkspace(gomock.Any(), memFork).Return(model.Workspace{ID: memFork, UserID: memUser, ForkOfID: memParent}, nil)
	w, gotOwner, content := mcpWorkspace(context.Background(), repo, memFork, "someone")
	if w.ID != memFork || gotOwner != owner || content != memParent {
		t.Errorf("a fork: %d, %s, %d; want %d, %s, %d", w.ID, gotOwner, content, memFork, owner, memParent)
	}

	repo.EXPECT().SystemGetWorkspace(gomock.Any(), memParent).Return(model.Workspace{ID: memParent, UserID: memUser}, nil)
	if _, _, content := mcpWorkspace(context.Background(), repo, memParent, "someone"); content != memParent {
		t.Errorf("a workspace: %d, want its own", content)
	}

	repo.EXPECT().SystemGetWorkspace(gomock.Any(), memFork).Return(model.Workspace{}, errRepo)
	if _, gotOwner, content := mcpWorkspace(context.Background(), repo, memFork, "someone"); gotOwner != "someone" || content != memFork {
		t.Errorf("unreadable: %s, %d; want the caller and itself", gotOwner, content)
	}
}

var errRepo = errors.New("database unavailable")
