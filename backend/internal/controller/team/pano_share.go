// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package team

import (
	"context"

	"github.com/agentrq/agentrq/backend/addons/teams/teamentity"
	"github.com/agentrq/agentrq/backend/addons/teams/teammodel"
	"github.com/agentrq/agentrq/backend/addons/teams/teamrepo"
)

func panoShareEntity(s teamrepo.PanoDocShareWithTeam) teamentity.PanoDocShare {
	return teamentity.PanoDocShare{TeamID: s.TeamID, TeamName: s.TeamName, DocID: s.DocID, CreatedAt: s.CreatedAt}
}

// panoDoc is the account's own Pano doc, while it has not expired.
func (c *controller) panoDoc(ctx context.Context, userID, docID int64) (teamrepo.PanoDoc, error) {
	return c.repo.OwnPanoDoc(ctx, userID, docID, c.now())
}

// panoActivity is a new activity that names the doc as it was titled then,
// which the log keeps after it is renamed or deleted.
func (c *controller) panoActivity(d teamrepo.PanoDoc) teammodel.TeamManagementActivity {
	act := c.activity()
	act.Details = teamrepo.TeamActivityDetails(map[string]string{"docTitle": d.Title})
	return act
}

func (c *controller) ListPanoShares(ctx context.Context, userID, docID int64) ([]teamentity.PanoDocShare, error) {
	if _, err := c.panoDoc(ctx, userID, docID); err != nil {
		return nil, err
	}
	rows, err := c.repo.ListPanoDocShares(ctx, docID, userID)
	if err != nil {
		return nil, err
	}
	out := make([]teamentity.PanoDocShare, len(rows))
	for i, s := range rows {
		out[i] = panoShareEntity(s)
	}
	return out, nil
}

// SharePanoDoc shares the account's Pano doc with a team it is in, for its
// members to read. The repository checks the account is in the team, and
// the doc is still there, under the team's lock.
func (c *controller) SharePanoDoc(ctx context.Context, ch teamentity.TeamChange, docID int64) (teamentity.PanoDocShare, error) {
	d, err := c.panoDoc(ctx, ch.UserID, docID)
	if err != nil {
		return teamentity.PanoDocShare{}, err
	}
	s, next, err := c.repo.SetPanoDocShare(ctx, teammodel.PanoDocShare{
		ID: c.ids.NextID(), TeamID: ch.TeamID, DocID: docID, UserID: ch.UserID, CreatedAt: c.now(),
	}, ch.Version, c.panoActivity(d))
	if err != nil {
		return teamentity.PanoDocShare{}, fromRepo(err)
	}
	c.emit(ctx, teamentity.CountPanoShare, ch.UserID, 0)
	out := panoShareEntity(s)
	out.Version = next
	return out, nil
}

func (c *controller) UnsharePanoDoc(ctx context.Context, ch teamentity.TeamChange, docID int64) (int64, error) {
	d, err := c.panoDoc(ctx, ch.UserID, docID)
	if err != nil {
		return 0, err
	}
	next, err := c.repo.DeletePanoDocShare(ctx, docID, ch.TeamID, ch.UserID, ch.Version, c.panoActivity(d))
	return next, fromRepo(err)
}
