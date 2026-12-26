// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package siteshare

import (
	"context"
	"errors"
	"testing"

	"github.com/golang/mock/gomock"

	"github.com/agentrq/agentrq/backend/internal/controller/sitetools"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	mock_idgen "github.com/agentrq/agentrq/backend/internal/service/mocks/idgen"
	mock_repository "github.com/agentrq/agentrq/backend/internal/service/mocks/repository"
)

var errRepo = errors.New("database unavailable")

func newStore(t *testing.T) (Store, *mock_repository.MockRepository, *mock_idgen.MockService) {
	t.Helper()
	ctrl := gomock.NewController(t)
	repo := mock_repository.NewMockRepository(ctrl)
	ids := mock_idgen.NewMockService(ctrl)
	return Store{Repo: repo, IDs: ids}, repo, ids
}

// expectWorkspace answers the lookup of workspace id, a fork of forkOf when
// that is not zero.
func expectWorkspace(repo *mock_repository.MockRepository, id, forkOf int64) {
	repo.EXPECT().SystemGetWorkspace(gomock.Any(), id).Return(model.Workspace{ID: id, UserID: 7, ForkOfID: forkOf}, nil)
}

func TestStoreOwnsWorkspace(t *testing.T) {
	s, repo, _ := newStore(t)
	repo.EXPECT().CheckWorkspaceAccess(gomock.Any(), int64(70), int64(7)).Return(true, nil)
	if ok, err := s.OwnsWorkspace(context.Background(), 7, 70); !ok || err != nil {
		t.Fatalf("OwnsWorkspace = %v, %v", ok, err)
	}
}

func TestStoreUpsert(t *testing.T) {
	share := entity.SiteShare{
		UserID: 7, WorkspaceID: 70, Origin: "https://a.com", BrowserID: "b1", InstanceID: "pod-a",
		LastURL: "https://a.com/x", Tools: []entity.SiteTool{{Name: "search"}},
	}
	for _, tc := range []struct {
		name     string
		sharedTo int64
		existing []model.SiteShare
		changed  bool
	}{
		{"new", 70, []model.SiteShare{{Origin: "https://b.com", WorkspaceID: 70}}, true},
		{"same workspace", 70, []model.SiteShare{{Origin: "https://a.com", WorkspaceID: 70}}, false},
		{"moved", 70, []model.SiteShare{{Origin: "https://a.com", WorkspaceID: 71}}, true},
		// A site shared with a fork is filed under its parent, where the fork reads it.
		{"to a fork", 72, []model.SiteShare{{Origin: "https://a.com", WorkspaceID: 70}}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, repo, ids := newStore(t)
			if tc.sharedTo == 70 {
				expectWorkspace(repo, 70, 0)
			} else {
				expectWorkspace(repo, tc.sharedTo, 70)
			}
			share := share
			share.WorkspaceID = tc.sharedTo
			var fork int64
			if tc.sharedTo != 70 {
				fork = tc.sharedTo
			}
			repo.EXPECT().ListSiteSharesForUser(gomock.Any(), int64(7)).Return(tc.existing, nil)
			ids.EXPECT().NextID().Return(int64(900))
			repo.EXPECT().UpsertSiteShare(gomock.Any(), model.SiteShare{
				ID: 900, UserID: 7, WorkspaceID: 70, ForkWorkspaceID: fork, Origin: "https://a.com", BrowserID: "b1", InstanceID: "pod-a",
				LastURL: "https://a.com/x", Tools: `[{"name":"search","description":""}]`, AlwaysAllow: "[]",
			}, int64(3), false).Return(model.SiteShare{}, nil)
			filed, changed, err := s.Upsert(context.Background(), share, 3, false)
			if err != nil || filed != 70 || changed != tc.changed {
				t.Fatalf("Upsert = %d, %v, %v; want 70, changed %v", filed, changed, err, tc.changed)
			}
		})
	}
}

// No tools is an empty list in the row, not "null".
func TestStoreUpsertNoTools(t *testing.T) {
	s, repo, ids := newStore(t)
	expectWorkspace(repo, 70, 0)
	repo.EXPECT().ListSiteSharesForUser(gomock.Any(), int64(7)).Return(nil, nil)
	ids.EXPECT().NextID().Return(int64(900))
	repo.EXPECT().UpsertSiteShare(gomock.Any(), gomock.Any(), int64(3), gomock.Any()).DoAndReturn(
		func(_ context.Context, m model.SiteShare, _ int64, _ bool) (model.SiteShare, error) {
			if m.Tools != "[]" {
				t.Errorf("tools = %q, want []", m.Tools)
			}
			return m, nil
		})
	if _, _, err := s.Upsert(context.Background(), entity.SiteShare{UserID: 7, WorkspaceID: 70, Origin: "https://a.com"}, 3, false); err != nil {
		t.Fatal(err)
	}
}

