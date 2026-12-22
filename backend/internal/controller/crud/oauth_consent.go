// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"context"
	"time"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/mustafaturan/monoflake"
)

// OAuthConsentController counts answers on the OAuth consent page.
type OAuthConsentController interface {
	RecordOAuthConsent(ctx context.Context, req entity.RecordOAuthConsentRequest)
	// ListConsentWorkspaces is the workspaces userID may grant an app: the
	// ones CheckWorkspaceAccess allows, less the archived, most recently
	// active first, each with the labels add-ons write beside it.
	ListConsentWorkspaces(ctx context.Context, userID string) (entity.ConsentWorkspaces, error)
	// RedeemOAuthCode reports whether the authorization code with this ID is
	// redeemed for the first time, on any instance. One with no ID never is.
	RedeemOAuthCode(ctx context.Context, codeID string) (bool, error)
}

// keepRedeemedCodes outlasts an authorization code, which lives two minutes,
// with room for clocks that differ between instances.
const keepRedeemedCodes = time.Hour

func (c *controller) RedeemOAuthCode(ctx context.Context, codeID string) (bool, error) {
	if codeID == "" {
		return false, nil
	}
	now := time.Now()
	return c.repository.RedeemOAuthCode(ctx, model.OAuthCodeRedemption{CodeID: codeID, RedeemedAt: now}, now.Add(-keepRedeemedCodes))
}

func (c *controller) ListConsentWorkspaces(ctx context.Context, userID string) (entity.ConsentWorkspaces, error) {
	uid := monoflake.IDFromBase62(userID).Int64()
	rows, err := c.repository.ListWorkspacesByActivity(ctx, uid)
	if err != nil {
		return entity.ConsentWorkspaces{}, err
	}
	var out entity.ConsentWorkspaces
	labels := map[int64][]entity.ConsentLabel{}
	for _, l := range c.addOns.ConsentLabels {
		byWorkspace, err := l.Labels(ctx, uid)
		if err != nil {
			return entity.ConsentWorkspaces{}, err
		}
		for _, w := range rows {
			for _, name := range byWorkspace[w.ID] {
				labels[w.ID] = append(labels[w.ID], entity.ConsentLabel{Name: name, Unnamed: l.Unnamed})
			}
		}
		if l.Find != "" {
			out.Find = append(out.Find, l.Find)
		}
	}
	out.Workspaces = make([]entity.ConsentWorkspace, len(rows))
	for i, w := range rows {
		out.Workspaces[i] = entity.ConsentWorkspace{ID: w.ID, Name: w.Name, Labels: labels[w.ID]}
	}
	return out, nil
}

// RecordOAuthConsent counts an app allowed, or denied, on the consent page.
func (c *controller) RecordOAuthConsent(ctx context.Context, req entity.RecordOAuthConsentRequest) {
	if req.UserID == 0 {
		return
	}
	action := entity.ActionOAuthConsentAllow
	switch {
	case !req.Allowed:
		action = entity.ActionOAuthConsentDeny
	case req.ReadOnly:
		action = entity.ActionOAuthConsentAllowReadOnly
	}
	resourceType, resourceID := entity.ResourceWorkspace, req.WorkspaceID
	if req.WorkspaceID == 0 {
		resourceType, resourceID = entity.ResourceUser, req.UserID
	}
	c.emitEvent(ctx, entity.CRUDEvent{
		Action:       action,
		WorkspaceID:  req.WorkspaceID,
		UserID:       req.UserID,
		ResourceType: resourceType,
		ResourceID:   resourceID,
		Actor:        entity.ActorHuman,
	})
}
