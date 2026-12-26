// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"context"
	"encoding/base64"
	"errors"
	"io/fs"
	"reflect"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/golang/mock/gomock"
	"github.com/mustafaturan/monoflake"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	mock_idgen "github.com/agentrq/agentrq/backend/internal/service/mocks/idgen"
	mock_pubsub "github.com/agentrq/agentrq/backend/internal/service/mocks/pubsub"
	mock_repo "github.com/agentrq/agentrq/backend/internal/service/mocks/repository"
	mock_storage "github.com/agentrq/agentrq/backend/internal/service/mocks/storage"
	"github.com/agentrq/agentrq/backend/internal/service/pubsub"
	"github.com/agentrq/agentrq/backend/internal/service/s3"
	"github.com/agentrq/agentrq/backend/internal/service/storage"
)

const (
	resetOldID  = int64(1)
	resetNewID  = int64(99)
	resetForkID = int64(5)
)

type resetEnv struct {
	controller Controller
	repo       *mock_repo.MockRepository
	storage    *mock_storage.MockService
	events     *[]entity.CRUDEvent
}

func newResetEnv(t *testing.T) *resetEnv {
	t.Helper()
	ctrl := gomock.NewController(t)
	repo := mock_repo.NewMockRepository(ctrl)
	idgen := mock_idgen.NewMockService(ctrl)
	stor := mock_storage.NewMockService(ctrl)
	psSvc := mock_pubsub.NewMockService(ctrl)
	events := &[]entity.CRUDEvent{}
	psSvc.EXPECT().Publish(gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ context.Context, req pubsub.PublishRequest) (*pubsub.PublishResponse, error) {
			if e, ok := req.Event.(entity.CRUDEvent); ok {
				*events = append(*events, e)
			}
			return &pubsub.PublishResponse{}, nil
		}).AnyTimes()
	idgen.EXPECT().NextID().Return(resetNewID).AnyTimes()
	return &resetEnv{
		controller: New(Params{IDGen: idgen, Repository: repo, Storage: stor, PubSub: psSvc}),
		repo:       repo,
		storage:    stor,
		events:     events,
	}
}

func (e *resetEnv) reset() (*entity.ResetWorkspaceIDResponse, error) {
	return e.controller.ResetWorkspaceID(context.Background(), entity.ResetWorkspaceIDRequest{ID: resetOldID, UserID: testUserIDStr})
}

func (e *resetEnv) expectNoEvent(t *testing.T) {
	t.Helper()
	if len(*e.events) != 0 {
		t.Errorf("a failed reset published %+v, want nothing", *e.events)
	}
}

var (
	errStorage = errors.New("S3 unavailable")
	errDB      = errors.New("database unavailable")
	fileData   = []byte("png bytes")
	fileBase64 = base64.StdEncoding.EncodeToString(fileData)
)