func TestStoreUpsertErrors(t *testing.T) {
	t.Run("workspace", func(t *testing.T) {
		s, repo, _ := newStore(t)
		repo.EXPECT().SystemGetWorkspace(gomock.Any(), int64(70)).Return(model.Workspace{}, errRepo)
		if _, _, err := s.Upsert(context.Background(), entity.SiteShare{UserID: 7, WorkspaceID: 70}, 3, false); !errors.Is(err, errRepo) {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("list", func(t *testing.T) {
		s, repo, _ := newStore(t)
		expectWorkspace(repo, 0, 0)
		repo.EXPECT().ListSiteSharesForUser(gomock.Any(), int64(7)).Return(nil, errRepo)
		if _, _, err := s.Upsert(context.Background(), entity.SiteShare{UserID: 7}, 3, false); !errors.Is(err, errRepo) {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("upsert", func(t *testing.T) {
		s, repo, ids := newStore(t)
		expectWorkspace(repo, 0, 0)
		repo.EXPECT().ListSiteSharesForUser(gomock.Any(), int64(7)).Return(nil, nil)
		ids.EXPECT().NextID().Return(int64(900))
		repo.EXPECT().UpsertSiteShare(gomock.Any(), gomock.Any(), int64(3), gomock.Any()).Return(model.SiteShare{}, errRepo)
		if _, _, err := s.Upsert(context.Background(), entity.SiteShare{UserID: 7}, 3, false); !errors.Is(err, errRepo) {
			t.Fatalf("err = %v", err)
		}
	})
}

// What is known to be shared is asked for as that, and one that has ended is
// said to be so.
func TestStoreUpsertOfAnEndedShare(t *testing.T) {
	for _, made := range []bool{false, true} {
		s, repo, ids := newStore(t)
		expectWorkspace(repo, 70, 70)
		ids.EXPECT().NextID().Return(int64(9))
		repo.EXPECT().ListSiteSharesForUser(gomock.Any(), int64(7)).Return(nil, nil)
		repo.EXPECT().UpsertSiteShare(gomock.Any(), gomock.Any(), int64(3), made).Return(model.SiteShare{}, base.ErrSiteShareEnded)
		_, changed, err := s.Upsert(context.Background(), entity.SiteShare{UserID: 7, WorkspaceID: 70, Origin: "https://a.com", BrowserID: "b1"}, 3, made)
		if changed || !errors.Is(err, sitetools.ErrEnded) {
			t.Fatalf("Upsert = %v, %v", changed, err)
		}
	}
}

func TestStoreDelete(t *testing.T) {
	// The repository says whether the browser holds it.
	for name, held := range map[string]bool{"shared": true, "by a browser that never had it": false} {
		t.Run(name, func(t *testing.T) {
			s, repo, _ := newStore(t)
			repo.EXPECT().ListSiteSharesForUser(gomock.Any(), int64(7)).Return([]model.SiteShare{{Origin: "https://a.com", WorkspaceID: 70}}, nil)
			repo.EXPECT().DeleteSiteShare(gomock.Any(), rowOnB1, "https://a.com").Return(held, nil)
			ws, deleted, err := s.Delete(context.Background(), onB1, "https://a.com")
			if ws != 70 || deleted != held || err != nil {
				t.Fatalf("Delete = %d, %v, %v", ws, deleted, err)
			}
		})
	}
	t.Run("not shared", func(t *testing.T) {
		s, repo, _ := newStore(t)
		repo.EXPECT().ListSiteSharesForUser(gomock.Any(), int64(7)).Return(nil, nil)
		repo.EXPECT().DeleteSiteShare(gomock.Any(), rowOnB1, "https://a.com").Return(false, nil)
		if _, deleted, err := s.Delete(context.Background(), onB1, "https://a.com"); deleted || err != nil {
			t.Fatalf("Delete = %v, %v", deleted, err)
		}
	})
	t.Run("list error", func(t *testing.T) {
		s, repo, _ := newStore(t)
		repo.EXPECT().ListSiteSharesForUser(gomock.Any(), int64(7)).Return(nil, errRepo)
		if _, _, err := s.Delete(context.Background(), onB1, "https://a.com"); !errors.Is(err, errRepo) {
			t.Fatalf("err = %v", err)
		}
	})
}

func TestStoreListForUser(t *testing.T) {
	s, repo, _ := newStore(t)
	repo.EXPECT().ListSiteSharesForUser(gomock.Any(), int64(7)).Return([]model.SiteShare{
		{UserID: 7, WorkspaceID: 70, Origin: "https://a.com", BrowserID: "b1", InstanceID: "pod-a", LastURL: "https://a.com/x",
			Tools: `[{"name":"search","description":"d"}]`, AlwaysAllow: `["search"]`},
	}, nil)
	got, err := s.ListForUser(context.Background(), 7)
	if err != nil || len(got) != 1 {
		t.Fatalf("ListForUser = %+v, %v", got, err)
	}
	g := got[0]
	if g.UserID != 7 || g.WorkspaceID != 70 || g.Origin != "https://a.com" || g.BrowserID != "b1" || g.InstanceID != "pod-a" ||
		g.LastURL != "https://a.com/x" || len(g.Tools) != 1 || g.Tools[0].Description != "d" || len(g.AlwaysAllow) != 1 {
		t.Errorf("share = %+v", g)
	}

	s, repo, _ = newStore(t)
	repo.EXPECT().ListSiteSharesForUser(gomock.Any(), int64(7)).Return(nil, errRepo)
	if _, err := s.ListForUser(context.Background(), 7); !errors.Is(err, errRepo) {
		t.Fatalf("err = %v", err)
	}
}

// A share names its fork only while that is still a fork of the workspace it
// is filed under.
func TestStoreListForUserForks(t *testing.T) {
	for name, tc := range map[string]struct {
		parent int64
		err    error
		want   int64
	}{
		"a fork":                {parent: 70, want: 71},
		"a fork of another":     {parent: 80},
		"a fork no longer one":  {},
		"a fork merged or gone": {err: base.ErrNotFound},
	} {
		t.Run(name, func(t *testing.T) {
			s, repo, _ := newStore(t)
			repo.EXPECT().ListSiteSharesForUser(gomock.Any(), int64(7)).Return([]model.SiteShare{{WorkspaceID: 70, ForkWorkspaceID: 71}}, nil)
			repo.EXPECT().SystemGetWorkspace(gomock.Any(), int64(71)).Return(model.Workspace{ID: 71, ForkOfID: tc.parent}, tc.err)
			got, err := s.ListForUser(context.Background(), 7)
			if err != nil || len(got) != 1 || got[0].WorkspaceID != 70 || got[0].ForkWorkspaceID != tc.want {
				t.Fatalf("ListForUser = %+v, %v; want fork %d", got, err, tc.want)
			}
		})
	}

	s, repo, _ := newStore(t)
	repo.EXPECT().ListSiteSharesForUser(gomock.Any(), int64(7)).Return([]model.SiteShare{{WorkspaceID: 70, ForkWorkspaceID: 71}}, nil)
	repo.EXPECT().SystemGetWorkspace(gomock.Any(), int64(71)).Return(model.Workspace{}, errRepo)
	if _, err := s.ListForUser(context.Background(), 7); !errors.Is(err, errRepo) {
		t.Fatalf("err = %v", err)
	}
}

func TestStoreRevoke(t *testing.T) {
	s, repo, _ := newStore(t)
	repo.EXPECT().DeleteSiteShareAsFiled(gomock.Any(), rowOnB1, "https://a.com", int64(70)).Return(true, nil)
	deleted, err := s.Revoke(context.Background(), onB1, entity.SiteShare{UserID: 7, WorkspaceID: 70, Origin: "https://a.com", BrowserID: "b1", InstanceID: "i1"})
	if !deleted || err != nil {
		t.Fatalf("Revoke = %v, %v", deleted, err)
	}
}

func TestStoreForget(t *testing.T) {
	s, repo, _ := newStore(t)
	repo.EXPECT().ForgetSiteShare(gomock.Any(), rowOnB1, "https://a.com").Return(errRepo)
	if err := s.Forget(context.Background(), onB1, "https://a.com"); !errors.Is(err, errRepo) {
		t.Fatal(err)
	}
}

var (
	onB1    = entity.SiteBrowser{UserID: 7, BrowserID: "b1", ConnectionID: 3}
	rowOnB1 = model.SiteBrowser{UserID: 7, BrowserID: "b1", ConnectionID: 3}
)

// A connection is numbered as it begins, and one that is not the latest is
// said to be so.
func TestStoreConnect(t *testing.T) {
	for _, tc := range []struct{ fails, want error }{{}, {errRepo, errRepo}, {base.ErrSiteConnectionOld, sitetools.ErrOldConnection}} {
		s, repo, ids := newStore(t)
		ids.EXPECT().NextID().Return(int64(3))
		repo.EXPECT().ConnectSiteBrowser(gomock.Any(), rowOnB1).Return(tc.fails)
		by, err := s.Connect(context.Background(), 7, "b1")
		if by != onB1 || !errors.Is(err, tc.want) {
			t.Fatalf("Connect = %+v, %v; want %v", by, err, tc.want)
		}
	}
}
