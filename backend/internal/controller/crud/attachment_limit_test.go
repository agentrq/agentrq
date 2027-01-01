// Copyright 2027 Contextual, Inc. https://agentrq.com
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
	"time"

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

// secondFails stores one file, and notes what is there.
type secondFails struct {
	storage.Service
	there map[string]bool
}

func (s *secondFails) Save(key, _ string) error {
	s.there[key] = true
	if len(s.there) > 1 {
		return errors.New("the bucket did not answer")
	}
	return nil
}

func (s *secondFails) Delete(key string) error { delete(s.there, key); return nil }

// A message never names a file nobody can open: with one that is not stored,
// none is.
func TestAFileThatIsNotStoredLeavesNone(t *testing.T) {
	e := newTestController(t)
	next := int64(62)
	e.idgen.EXPECT().NextID().DoAndReturn(func() int64 { next++; return next }).AnyTimes()
	store := &secondFails{there: map[string]bool{}}
	if err := SaveAttachments(store, e.idgen, 1, 2, []entity.Attachment{{Data: "eA=="}, {Data: "eA=="}, {Data: "eA=="}}); !errors.Is(err, entity.ErrAttachmentNotStored) || len(store.there) != 0 {
		t.Errorf("answered %v, and left %v", err, store.there)
	}
	files, err := storage.NewNested(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := SaveAttachments(files, e.idgen, 1, 2, []entity.Attachment{{Data: "not base64!"}}); !errors.Is(err, entity.ErrAttachmentNotBase64) {
		t.Errorf("answered %v", err)
	}
}

func TestLargerAttachmentsHaveLongerInABucket(t *testing.T) {
	old := entity.AttachmentMaxMB
	t.Cleanup(func() { entity.AttachmentMaxMB = old })
	for mb, want := range map[int]time.Duration{1: 30 * time.Second, 4: 30 * time.Second, 16: 2 * time.Minute} {
		if entity.AttachmentMaxMB = mb; AttachmentStoredWithin() != want {
			t.Errorf("%d MB may take %v, want %v", mb, AttachmentStoredWithin(), want)
		}
	}
}
