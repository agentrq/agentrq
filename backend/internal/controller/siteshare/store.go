// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Package siteshare is the sites shared from the Chrome extension: the store
// the browser socket files them in, and what the workspace agent reads of
// them and calls through.
package siteshare

import (
	"context"
	"errors"
	"slices"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	mapper "github.com/agentrq/agentrq/backend/internal/mapper/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/agentrq/agentrq/backend/internal/service/idgen"
)

// Store is the browser socket's sitetools.Store.
type Store struct {
	Repo base.Repository
	IDs  idgen.Service
}

func (s Store) OwnsWorkspace(ctx context.Context, userID, workspaceID int64) (bool, error) {
	return s.Repo.CheckWorkspaceAccess(ctx, workspaceID, userID)
}

// Home is the workspace a site shared into workspaceID is filed under. A fork
// lists its parent's shares, so it is filed under the parent: there is one home
// for it, and a merge leaves none behind.
func (s Store) Home(ctx context.Context, workspaceID int64) (int64, error) {
	w, err := s.Repo.SystemGetWorkspace(ctx, workspaceID)
	if err != nil {
		return 0, err
	}
	return w.ContentID(), nil
}

func (s Store) Upsert(ctx context.Context, sh entity.SiteShare) (bool, error) {
	home, err := s.Home(ctx, sh.WorkspaceID)
	if err != nil {
		return false, err
	}
	sh.ForkWorkspaceID = 0
	if home != sh.WorkspaceID {
		sh.ForkWorkspaceID, sh.WorkspaceID = sh.WorkspaceID, home
	}
	prev, found, err := s.find(ctx, sh.UserID, sh.Origin)
	if err != nil {
		return false, err
	}
	sh.Holders = holders(prev)
	if !slices.Contains(sh.Holders, sh.BrowserID) {
		sh.Holders = append(sh.Holders, sh.BrowserID)
	}
	// The id is kept on conflict, so a fresh one is only used by a new row.
	_, err = s.Repo.UpsertSiteShare(ctx, mapper.FromSiteShareEntityToSiteShareModel(s.IDs.NextID(), sh))
	if err != nil {
		return false, err
	}
	return !found || prev.WorkspaceID != sh.WorkspaceID, nil
}

func (s Store) Delete(ctx context.Context, userID int64, origin, browserID string) (int64, bool, error) {
	prev, _, err := s.find(ctx, userID, origin)
	if err != nil {
		return 0, false, err
	}
	// A browser that never had it leaves it: the extension also withdraws an
	// attempt it was refused, of a site another browser shares.
	if prev.BrowserID != browserID && !slices.Contains(holders(prev), browserID) {
		return 0, false, nil
	}
	deleted, err := s.Repo.DeleteSiteShare(ctx, userID, origin)
	return prev.WorkspaceID, deleted, err
}

func (s Store) ListForUser(ctx context.Context, userID int64) ([]entity.SiteShare, error) {
	rows, err := s.Repo.ListSiteSharesForUser(ctx, userID)
	if err != nil {
		return nil, err
	}
	out := make([]entity.SiteShare, 0, len(rows))
	for _, r := range rows {
		sh := mapper.FromSiteShareModelToSiteShareEntity(r)
		// A fork merged or deleted since leaves the share to its parent.
		if sh.ForkWorkspaceID != 0 {
			home, err := s.Home(ctx, sh.ForkWorkspaceID)
			if err != nil && !errors.Is(err, base.ErrNotFound) {
				return nil, err
			}
			if home != sh.WorkspaceID {
				sh.ForkWorkspaceID = 0
			}
		}
		out = append(out, sh)
	}
	return out, nil
}

// holders are the browsers that have had the share r accepted.
func holders(r model.SiteShare) []string {
	return mapper.FromSiteShareModelToSiteShareEntity(r).Holders
}

// find is the user's share of origin. The repository has no lookup by origin
// alone, and an account shares few sites.
func (s Store) find(ctx context.Context, userID int64, origin string) (model.SiteShare, bool, error) {
	rows, err := s.Repo.ListSiteSharesForUser(ctx, userID)
	if err != nil {
		return model.SiteShare{}, false, err
	}
	for _, r := range rows {
		if r.Origin == origin {
			return r, true, nil
		}
	}
	return model.SiteShare{}, false, nil
}