func TestResetWorkspaceID_MovesTheWorkspaceAndTheFilesKeptUnderIt(t *testing.T) {
	e := newResetEnv(t)
	e.repo.EXPECT().GetWorkspace(gomock.Any(), resetOldID, testUserID).Return(activeWorkspace(), nil)
	e.repo.EXPECT().ListForks(gomock.Any(), resetOldID, testUserID).Return([]model.Workspace{{ID: resetForkID, ForkOfID: resetOldID}}, nil)
	e.repo.EXPECT().GetWorkspaceAttachments(gomock.Any(), resetOldID).Return([]model.TaskAttachment{
		{TaskID: 2, ID: "a1", MimeType: "image/png"},
		{TaskID: 3, ID: "legacy", MimeType: "image/png"},
	}, nil)
	// A fork's task keeps its files under the parent.
	e.repo.EXPECT().GetWorkspaceAttachments(gomock.Any(), resetForkID).Return([]model.TaskAttachment{{TaskID: 6, ID: "a3", MimeType: "image/png"}}, nil)
	gomock.InOrder(
		e.storage.EXPECT().LoadRaw(storage.AttachmentKey(resetOldID, 2, "a1")).Return(fileData, nil),
		e.storage.EXPECT().Save(storage.AttachmentKey(resetNewID, 2, "a1"), fileBase64).Return(nil),
		// Kept under its bare id, which the new id finds just the same.
		e.storage.EXPECT().LoadRaw(storage.AttachmentKey(resetOldID, 3, "legacy")).Return(nil, fs.ErrNotExist),
		e.storage.EXPECT().LoadRaw(storage.AttachmentKey(resetOldID, 6, "a3")).Return(fileData, nil),
		e.storage.EXPECT().Save(storage.AttachmentKey(resetNewID, 6, "a3"), fileBase64).Return(nil),
		// The rows listed one attached meanwhile, one that is missing still,
		// and the late one twice over.
		e.repo.EXPECT().ResetWorkspaceID(gomock.Any(), resetOldID, resetNewID, testUserID).Return([]model.TaskAttachment{
			{TaskID: 2, ID: "a1", MimeType: "image/png"},
			{TaskID: 3, ID: "legacy", MimeType: "image/png"},
			{TaskID: 4, ID: "late", MimeType: "image/png"},
			{TaskID: 4, ID: "late", MimeType: "image/png"},
		}, nil),
		e.storage.EXPECT().LoadRaw(storage.AttachmentKey(resetOldID, 4, "late")).Return(fileData, nil),
		e.storage.EXPECT().Save(storage.AttachmentKey(resetNewID, 4, "late"), fileBase64).Return(nil),
		e.storage.EXPECT().Delete(storage.AttachmentKey(resetOldID, 2, "a1")).Return(nil),
		e.storage.EXPECT().Delete(storage.AttachmentKey(resetOldID, 6, "a3")).Return(nil),
		e.storage.EXPECT().Delete(storage.AttachmentKey(resetOldID, 4, "late")).Return(nil),
	)

	rs, err := e.reset()
	if err != nil {
		t.Fatalf("reset: %v", err)
	}
	if rs.ID != resetNewID || !reflect.DeepEqual(rs.ForkIDs, []int64{resetForkID}) {
		t.Errorf("the reset answered id %d and forks %v, want id %d and forks [%d]", rs.ID, rs.ForkIDs, resetNewID, resetForkID)
	}
	if len(*e.events) != 1 {
		t.Fatalf("the reset published %d events, want exactly 1: %+v", len(*e.events), *e.events)
	}
	ev := (*e.events)[0]
	want := entity.CRUDEvent{Action: entity.ActionWorkspaceResetID, WorkspaceID: resetNewID, UserID: testUserID,
		ResourceType: entity.ResourceWorkspace, ResourceID: resetNewID, Actor: entity.ActorHuman, Origin: entity.OriginAPI}
	if ev != want {
		t.Errorf("the reset published %+v, want %+v", ev, want)
	}
}

func TestResetWorkspaceID_AForkMovesNoFiles(t *testing.T) {
	e := newResetEnv(t)
	e.repo.EXPECT().GetWorkspace(gomock.Any(), resetOldID, testUserID).Return(model.Workspace{ID: resetOldID, UserID: testUserID, ForkOfID: 7}, nil)
	e.repo.EXPECT().ResetWorkspaceID(gomock.Any(), resetOldID, resetNewID, testUserID).Return(nil, nil)

	rs, err := e.reset()
	if err != nil {
		t.Fatalf("reset: %v", err)
	}
	if rs.ID != resetNewID || len(rs.ForkIDs) != 0 {
		t.Errorf("the reset answered id %d and forks %v, want id %d and no forks", rs.ID, rs.ForkIDs, resetNewID)
	}
}

func TestResetWorkspaceID_AWorkspaceNotFoundIsReturned(t *testing.T) {
	e := newResetEnv(t)
	notFound := errors.New("workspace not found")
	e.repo.EXPECT().GetWorkspace(gomock.Any(), resetOldID, testUserID).Return(model.Workspace{}, notFound)

	if _, err := e.reset(); !errors.Is(err, notFound) {
		t.Fatalf("the reset returned %v, want %v", err, notFound)
	}
	e.expectNoEvent(t)
}

func TestResetWorkspaceID_ForksThatCannotBeListedStopTheReset(t *testing.T) {
	e := newResetEnv(t)
	e.repo.EXPECT().GetWorkspace(gomock.Any(), resetOldID, testUserID).Return(activeWorkspace(), nil)
	e.repo.EXPECT().ListForks(gomock.Any(), resetOldID, testUserID).Return(nil, errDB)

	if _, err := e.reset(); !errors.Is(err, errDB) {
		t.Fatalf("the reset returned %v, want %v", err, errDB)
	}
	e.expectNoEvent(t)
}

func TestResetWorkspaceID_AttachmentsThatCannotBeListedRemoveTheCopies(t *testing.T) {
	e := newResetEnv(t)
	e.repo.EXPECT().GetWorkspace(gomock.Any(), resetOldID, testUserID).Return(activeWorkspace(), nil)
	e.repo.EXPECT().ListForks(gomock.Any(), resetOldID, testUserID).Return([]model.Workspace{{ID: resetForkID}}, nil)
	e.repo.EXPECT().GetWorkspaceAttachments(gomock.Any(), resetOldID).Return([]model.TaskAttachment{{TaskID: 2, ID: "a1"}}, nil)
	e.repo.EXPECT().GetWorkspaceAttachments(gomock.Any(), resetForkID).Return(nil, errDB)
	e.storage.EXPECT().LoadRaw(storage.AttachmentKey(resetOldID, 2, "a1")).Return(fileData, nil)
	e.storage.EXPECT().Save(storage.AttachmentKey(resetNewID, 2, "a1"), fileBase64).Return(nil)
	e.storage.EXPECT().Delete(storage.AttachmentKey(resetNewID, 2, "a1")).Return(nil)

	if _, err := e.reset(); !errors.Is(err, errDB) {
		t.Fatalf("the reset returned %v, want %v", err, errDB)
	}
	e.expectNoEvent(t)
}

