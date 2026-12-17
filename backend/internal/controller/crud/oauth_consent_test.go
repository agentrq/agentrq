// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/mustafaturan/monoflake"
)

type consentRepo struct {
	base.Repository
	userID             int64
	listErr, sharesErr error
}

func (r *consentRepo) ListWorkspacesByActivity(_ context.Context, userID int64) ([]model.Workspace, error) {
	r.userID = userID
	return []model.Workspace{{ID: 2, Name: "Busy"}, {ID: 1, Name: "Quiet"}}, r.listErr
}

func (r *consentRepo) ListWorkspaceTeamNames(_ context.Context, userID int64) ([]base.WorkspaceTeamName, error) {
	if userID != r.userID {
		return nil, errors.New("asked for another user's shares")
	}
	return []base.WorkspaceTeamName{{WorkspaceID: 1, TeamName: "Acme"}, {WorkspaceID: 1, TeamName: "Beta"}}, r.sharesErr
}

func TestListConsentWorkspaces(t *testing.T) {
	repo := &consentRepo{}
	c := &controller{repository: repo}
	got, err := c.ListConsentWorkspaces(context.Background(), monoflake.ID(42).String())
	want := []entity.ConsentWorkspace{{ID: 2, Name: "Busy"}, {ID: 1, Name: "Quiet", Teams: []string{"Acme", "Beta"}}}
	if err != nil || !reflect.DeepEqual(got, want) || repo.userID != 42 {
		t.Errorf("listed %+v (%v) for %d, want %+v for 42", got, err, repo.userID, want)
	}
}

func TestListConsentWorkspacesFailures(t *testing.T) {
	down := errors.New("database down")
	for _, repo := range []*consentRepo{{listErr: down}, {sharesErr: down}} {
		c := &controller{repository: repo}
		if got, err := c.ListConsentWorkspaces(context.Background(), monoflake.ID(42).String()); !errors.Is(err, down) || got != nil {
			t.Errorf("answered %+v, %v, want the failure", got, err)
		}
	}
}

type redeemRepo struct {
	base.Repository
	got     []model.OAuthCodeRedemption
	expired time.Time
}

func (r *redeemRepo) RedeemOAuthCode(_ context.Context, redemption model.OAuthCodeRedemption, expired time.Time) (bool, error) {
	r.got, r.expired = append(r.got, redemption), expired
	return true, nil
}

func TestRedeemOAuthCode(t *testing.T) {
	repo := &redeemRepo{}
	c := &controller{repository: repo}
	if first, err := c.RedeemOAuthCode(context.Background(), ""); first || err != nil || len(repo.got) != 0 {
		t.Errorf("a code with no ID: %v, %v, stored %v", first, err, repo.got)
	}
	if first, err := c.RedeemOAuthCode(context.Background(), "code-1"); !first || err != nil {
		t.Errorf("= %v, %v", first, err)
	}
	if len(repo.got) != 1 || repo.got[0].CodeID != "code-1" || time.Since(repo.got[0].RedeemedAt) > time.Minute || repo.got[0].RedeemedAt.Sub(repo.expired) != keepRedeemedCodes {
		t.Errorf("stored %+v, expiring those before %v", repo.got, repo.expired)
	}
}
