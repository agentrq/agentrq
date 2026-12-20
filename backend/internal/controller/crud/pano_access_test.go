// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"context"
	"errors"
	"testing"

	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/addon"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
)

// sharedOwnerID owns doc 500, which access lets user 2 read; user 2 owns
// doc 7.
const sharedOwnerID int64 = 1

// ownPanos are the accounts' own Pano: user 2's doc 7 and the owner's doc
// 500, with what only an owner sees.
type ownPanos struct {
	PanoController
	err     error
	reads   []entity.GetPanoDocRequest
	deleted int64
}

func (o *ownPanos) GetPanoDoc(_ context.Context, req entity.GetPanoDocRequest) (*entity.GetPanoDocResponse, error) {
	o.reads = append(o.reads, req)
	if o.err != nil {
		return nil, o.err
	}
	switch {
	case req.UserID == monoflake.ID(2).String() && req.ID == 7:
		return &entity.GetPanoDocResponse{Doc: entity.PanoDoc{ID: 7, Title: "own", CreatedByWorkspaceID: 9}}, nil
	case req.UserID == monoflake.ID(sharedOwnerID).String() && req.ID == 500:
		if req.IncludeComments {
			return nil, errors.New("a reader who does not own it reads no comments")
		}
		d := entity.PanoDoc{
			ID: 500, Title: "Plan", Markdown: "![chart](chart.png)", CreatedByWorkspaceID: 7, UpdatedByWorkspaceID: 8,
			Files: []entity.PanoFile{{ID: 600, WorkspaceID: 7, Filename: "chart.png", URL: "/storage/public"}},
			Tasks: []entity.PanoDocTask{{TaskID: 9, WorkspaceID: 7, Status: "ongoing"}},
		}
		if req.IncludeAttachments {
			d.Attachments = []entity.PanoFile{{ID: 601, WorkspaceID: 7, Filename: "notes.txt", URL: "/storage/public2"}}
		}
		return &entity.GetPanoDocResponse{Doc: d}, nil
	}
	return nil, base.ErrNotFound
}

func (o *ownPanos) DeletePanoDoc(_ context.Context, req entity.DeletePanoDocRequest) error {
	o.deleted = req.ID
	return base.ErrNotFound
}

// shares lets user 2 read doc 500 as its owner; asked counts the asks.
type shares struct {
	err   error
	asked int
}

func (s *shares) access(_ context.Context, userID, docID int64) (int64, error) {
	s.asked++
	if s.err != nil {
		return 0, s.err
	}
	if userID != 2 || docID != 500 {
		return 0, addon.ErrNotFound
	}
	return sharedOwnerID, nil
}

// An agent reads its own doc as its account does, and a doc not its own
// only when access gives it, as its owner, with attachments as asked and
// none of what only the owner sees; every write stays the account's own.
func TestWithPanoAccess(t *testing.T) {
	ctx := context.Background()
	user := monoflake.ID(2).String()
	read := func(own *ownPanos, s *shares, id int64, attachments bool) (*entity.GetPanoDocResponse, error) {
		return WithPanoAccess(own, s.access).GetPanoDoc(ctx, entity.GetPanoDocRequest{UserID: user, ID: id, IncludeComments: true, IncludeAttachments: attachments})
	}

	s := &shares{}
	if rs, err := read(&ownPanos{}, s, 7, true); err != nil || rs.Doc.Title != "own" || rs.Doc.CreatedByWorkspaceID != 9 || s.asked != 0 {
		t.Errorf("own doc: %+v %v, access asked %d times", rs, err, s.asked)
	}
	boom := errors.New("boom")
	if _, err := read(&ownPanos{err: boom}, s, 500, true); !errors.Is(err, boom) || s.asked != 0 {
		t.Errorf("a failed own read: %v, want it passed on, access never asked", err)
	}

	for _, attachments := range []bool{true, false} {
		own := &ownPanos{}
		rs, err := read(own, &shares{}, 500, attachments)
		if err != nil || rs.Doc.ID != 500 || rs.Doc.Markdown != "![chart](chart.png)" {
			t.Fatalf("shared doc: %+v %v", rs, err)
		}
		last := own.reads[len(own.reads)-1]
		if last.UserID != monoflake.ID(sharedOwnerID).String() || last.IncludeAttachments != attachments || last.IncludeComments {
			t.Errorf("read as %+v: want the owner's, attachments %v, no comments", last, attachments)
		}
		d := rs.Doc
		if d.Tasks != nil || d.CreatedByWorkspaceID != 0 || d.UpdatedByWorkspaceID != 0 || (len(d.Attachments) > 0) != attachments {
			t.Errorf("the owner's workspaces leak, or attachments are wrong: %+v", d)
		}
		for _, file := range append(d.Files, d.Attachments...) {
			if file.URL != "" || file.WorkspaceID != 0 {
				t.Errorf("file %s carries link %q, workspace %d", file.Filename, file.URL, file.WorkspaceID)
			}
		}
	}

	own := &ownPanos{}
	if _, err := read(own, &shares{}, 501, true); !errors.Is(err, base.ErrNotFound) || len(own.reads) != 1 {
		t.Errorf("a doc neither own nor shared: %v, read %d times", err, len(own.reads))
	}
	if _, err := read(&ownPanos{}, &shares{err: boom}, 500, true); !errors.Is(err, boom) {
		t.Errorf("a failed access check: %v", err)
	}
	own = &ownPanos{}
	if err := WithPanoAccess(own, (&shares{}).access).DeletePanoDoc(ctx, entity.DeletePanoDocRequest{UserID: user, ID: 500}); !errors.Is(err, base.ErrNotFound) || own.deleted != 500 {
		t.Errorf("a delete went to %d with %v, want the account's own Pano, which refuses it", own.deleted, err)
	}
	if got := WithPanoAccess(own, nil); got != PanoController(own) {
		t.Error("no access is not own itself")
	}
}

// A failed read of the owner's doc is passed on.
func TestWithPanoAccessOwnerReadFails(t *testing.T) {
	boom := errors.New("boom")
	own := &ownPanos{}
	access := func(context.Context, int64, int64) (int64, error) {
		own.err = boom // the owner's read fails
		return sharedOwnerID, nil
	}
	if _, err := WithPanoAccess(own, access).GetPanoDoc(context.Background(), entity.GetPanoDocRequest{UserID: monoflake.ID(2).String(), ID: 500}); !errors.Is(err, boom) {
		t.Errorf("a failed owner's read: %v", err)
	}
}