func TestResetWorkspaceID_AFileThatCannotBeCopiedRemovesTheCopies(t *testing.T) {
	e := newResetEnv(t)
	e.repo.EXPECT().GetWorkspace(gomock.Any(), resetOldID, testUserID).Return(activeWorkspace(), nil)
	e.repo.EXPECT().ListForks(gomock.Any(), resetOldID, testUserID).Return(nil, nil)
	e.repo.EXPECT().GetWorkspaceAttachments(gomock.Any(), resetOldID).Return([]model.TaskAttachment{{TaskID: 2, ID: "a1"}, {TaskID: 3, ID: "a2"}}, nil)
	e.storage.EXPECT().LoadRaw(storage.AttachmentKey(resetOldID, 2, "a1")).Return(fileData, nil)
	e.storage.EXPECT().Save(storage.AttachmentKey(resetNewID, 2, "a1"), fileBase64).Return(nil)
	e.storage.EXPECT().LoadRaw(storage.AttachmentKey(resetOldID, 3, "a2")).Return(fileData, nil)
	e.storage.EXPECT().Save(storage.AttachmentKey(resetNewID, 3, "a2"), fileBase64).Return(errStorage)
	e.storage.EXPECT().Delete(storage.AttachmentKey(resetNewID, 3, "a2")).Return(nil)
	e.storage.EXPECT().Delete(storage.AttachmentKey(resetNewID, 2, "a1")).Return(nil)

	if _, err := e.reset(); !errors.Is(err, errStorage) || !errors.Is(err, entity.ErrFilesNotCopied) {
		t.Fatalf("the reset returned %v, want %v", err, errStorage)
	}
	e.expectNoEvent(t)
}

func TestResetWorkspaceID_AFailedMoveRemovesTheCopiesAndKeepsTheOriginals(t *testing.T) {
	e := newResetEnv(t)
	e.repo.EXPECT().GetWorkspace(gomock.Any(), resetOldID, testUserID).Return(activeWorkspace(), nil)
	e.repo.EXPECT().ListForks(gomock.Any(), resetOldID, testUserID).Return(nil, nil)
	e.repo.EXPECT().GetWorkspaceAttachments(gomock.Any(), resetOldID).Return([]model.TaskAttachment{{TaskID: 2, ID: "a1"}}, nil)
	e.storage.EXPECT().LoadRaw(storage.AttachmentKey(resetOldID, 2, "a1")).Return(fileData, nil)
	e.storage.EXPECT().Save(storage.AttachmentKey(resetNewID, 2, "a1"), fileBase64).Return(nil)
	e.repo.EXPECT().ResetWorkspaceID(gomock.Any(), resetOldID, resetNewID, testUserID).Return(nil, errDB)
	e.storage.EXPECT().Delete(storage.AttachmentKey(resetNewID, 2, "a1")).Return(nil)

	if _, err := e.reset(); !errors.Is(err, errDB) {
		t.Fatalf("the reset returned %v, want %v", err, errDB)
	}
	e.expectNoEvent(t)
}

// A read that fails is not a file that is missing: the reset stops, and the
// workspace is as it was.
func TestResetWorkspaceID_AFileThatCannotBeReadRemovesTheCopies(t *testing.T) {
	e := newResetEnv(t)
	e.repo.EXPECT().GetWorkspace(gomock.Any(), resetOldID, testUserID).Return(activeWorkspace(), nil)
	e.repo.EXPECT().ListForks(gomock.Any(), resetOldID, testUserID).Return(nil, nil)
	e.repo.EXPECT().GetWorkspaceAttachments(gomock.Any(), resetOldID).Return([]model.TaskAttachment{{TaskID: 2, ID: "a1"}, {TaskID: 3, ID: "a2"}}, nil)
	e.storage.EXPECT().LoadRaw(storage.AttachmentKey(resetOldID, 2, "a1")).Return(fileData, nil)
	e.storage.EXPECT().Save(storage.AttachmentKey(resetNewID, 2, "a1"), fileBase64).Return(nil)
	e.storage.EXPECT().LoadRaw(storage.AttachmentKey(resetOldID, 3, "a2")).Return(nil, errStorage)
	e.storage.EXPECT().Delete(storage.AttachmentKey(resetNewID, 2, "a1")).Return(nil)

	if _, err := e.reset(); !errors.Is(err, errStorage) {
		t.Fatalf("the reset returned %v, want %v", err, errStorage)
	}
	e.expectNoEvent(t)
}

