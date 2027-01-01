// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"context"
	"errors"
	"testing"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	mock_pubsub "github.com/agentrq/agentrq/backend/internal/service/mocks/pubsub"
	mock_storage "github.com/agentrq/agentrq/backend/internal/service/mocks/storage"
	"github.com/golang/mock/gomock"
)

// A creation that fails takes the files saved for it along, unless the task
// may be there all the same and names them.
func TestAFailedCreationLeavesNoFiles(t *testing.T) {
	for name, tc := range map[string]struct {
		err     error
		deletes int
	}{
		"refused":       {entity.ErrInvalidAssignee, 1},
		"maybe created": {entity.MayBeStoredError{Err: errors.New("connection lost")}, 0},
	} {
		t.Run(name, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			store := mock_storage.NewMockService(ctrl)
			store.EXPECT().Save(gomock.Any(), gomock.Any()).Return(nil)
			store.EXPECT().Delete(gomock.Any()).Return(nil).Times(tc.deletes)
			events := mock_pubsub.NewMockService(ctrl)
			events.EXPECT().Publish(gomock.Any(), gomock.Any()).AnyTimes()
			ps := &WorkspaceServer{
				pubsub:      events,
				workspaceID: 100,
				idgen:       &fakeIDs{},
				storage:     store,
				createTask: func(context.Context, entity.Task) (entity.Task, error) {
					return entity.Task{}, tc.err
				},
			}
			res, _, err := ps.handleCreateTask(context.Background(), nil, CreateTaskParams{
				Title: "t", Body: "b",
				Attachments: []AttachmentParam{{Filename: "a.txt", MimeType: "text/plain", Data: "aGVsbG8="}},
			})
			if err != nil || !res.IsError {
				t.Fatalf("%v, %v", res, err)
			}
		})
	}
}
