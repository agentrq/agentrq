// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"context"
	"testing"

	"github.com/agentrq/agentrq/backend/internal/data/model"
	mock_idgen "github.com/agentrq/agentrq/backend/internal/service/mocks/idgen"
	mock_image "github.com/agentrq/agentrq/backend/internal/service/mocks/image"
	mock_pubsub "github.com/agentrq/agentrq/backend/internal/service/mocks/pubsub"
	mock_repo "github.com/agentrq/agentrq/backend/internal/service/mocks/repository"
	mock_storage "github.com/agentrq/agentrq/backend/internal/service/mocks/storage"
	"github.com/agentrq/agentrq/backend/internal/service/pubsub"
	"github.com/golang/mock/gomock"
	"github.com/mustafaturan/monoflake"
)

type testEnv struct {
	controller Controller
	repo       *mock_repo.MockRepository
	idgen      *mock_idgen.MockService
	storage    *mock_storage.MockService
	image      *mock_image.MockService
	pubsub     *mock_pubsub.MockService
	// number and numberErr are the account's number, as the repository
	// answers it.
	number    int64
	numberErr error
}

func newTestController(t *testing.T) *testEnv {
	t.Helper()
	ctrl := gomock.NewController(t)
	repo := mock_repo.NewMockRepository(ctrl)
	idgen := mock_idgen.NewMockService(ctrl)
	stor := mock_storage.NewMockService(ctrl)
	img := mock_image.NewMockService(ctrl)
	psSvc := mock_pubsub.NewMockService(ctrl)

	// Default expectation for PubSub Publish since it's called on almost every write
	psSvc.EXPECT().Publish(gomock.Any(), gomock.Any()).Return(&pubsub.PublishResponse{}, nil).AnyTimes()

	repo.EXPECT().MergedWorkspaceIDs(gomock.Any(), gomock.Any(), gomock.Any()).Return(nil, nil).AnyTimes()

	c := New(Params{
		IDGen:      idgen,
		Repository: repo,
		Storage:    stor,
		Image:      img,
		PubSub:     psSvc,
	})

	env := &testEnv{
		controller: c,
		repo:       repo,
		idgen:      idgen,
		storage:    stor,
		image:      img,
		pubsub:     psSvc,
	}
	repo.EXPECT().AgentTokenNumber(gomock.Any(), gomock.Any()).
		DoAndReturn(func(context.Context, int64) (int64, error) { return env.number, env.numberErr }).AnyTimes()
	// No task waits on another, but in the tests of those that do, which have a
	// database of their own.
	repo.EXPECT().ListTaskBlockers(gomock.Any(), gomock.Any(), gomock.Any()).AnyTimes()
	repo.EXPECT().CountOpenBlockers(gomock.Any(), gomock.Any()).AnyTimes()
	repo.EXPECT().ListWaitingTasks(gomock.Any(), gomock.Any()).AnyTimes()
	return env
}

const (
	testUserIDStr = "12345"
)

var testUserID = monoflake.IDFromBase62(testUserIDStr).Int64()

func activeWorkspace() model.Workspace {
	return model.Workspace{ID: 1, UserID: testUserID, Name: "ws"}
}