// The rows have moved by then, so a file attached meanwhile that cannot be
// copied fails nothing: the rest are still copied, and its original stays.
func TestResetWorkspaceID_AFailedLateCopyStillResets(t *testing.T) {
	e := newResetEnv(t)
	e.repo.EXPECT().GetWorkspace(gomock.Any(), resetOldID, testUserID).Return(activeWorkspace(), nil)
	e.repo.EXPECT().ListForks(gomock.Any(), resetOldID, testUserID).Return(nil, nil)
	e.repo.EXPECT().GetWorkspaceAttachments(gomock.Any(), resetOldID).Return(nil, nil)
	e.repo.EXPECT().ResetWorkspaceID(gomock.Any(), resetOldID, resetNewID, testUserID).Return(
		[]model.TaskAttachment{{TaskID: 2, ID: "a1"}, {TaskID: 3, ID: "a2"}, {TaskID: 4, ID: "a3"}}, nil)
	e.storage.EXPECT().LoadRaw(storage.AttachmentKey(resetOldID, 2, "a1")).Return(nil, errStorage)
	e.storage.EXPECT().LoadRaw(storage.AttachmentKey(resetOldID, 3, "a2")).Return(fileData, nil)
	e.storage.EXPECT().Save(storage.AttachmentKey(resetNewID, 3, "a2"), fileBase64).Return(errStorage)
	e.storage.EXPECT().Delete(storage.AttachmentKey(resetNewID, 3, "a2")).Return(nil)
	e.storage.EXPECT().LoadRaw(storage.AttachmentKey(resetOldID, 4, "a3")).Return(fileData, nil)
	e.storage.EXPECT().Save(storage.AttachmentKey(resetNewID, 4, "a3"), fileBase64).Return(nil)
	e.storage.EXPECT().Delete(storage.AttachmentKey(resetOldID, 4, "a3")).Return(nil)

	if rs, err := e.reset(); err != nil || rs.ID != resetNewID {
		t.Fatalf("the reset returned %+v, %v", rs, err)
	}
}

// refusedReset is a reset of a workspace with one file to copy, one the
// bucket refuses, and one under an id no file has.
func refusedReset(t *testing.T) *resetEnv {
	t.Helper()
	e := newResetEnv(t)
	e.repo.EXPECT().GetWorkspace(gomock.Any(), resetOldID, testUserID).Return(activeWorkspace(), nil)
	e.repo.EXPECT().ListForks(gomock.Any(), resetOldID, testUserID).Return(nil, nil)
	e.repo.EXPECT().GetWorkspaceAttachments(gomock.Any(), resetOldID).Return([]model.TaskAttachment{{TaskID: 2, ID: "a1"}, {TaskID: 3, ID: "a2"}, {TaskID: 4, ID: "a\x00"}}, nil)
	e.storage.EXPECT().LoadRaw(storage.AttachmentKey(resetOldID, 2, "a1")).Return(fileData, nil)
	e.storage.EXPECT().Save(storage.AttachmentKey(resetNewID, 2, "a1"), fileBase64).Return(nil)
	e.storage.EXPECT().LoadRaw(storage.AttachmentKey(resetOldID, 3, "a2")).Return(nil, s3.ErrAccessDenied)
	return e
}

var probeKey = storage.AttachmentPrefix(resetNewID) + "probe"

// A bucket that cannot say a file is missing, and reads what was just
// written, refused only a missing file.
func TestResetWorkspaceID_ARefusedFileIsMissingWhenTheBucketCannotSay(t *testing.T) {
	e := refusedReset(t)
	gomock.InOrder(
		e.storage.EXPECT().LoadRaw(probeKey).Return(nil, s3.ErrAccessDenied),
		e.storage.EXPECT().Save(probeKey, gomock.Any()).Return(nil),
		e.storage.EXPECT().LoadRaw(probeKey).Return([]byte("probe"), nil),
		e.storage.EXPECT().Delete(probeKey).Return(nil),
		e.repo.EXPECT().ResetWorkspaceID(gomock.Any(), resetOldID, resetNewID, testUserID).Return(nil, nil),
		e.storage.EXPECT().Delete(storage.AttachmentKey(resetOldID, 2, "a1")).Return(nil),
	)
	if _, err := e.reset(); err != nil {
		t.Fatalf("reset: %v", err)
	}
}

