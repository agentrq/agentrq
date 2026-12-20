// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"context"
	"errors"

	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/addon"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
)

// PanoAccess is the owner of a Pano doc userID may read without owning it,
// as addon.Parts.PanoAccess answers it; addon.ErrNotFound when it may not.
type PanoAccess func(ctx context.Context, userID, docID int64) (ownerID int64, err error)

// accessPano is the Pano an agent reads: its account's own, and, for a read
// of a doc not among them, one access lets the account read.
type accessPano struct {
	PanoController
	access PanoAccess
}

// WithPanoAccess is own, with the docs access lets an account read without
// owning them readable through GetPanoDoc; every other method, and every
// write, is own's alone. A nil access is own.
func WithPanoAccess(own PanoController, access PanoAccess) PanoController {
	if access == nil {
		return own
	}
	return accessPano{PanoController: own, access: access}
}

// GetPanoDoc reads the account's own doc, or else one access lets it read,
// as its owner reads it with attachments as asked, less what only the owner
// sees: its tasks, the workspaces that wrote it, its comments and its file
// links.
func (p accessPano) GetPanoDoc(ctx context.Context, req entity.GetPanoDocRequest) (*entity.GetPanoDocResponse, error) {
	rs, err := p.PanoController.GetPanoDoc(ctx, req)
	if !errors.Is(err, base.ErrNotFound) {
		return rs, err
	}
	owner, aerr := p.access(ctx, monoflake.IDFromBase62(req.UserID).Int64(), req.ID)
	if errors.Is(aerr, addon.ErrNotFound) {
		return nil, err
	}
	if aerr != nil {
		return nil, aerr
	}
	rs, err = p.PanoController.GetPanoDoc(ctx, entity.GetPanoDocRequest{UserID: monoflake.ID(owner).String(), ID: req.ID, IncludeAttachments: req.IncludeAttachments})
	if err != nil {
		return nil, err
	}
	d := rs.Doc
	d.Tasks = nil
	d.CreatedByWorkspaceID, d.UpdatedByWorkspaceID = 0, 0
	for _, files := range [][]entity.PanoFile{d.Files, d.Attachments} {
		for i := range files {
			files[i].URL = ""
			files[i].WorkspaceID = 0
		}
	}
	return &entity.GetPanoDocResponse{Doc: d}, nil
}
