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

	"github.com/agentrq/agentrq/backend/addon"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/mustafaturan/monoflake"
)

type consentRepo struct {
	base.Repository
	userID  int64
	listErr error
}

func (r *consentRepo) ListWorkspacesByActivity(_ context.Context, userID int64) ([]model.Workspace, error) {
	r.userID = userID
	return []model.Workspace{{ID: 2, Name: "Busy"}, {ID: 1, Name: "Quiet"}}, r.listErr
}

// labels writes names beside the workspaces, for userID 42 alone.
func labels(byWorkspace map[int64][]string, unnamed, find string, err error) addon.ConsentLabels {
	return addon.ConsentLabels{Unnamed: unnamed, Find: find, Labels: func(_ context.Context, userID int64) (map[int64][]string, error) {
		if userID != 42 {
			return nil, errors.New("asked for another user's labels")
		}
		return byWorkspace, err
	}}
}

// Each workspace carries every add-on's labels, in the order they
// registered, each with its own word for a name that could mislead; the
// search names what each add-on's labels name. A label for a workspace not
// offered is left out.
func TestListConsentWorkspaces(t *testing.T) {
	repo := &consentRepo{}
	c := &controller{repository: repo, addOns: AddOns{ConsentLabels: []addon.ConsentLabels{
		labels(map[int64][]string{1: {"Acme", "Beta"}, 9: {"Gone"}}, "a team", "team", nil),
		labels(map[int64][]string{1: {"Roadmap"}, 2: {"Ops"}}, "a board", "", nil),
	}}}
	got, err := c.ListConsentWorkspaces(context.Background(), monoflake.ID(42).String())
	want := entity.ConsentWorkspaces{Find: []string{"team"}, Workspaces: []entity.ConsentWorkspace{
		{ID: 2, Name: "Busy", Labels: []entity.ConsentLabel{{Name: "Ops", Unnamed: "a board"}}},
		{ID: 1, Name: "Quiet", Labels: []entity.ConsentLabel{{Name: "Acme", Unnamed: "a team"}, {Name: "Beta", Unnamed: "a team"}, {Name: "Roadmap", Unnamed: "a board"}}},
	}}
	if err != nil || !reflect.DeepEqual(got, want) || repo.userID != 42 {
		t.Errorf("listed %+v (%v) for %d, want %+v for 42", got, err, repo.userID, want)
	}
	// No add-on: the workspaces alone.
	c.addOns = AddOns{}
	got, err = c.ListConsentWorkspaces(context.Background(), monoflake.ID(42).String())
	if err != nil || len(got.Workspaces) != 2 || got.Workspaces[1].Labels != nil || got.Find != nil {
		t.Errorf("with no add-on: %+v, %v", got, err)
	}
}

func TestListConsentWorkspacesFailures(t *testing.T) {
	down := errors.New("database down")
	for _, c := range []*controller{
		{repository: &consentRepo{listErr: down}},
		{repository: &consentRepo{}, addOns: AddOns{ConsentLabels: []addon.ConsentLabels{labels(nil, "a team", "team", down)}}},
	} {
		if got, err := c.ListConsentWorkspaces(context.Background(), monoflake.ID(42).String()); !errors.Is(err, down) || got.Workspaces != nil {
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