// A refusal that is not of a missing file stops the reset.
func TestResetWorkspaceID_ARealRefusalStopsTheReset(t *testing.T) {
	for name, probe := range map[string]func(e *resetEnv){
		"reads nothing": func(e *resetEnv) {
			e.storage.EXPECT().LoadRaw(probeKey).Return(nil, s3.ErrAccessDenied)
			e.storage.EXPECT().Save(probeKey, gomock.Any()).Return(nil)
			e.storage.EXPECT().LoadRaw(probeKey).Return(nil, s3.ErrAccessDenied)
			e.storage.EXPECT().Delete(probeKey).Return(nil)
		},
		"writes nothing": func(e *resetEnv) {
			e.storage.EXPECT().LoadRaw(probeKey).Return(nil, s3.ErrAccessDenied)
			e.storage.EXPECT().Save(probeKey, gomock.Any()).Return(errStorage)
		},
		"says which are missing": func(e *resetEnv) { e.storage.EXPECT().LoadRaw(probeKey).Return(nil, fs.ErrNotExist) },
	} {
		t.Run(name, func(t *testing.T) {
			e := refusedReset(t)
			probe(e)
			e.storage.EXPECT().Delete(storage.AttachmentKey(resetNewID, 2, "a1")).Return(nil)
			if _, err := e.reset(); !errors.Is(err, s3.ErrAccessDenied) || !errors.Is(err, entity.ErrFilesNotCopied) {
				t.Fatalf("the reset returned %v, want %v", err, s3.ErrAccessDenied)
			}
			e.expectNoEvent(t)
		})
	}
}

// An id a client made up, such as one too long for a bucket's key, is never
// read: the store's error for it would fail every reset.
func TestResetWorkspaceID_AMadeUpIDIsNotRead(t *testing.T) {
	e := newResetEnv(t)
	atts := []model.TaskAttachment{{TaskID: 2, ID: strings.Repeat("a", 990)}, {TaskID: 2, ID: "report.pdf"}}
	e.repo.EXPECT().GetWorkspace(gomock.Any(), resetOldID, testUserID).Return(activeWorkspace(), nil)
	e.repo.EXPECT().ListForks(gomock.Any(), resetOldID, testUserID).Return(nil, nil)
	e.repo.EXPECT().GetWorkspaceAttachments(gomock.Any(), resetOldID).Return(atts, nil)
	e.repo.EXPECT().ResetWorkspaceID(gomock.Any(), resetOldID, resetNewID, testUserID).Return(atts, nil)

	if _, err := e.reset(); err != nil {
		t.Fatalf("reset: %v", err)
	}
}

// Entries under one id share a file, copied once with the type of the first.
// A late one the bucket refuses is passed over, the rows having moved.
func TestResetWorkspaceID_CopiesAFileOnce(t *testing.T) {
	e := newResetEnv(t)
	e.repo.EXPECT().GetWorkspace(gomock.Any(), resetOldID, testUserID).Return(activeWorkspace(), nil)
	e.repo.EXPECT().ListForks(gomock.Any(), resetOldID, testUserID).Return(nil, nil)
	saved, again := model.TaskAttachment{TaskID: 2, ID: "a1", MimeType: "image/png"}, model.TaskAttachment{TaskID: 2, ID: "a1", MimeType: "text/plain"}
	e.repo.EXPECT().GetWorkspaceAttachments(gomock.Any(), resetOldID).Return([]model.TaskAttachment{saved, again}, nil)
	e.storage.EXPECT().LoadRaw(storage.AttachmentKey(resetOldID, 2, "a1")).Return(fileData, nil)
	e.storage.EXPECT().Save(storage.AttachmentKey(resetNewID, 2, "a1"), fileBase64).Return(nil)
	e.repo.EXPECT().ResetWorkspaceID(gomock.Any(), resetOldID, resetNewID, testUserID).Return([]model.TaskAttachment{again, {TaskID: 3, ID: "a2"}}, nil)
	e.storage.EXPECT().LoadRaw(storage.AttachmentKey(resetOldID, 3, "a2")).Return(nil, s3.ErrAccessDenied)
	gomock.InOrder(
		e.storage.EXPECT().LoadRaw(probeKey).Return(nil, s3.ErrAccessDenied),
		e.storage.EXPECT().Save(probeKey, gomock.Any()).Return(nil),
		e.storage.EXPECT().LoadRaw(probeKey).Return([]byte("probe"), nil),
		e.storage.EXPECT().Delete(probeKey).Return(nil),
	)
	e.storage.EXPECT().Delete(storage.AttachmentKey(resetOldID, 2, "a1")).Return(nil)
	if _, err := e.reset(); err != nil {
		t.Fatalf("reset: %v", err)
	}
}

