// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"context"
	"encoding/base64"
	"errors"
	"io/fs"
	"path/filepath"
	"strings"
	"testing"

	"github.com/golang/mock/gomock"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/service/storage"
)

// A file of the limit is stored, and one a byte larger is not, nor what came
// with it.
func TestSaveAttachments_HoldsEachFileToTheLimit(t *testing.T) {
	most := entity.AttachmentMaxBytes()
	file := func(n int) entity.Attachment {
		return entity.Attachment{Filename: "big.bin", Data: base64.StdEncoding.EncodeToString(make([]byte, n))}
	}
	raw := make([]byte, most+1)
	for name, tc := range map[string]struct {
		atts []entity.Attachment
		fits bool
	}{
		"each at the limit":      {[]entity.Attachment{file(most), file(most)}, true},
		"the second over it":     {[]entity.Attachment{file(1), file(most + 1)}, false},
		"a download over it":     {[]entity.Attachment{{Filename: "big.bin", Raw: &raw}}, false},
		"in lines, at the limit": {[]entity.Attachment{{Data: strings.Join(strings.SplitAfter(file(most).Data, "AAAAAAAA"), "\n")}}, true},
	} {
		t.Run(name, func(t *testing.T) {
			e := newTestController(t)
			e.idgen.EXPECT().NextID().Return(int64(62)).AnyTimes()
			dir := t.TempDir()
			store, err := storage.NewNestedPublic(dir, filesURL)
			if err != nil {
				t.Fatal(err)
			}
			err = SaveAttachments(store, e.idgen, 1, 2, tc.atts)
			var tooLarge *entity.AttachmentTooLargeError
			if tc.fits && err != nil || !tc.fits && (!errors.As(err, &tooLarge) || tooLarge.Name != "big.bin" || tooLarge.Size != int64(most+1)) {
				t.Fatalf("answered %v", err)
			}
			files := 0
			_ = filepath.WalkDir(dir, func(_ string, d fs.DirEntry, _ error) error {
				if d != nil && !d.IsDir() {
					files++
				}
				return nil
			})
			if (files > 0) != tc.fits {
				t.Errorf("%d files stored", files)
			}
		})
	}
}

// Nothing is written of a task or a message whose file is too large.
func TestAFileTooLargeRefusesItsTaskAndMessage(t *testing.T) {
	atts := []entity.Attachment{{Filename: "big.bin", Data: base64.StdEncoding.EncodeToString(make([]byte, entity.AttachmentMaxBytes()+1))}}
	for name, call := range map[string]func(c Controller) error{
		"create": func(c Controller) error {
			_, err := c.CreateTask(context.Background(), entity.CreateTaskRequest{UserID: testUserIDStr, Task: entity.Task{WorkspaceID: 1, Title: "t", CreatedBy: "human", Assignee: "human", Attachments: atts}})
			return err
		},
		"respond": func(c Controller) error {
			_, err := c.RespondToTask(context.Background(), entity.RespondToTaskRequest{WorkspaceID: 1, TaskID: 2, UserID: testUserIDStr, Action: "text", Text: "hi", Attachments: atts})
			return err
		},
		"reply": func(c Controller) error {
			_, err := c.ReplyToTask(context.Background(), entity.ReplyToTaskRequest{WorkspaceID: 1, TaskID: 2, UserID: testUserIDStr, Text: "hi", Attachments: atts})
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			e := newTestController(t)
			e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(1), gomock.Any()).Return(model.Workspace{ID: 1, UserID: testUserID}, nil).AnyTimes()
			e.repo.EXPECT().GetTaskRow(gomock.Any(), int64(1), int64(2), gomock.Any()).Return(model.Task{ID: 2, WorkspaceID: 1, UserID: testUserID, Status: "ongoing"}, nil).AnyTimes()
			e.idgen.EXPECT().NextID().Return(int64(62)).AnyTimes()
			var tooLarge *entity.AttachmentTooLargeError
			if err := call(e.controller); !errors.As(err, &tooLarge) {
				t.Errorf("answered %v", err)
			}
		})
	}
}
