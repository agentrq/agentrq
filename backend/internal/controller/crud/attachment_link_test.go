// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/mustafaturan/monoflake"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/agentrq/agentrq/backend/internal/service/storage"
	"github.com/agentrq/agentrq/backend/storedlink"
	"github.com/golang/mock/gomock"
	"gorm.io/datatypes"
)

const filesURL = "https://agentrq.example/storage/artifacts"

// newPublicStore is a local store linked through the public file routes.
func newPublicStore(t *testing.T) storage.Service {
	t.Helper()
	s, err := storage.NewNestedPublic(t.TempDir(), filesURL)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestSaveAttachments_LinksAndDropsCallerURLs(t *testing.T) {
	e := newTestController(t)
	e.idgen.EXPECT().NextID().Return(int64(62))
	store := newPublicStore(t)
	if err := store.Save(storage.AttachmentKey(1, 2, "kept"), "cG5n"); err != nil {
		t.Fatal(err)
	}
	atts := []entity.Attachment{
		{ID: "mine", Filename: "a.png", MimeType: "image/png", Data: "cG5n", URL: "https://evil.example/a"},
		// No data, so nothing is stored: the link the caller made up still
		// goes, and the id stays as the task has a file under it.
		{ID: "kept", Filename: "b.png", URL: "https://evil.example/b"},
		{Filename: "c.png"},
	}
	SaveAttachments(store, e.idgen, 1, 2, atts)
	// A fresh server-made id, never the caller's.
	id := atts[0].ID
	if id != "00000000010" {
		t.Fatalf("id %q", id)
	}
	want := []entity.Attachment{
		{ID: id, Filename: "a.png", MimeType: "image/png", URL: filesURL + "/w-00000000001/00000000002/" + id},
		{ID: "kept", Filename: "b.png"},
		{Filename: "c.png"},
	}
	if !reflect.DeepEqual(atts, want) {
		t.Fatalf("got %#v, want %#v", atts, want)
	}
	if raw, err := storage.LoadAttachment(store, 1, 2, id); err != nil || string(raw) != "png" {
		t.Errorf("stored under the task: %q, %v", raw, err)
	}
}

// An id sent with no data for a file the task does not have is replaced, and
// deleting the task's attachments then touches nothing outside its folder.
func TestSaveAttachments_DropsAnIDTheTaskHasNoFileFor(t *testing.T) {
	e := newTestController(t)
	dir := t.TempDir()
	flat, err := storage.New(dir)
	if err != nil {
		t.Fatal(err)
	}
	nested, err := storage.NewNested(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	store := storage.WithFallback(nested, flat)
	// Kept flat, as before keys named the task.
	if err := flat.Save("0OtherFile1", "cG5n"); err != nil {
		t.Fatal(err)
	}
	ids := []string{"0OtherFile1", strings.Repeat("a", 300), "artifacts", "../x"}
	atts := make([]entity.Attachment, len(ids))
	for i, id := range ids {
		atts[i] = entity.Attachment{ID: id}
		e.idgen.EXPECT().NextID().Return(int64(62 + i))
	}
	SaveAttachments(store, e.idgen, 1, 2, atts)
	for i, a := range atts {
		if a.ID != monoflake.ID(62+i).String() {
			t.Errorf("%q kept as %q", ids[i], a.ID)
		}
		storage.DeleteAttachment(store, 1, 2, a.ID)
	}
	if _, err := flat.LoadRaw("0OtherFile1"); err != nil {
		t.Errorf("the flat file: %v", err)
	}
}

func TestCopyAttachments_KeepsThePublicLink(t *testing.T) {
	e := newTestController(t)
	c := e.controller.(*controller)
	store := newPublicStore(t)
	c.storage = store
	if err := store.Save(storage.AttachmentKey(1, 2, "src"), "cG5n"); err != nil {
		t.Fatal(err)
	}
	e.idgen.EXPECT().NextID().Return(int64(63))
	// Task 2's attachment is copied into the fork, task 3, in the same workspace.
	out, keys := c.copyAttachments(1, 2, 3, attJSON(t, entity.Attachment{ID: "src", Filename: "a.png", MimeType: "image/png", URL: "https://cdn.example.com/attachments/w-00000000001/00000000002/src"}))
	var got []entity.Attachment
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].ID != "00000000011" {
		t.Fatalf("got %#v", got)
	}
	key := "w-00000000001/00000000003/" + got[0].ID
	want := []entity.Attachment{{ID: got[0].ID, Filename: "a.png", MimeType: "image/png", URL: filesURL + "/" + key}}
	if !reflect.DeepEqual(got, want) || !reflect.DeepEqual(keys, []string{key}) {
		t.Fatalf("got %#v %v", got, keys)
	}
}

// GetPublicFile looks up nothing that is not a key the server makes, even
// when the handler in front of it has been bypassed.
func TestGetPublicFile(t *testing.T) {
	e := newTestController(t)
	c := e.controller.(*controller)
	atts, skills := newPublicStore(t), newPublicStore(t)
	c.storage, c.skillStorage = atts, skills
	attKey := storage.AttachmentKey(1, 2, monoflake.ID(3).String())
	skillKey := "u-00000000001/skill-00000000002/" + monoflake.ID(4).String()
	if err := atts.Save(attKey, "iVBORw0KGgoK"); err != nil { // a PNG signature
		t.Fatal(err)
	}
	if err := skills.Save(skillKey, "PGI+"); err != nil { // "<b>"
		t.Fatal(err)
	}
	ctx := context.Background()

	got, err := c.GetPublicFile(ctx, entity.GetPublicFileRequest{Kind: entity.PublicFileArtifacts, Key: attKey})
	if err != nil || got.ContentType != "image/png" {
		t.Fatalf("attachment: %+v, %v", got, err)
	}
	got, err = c.GetPublicFile(ctx, entity.GetPublicFileRequest{Kind: entity.PublicFileSkills, Key: skillKey})
	if err != nil || string(got.Data) != "<b>" || got.ContentType != "text/plain; charset=utf-8" {
		t.Fatalf("skill: %+v, %v", got, err)
	}

	for _, req := range []entity.GetPublicFileRequest{
		{Kind: "other", Key: attKey},
		{Kind: entity.PublicFileArtifacts, Key: skillKey},
		{Kind: entity.PublicFileSkills, Key: attKey},
		{Kind: entity.PublicFileArtifacts, Key: "../" + attKey},
		{Kind: entity.PublicFileArtifacts, Key: attKey + "/"},
		{Kind: entity.PublicFileArtifacts, Key: storage.AttachmentKey(1, 2, "0000000003")},
		{Kind: entity.PublicFileArtifacts, Key: storage.AttachmentKey(1, 2, "00000000003-abcdef")},
		// The right shape, but nothing there.
		{Kind: entity.PublicFileArtifacts, Key: storage.AttachmentKey(1, 2, monoflake.ID(5).String())},
	} {
		if _, err := c.GetPublicFile(ctx, req); !errors.Is(err, base.ErrNotFound) {
			t.Errorf("%+v: %v", req, err)
		}
	}
}

func TestGetAttachment_LinkOnlySkipsTheFile(t *testing.T) {
	e := newTestController(t)
	task := model.Task{ID: 10, WorkspaceID: 1, Messages: []model.Message{
		{ID: 1},
		{ID: 2, Attachments: datatypes.JSON(`not json`)},
		{ID: 3, Attachments: attJSON(t, entity.Attachment{ID: "other"}, entity.Attachment{ID: "a", Filename: "a.png", MimeType: "image/png", URL: "https://l/a"})},
	}}
	e.repo.EXPECT().GetTask(gomock.Any(), int64(1), int64(10), testUserID).Return(task, nil).Times(2)
	req := entity.GetAttachmentRequest{WorkspaceID: 1, TaskID: 10, AttachmentID: "a", UserID: testUserIDStr, LinkOnly: true}

	// No storage call is expected: gomock fails the test if one is made.
	got, err := e.controller.GetAttachment(context.Background(), req)
	if err != nil || got.URL != "https://l/a" || got.Filename != "a.png" || got.Data != nil {
		t.Fatalf("got %+v, %v", got, err)
	}

	// Asked for the content, it reads the file too.
	expectOwnWorkspace(e, 1)
	e.storage.EXPECT().LoadRaw(storage.AttachmentKey(1, 10, "a")).Return([]byte("png"), nil)
	req.LinkOnly = false
	if got, err := e.controller.GetAttachment(context.Background(), req); err != nil || string(got.Data) != "png" || got.URL != "https://l/a" {
		t.Fatalf("got %+v, %v", got, err)
	}
}

// A link saved at a bucket that is private now is handed out at the server.
func TestGetAttachment_MovesALinkSavedAtTheBucket(t *testing.T) {
	storedlink.SetMoves(storedlink.Move{From: "https://s3/b", To: "https://app/storage"})
	defer storedlink.SetMoves()
	e := newTestController(t)
	task := model.Task{ID: 10, WorkspaceID: 1, Attachments: attJSON(t, entity.Attachment{ID: "a", URL: "https://s3/b/artifacts/w-1/10/a"})}
	e.repo.EXPECT().GetTask(gomock.Any(), int64(1), int64(10), testUserID).Return(task, nil)
	got, err := e.controller.GetAttachment(context.Background(), entity.GetAttachmentRequest{WorkspaceID: 1, TaskID: 10, AttachmentID: "a", UserID: testUserIDStr, LinkOnly: true})
	if err != nil || got.URL != "https://app/storage/artifacts/w-1/10/a" {
		t.Fatalf("got %+v, %v", got, err)
	}
}