// A refused write is not a missing file: the reset stops without a probe.
func TestResetWorkspaceID_ARefusedWriteStopsTheReset(t *testing.T) {
	e := newResetEnv(t)
	e.repo.EXPECT().GetWorkspace(gomock.Any(), resetOldID, testUserID).Return(activeWorkspace(), nil)
	e.repo.EXPECT().ListForks(gomock.Any(), resetOldID, testUserID).Return(nil, nil)
	e.repo.EXPECT().GetWorkspaceAttachments(gomock.Any(), resetOldID).Return([]model.TaskAttachment{{TaskID: 2, ID: "a1"}}, nil)
	e.storage.EXPECT().LoadRaw(storage.AttachmentKey(resetOldID, 2, "a1")).Return(fileData, nil)
	e.storage.EXPECT().Save(storage.AttachmentKey(resetNewID, 2, "a1"), fileBase64).Return(s3.ErrAccessDenied)
	e.storage.EXPECT().Delete(storage.AttachmentKey(resetNewID, 2, "a1")).Return(nil)

	if _, err := e.reset(); !errors.Is(err, s3.ErrAccessDenied) || !errors.Is(err, entity.ErrFilesNotCopied) {
		t.Fatalf("the reset returned %v", err)
	}
	e.expectNoEvent(t)
}

// Asked to, a reset leaves behind the files it cannot copy, whatever stops
// each: their originals are kept, and no probe is made.
func TestResetWorkspaceID_SkipsTheFilesThatCannotBeCopied(t *testing.T) {
	e := newResetEnv(t)
	atts := []model.TaskAttachment{{TaskID: 2, ID: "a1"}, {TaskID: 3, ID: "a2"}, {TaskID: 4, ID: "a3"}, {TaskID: 5, ID: "a4"}}
	e.repo.EXPECT().GetWorkspace(gomock.Any(), resetOldID, testUserID).Return(activeWorkspace(), nil)
	e.repo.EXPECT().ListForks(gomock.Any(), resetOldID, testUserID).Return(nil, nil)
	e.repo.EXPECT().GetWorkspaceAttachments(gomock.Any(), resetOldID).Return(atts, nil)
	e.storage.EXPECT().LoadRaw(storage.AttachmentKey(resetOldID, 2, "a1")).Return(nil, s3.ErrAccessDenied)
	e.storage.EXPECT().LoadRaw(storage.AttachmentKey(resetOldID, 3, "a2")).Return(nil, errStorage)
	e.storage.EXPECT().LoadRaw(storage.AttachmentKey(resetOldID, 4, "a3")).Return(fileData, nil)
	e.storage.EXPECT().Save(storage.AttachmentKey(resetNewID, 4, "a3"), fileBase64).Return(errStorage)
	e.storage.EXPECT().Delete(storage.AttachmentKey(resetNewID, 4, "a3")).Return(nil)
	e.storage.EXPECT().LoadRaw(storage.AttachmentKey(resetOldID, 5, "a4")).Return(fileData, nil)
	e.storage.EXPECT().Save(storage.AttachmentKey(resetNewID, 5, "a4"), fileBase64).Return(nil)
	e.repo.EXPECT().ResetWorkspaceID(gomock.Any(), resetOldID, resetNewID, testUserID).Return(atts, nil)
	e.storage.EXPECT().Delete(storage.AttachmentKey(resetOldID, 5, "a4")).Return(nil)

	rs, err := e.controller.ResetWorkspaceID(context.Background(),
		entity.ResetWorkspaceIDRequest{ID: resetOldID, UserID: testUserIDStr, SkipUncopiedFiles: true})
	if err != nil || rs.ID != resetNewID {
		t.Fatalf("the reset returned %+v, %v", rs, err)
	}
}

// A store that hangs must not keep a leaked token working: after two calls in a
// row time out, a skipping reset leaves the rest untried. One stall does not,
// and refusals are answers, however slow.
func TestResetWorkspaceID_SkippingGivesUpOnAStoreThatHangs(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e := newResetEnv(t)
		atts := []model.TaskAttachment{{TaskID: 2, ID: "a1"}, {TaskID: 3, ID: "a2"}, {TaskID: 4, ID: "a3"},
			{TaskID: 5, ID: "a4"}, {TaskID: 6, ID: "a5"}, {TaskID: 7, ID: "a6"}}
		e.repo.EXPECT().GetWorkspace(gomock.Any(), resetOldID, testUserID).Return(activeWorkspace(), nil)
		e.repo.EXPECT().ListForks(gomock.Any(), resetOldID, testUserID).Return(nil, nil)
		e.repo.EXPECT().GetWorkspaceAttachments(gomock.Any(), resetOldID).Return(atts, nil)
		after := func(i int, err error) {
			e.storage.EXPECT().LoadRaw(storage.AttachmentKey(resetOldID, atts[i].TaskID, atts[i].ID)).DoAndReturn(
				func(string) ([]byte, error) {
					time.Sleep(30 * time.Second)
					return nil, err
				})
		}
		after(0, s3.ErrAccessDenied)
		after(1, errStorage)
		e.storage.EXPECT().LoadRaw(storage.AttachmentKey(resetOldID, 4, "a3")).Return(fileData, nil)
		e.storage.EXPECT().Save(storage.AttachmentKey(resetNewID, 4, "a3"), fileBase64).Return(nil)
		e.storage.EXPECT().Delete(storage.AttachmentKey(resetOldID, 4, "a3")).Return(nil)
		after(3, errStorage)
		after(4, errStorage)
		e.repo.EXPECT().ResetWorkspaceID(gomock.Any(), resetOldID, resetNewID, testUserID).Return(atts, nil)

		if _, err := e.controller.ResetWorkspaceID(context.Background(),
			entity.ResetWorkspaceIDRequest{ID: resetOldID, UserID: testUserIDStr, SkipUncopiedFiles: true}); err != nil {
			t.Fatalf("reset: %v", err)
		}
	})
}

// A late file the bucket refuses, and could have said was missing, is there:
// that is an error, not a missing file.
func TestResetWorkspaceID_ALateFileThatIsThereIsProbed(t *testing.T) {
	e := newResetEnv(t)
	e.repo.EXPECT().GetWorkspace(gomock.Any(), resetOldID, testUserID).Return(activeWorkspace(), nil)
	e.repo.EXPECT().ListForks(gomock.Any(), resetOldID, testUserID).Return(nil, nil)
	e.repo.EXPECT().GetWorkspaceAttachments(gomock.Any(), resetOldID).Return(nil, nil)
	e.repo.EXPECT().ResetWorkspaceID(gomock.Any(), resetOldID, resetNewID, testUserID).Return([]model.TaskAttachment{{TaskID: 3, ID: "a2"}}, nil)
	e.storage.EXPECT().LoadRaw(storage.AttachmentKey(resetOldID, 3, "a2")).Return(nil, s3.ErrAccessDenied)
	e.storage.EXPECT().LoadRaw(probeKey).Return(nil, fs.ErrNotExist)
	if _, err := e.reset(); err != nil {
		t.Fatalf("reset: %v", err)
	}
}

// A file a reset left behind goes with its task or workspace, under any former
// id of the owner's, and nobody else's. Unreadable resets stop no delete.
func TestDeletesClearTheFormerIDs(t *testing.T) {
	atts := []byte(`[{"id":"a1"}]`)
	resets := []model.WorkspaceIDReset{{OldID: 7, NewID: resetOldID, UserID: testUserID}, {OldID: 8, NewID: 9, UserID: testUserID + 1}}
	for name, tc := range map[string]struct {
		err error
		ids []int64
	}{"read": {nil, []int64{resetOldID, 7}}, "unreadable": {errDB, []int64{resetOldID}}} {
		t.Run(name, func(t *testing.T) {
			e := newResetEnv(t)
			listed := resets
			if tc.err != nil {
				listed = nil
			}
			e.repo.EXPECT().ListWorkspaceIDResets(gomock.Any(), time.Time{}).Return(listed, tc.err).Times(2)
			for _, id := range tc.ids {
				e.storage.EXPECT().Delete(storage.AttachmentKey(id, 2, "a1")).Return(nil).Times(2)
			}
			e.repo.EXPECT().GetWorkspace(gomock.Any(), resetOldID, testUserID).Return(activeWorkspace(), nil).AnyTimes()
			e.repo.EXPECT().ListForks(gomock.Any(), resetOldID, testUserID).Return(nil, nil).AnyTimes()
			e.repo.EXPECT().GetTask(gomock.Any(), resetOldID, int64(2), testUserID).Return(model.Task{ID: 2, WorkspaceID: resetOldID, Attachments: atts}, nil)
			e.repo.EXPECT().ListPanoDocIDsOfTask(gomock.Any(), testUserID, int64(2)).Return(nil, nil)
			e.repo.EXPECT().DeleteTask(gomock.Any(), resetOldID, int64(2), testUserID).Return(nil)
			e.repo.EXPECT().CountRuns(gomock.Any(), int64(2), testUserID).Return(int64(0), nil)
			e.repo.EXPECT().GetWorkspaceAttachments(gomock.Any(), resetOldID).Return([]model.TaskAttachment{{TaskID: 2, ID: "a1"}}, nil)
			e.repo.EXPECT().DeleteWorkspace(gomock.Any(), resetOldID, testUserID).Return(nil)
			e.repo.EXPECT().CountForks(gomock.Any(), resetOldID, testUserID).Return(int64(0), nil)

			if _, err := e.controller.DeleteTask(context.Background(), entity.DeleteTaskRequest{WorkspaceID: resetOldID, TaskID: 2, UserID: testUserIDStr}); err != nil {
				t.Fatalf("delete task: %v", err)
			}
			if err := e.controller.DeleteWorkspace(context.Background(), entity.DeleteWorkspaceRequest{ID: resetOldID, UserID: testUserIDStr}); err != nil {
				t.Fatalf("delete workspace: %v", err)
			}
		})
	}
}

// A save that timed out is not followed by a delete, which would wait as long.
func TestResetWorkspaceID_ATimedOutSaveIsNotWaitedForTwice(t *testing.T) {
	e := newResetEnv(t)
	e.repo.EXPECT().GetWorkspace(gomock.Any(), resetOldID, testUserID).Return(activeWorkspace(), nil)
	e.repo.EXPECT().ListForks(gomock.Any(), resetOldID, testUserID).Return(nil, nil)
	e.repo.EXPECT().GetWorkspaceAttachments(gomock.Any(), resetOldID).Return([]model.TaskAttachment{{TaskID: 2, ID: "a1"}}, nil)
	e.storage.EXPECT().LoadRaw(storage.AttachmentKey(resetOldID, 2, "a1")).Return(fileData, nil)
	e.storage.EXPECT().Save(storage.AttachmentKey(resetNewID, 2, "a1"), fileBase64).Return(context.DeadlineExceeded)

	if _, err := e.reset(); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("the reset returned %v", err)
	}
}

// Deleting a task clears its files under the former ids, and reaches no other
// task's there: one moved away before a reset still keeps its own under them,
// and an attachment id is the client's to write.
func TestDeleteTask_UnderFormerIDsOnlyItsOwnFiles(t *testing.T) {
	dir := t.TempDir()
	nested, err := storage.NewNested(dir + "/artifacts")
	if err != nil {
		t.Fatal(err)
	}
	flat, err := storage.New(dir)
	if err != nil {
		t.Fatal(err)
	}
	files := storage.WithFallback(nested, flat)
	gone := []string{storage.AttachmentKey(resetOldID, 2, "a1"), storage.AttachmentKey(7, 2, "a1")}
	kept := []string{
		storage.AttachmentKey(7, 3, "theirs"),
		storage.AttachmentKey(8, 2, "a1"), // another account's former id
	}
	for _, key := range append(gone, kept...) {
		if err := files.Save(key, fileBase64); err != nil {
			t.Fatal(err)
		}
	}
	ctrl := gomock.NewController(t)
	repo := mock_repo.NewMockRepository(ctrl)
	ps := mock_pubsub.NewMockService(ctrl)
	ps.EXPECT().Publish(gomock.Any(), gomock.Any()).Return(&pubsub.PublishResponse{}, nil).AnyTimes()
	// Ids a client wrote, naming the other task's file from this one's folder.
	other := monoflake.ID(3).String()
	task := model.Task{ID: 2, WorkspaceID: resetOldID, Attachments: []byte(`[{"id":"a1"},{"id":"../` + other + `/theirs"},{"id":"theirs"}]`)}
	repo.EXPECT().GetWorkspace(gomock.Any(), resetOldID, testUserID).Return(activeWorkspace(), nil).AnyTimes()
	repo.EXPECT().GetTask(gomock.Any(), resetOldID, int64(2), testUserID).Return(task, nil)
	repo.EXPECT().ListPanoDocIDsOfTask(gomock.Any(), testUserID, int64(2)).Return(nil, nil)
	repo.EXPECT().DeleteTask(gomock.Any(), resetOldID, int64(2), testUserID).Return(nil)
	repo.EXPECT().CountRuns(gomock.Any(), int64(2), testUserID).Return(int64(0), nil)
	repo.EXPECT().ListWorkspaceIDResets(gomock.Any(), time.Time{}).Return([]model.WorkspaceIDReset{
		{OldID: 7, NewID: resetOldID, UserID: testUserID}, {OldID: 8, NewID: 9, UserID: testUserID + 1}}, nil)

	c := New(Params{Repository: repo, Storage: files, PubSub: ps})
	if _, err := c.DeleteTask(context.Background(), entity.DeleteTaskRequest{WorkspaceID: resetOldID, TaskID: 2, UserID: testUserIDStr}); err != nil {
		t.Fatalf("delete task: %v", err)
	}
	for _, key := range gone {
		if _, err := files.LoadRaw(key); !storage.NoFile(err) {
			t.Errorf("%s is left: %v", key, err)
		}
	}
	for _, key := range kept {
		if _, err := files.LoadRaw(key); err != nil {
			t.Errorf("another's %s is gone: %v", key, err)
		}
	}
}
