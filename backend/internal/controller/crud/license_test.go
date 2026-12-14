// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"context"
	"errors"
	"testing"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/agentrq/agentrq/backend/internal/service/license"
	"github.com/golang/mock/gomock"
	"github.com/mustafaturan/monoflake"
)

type maxUsers int

func (m maxUsers) Limits(context.Context) license.Limits { return license.Limits{MaxUsers: int(m)} }

func TestFindOrCreateUser_TheLicenseLimitsNewAccounts(t *testing.T) {
	boom := errors.New("boom")
	for name, tc := range map[string]struct {
		count    int64
		countErr error
		want     error
	}{
		"full":            {count: 3, want: entity.ErrLicenseUserLimit},
		"the count fails": {countErr: boom, want: boom},
		"room for one":    {count: 2, want: boom}, // goes on, to CreateUser
	} {
		t.Run(name, func(t *testing.T) {
			e := newTestController(t)
			e.controller.(*controller).license = maxUsers(3)
			e.repo.EXPECT().FindUserByEmail(gomock.Any(), " New@Example.com").Return(model.User{}, base.ErrNotFound)
			// The seats are counted apart from the address's own, as
			// invitations keep it: lowercase.
			e.repo.EXPECT().LicenseSeats(gomock.Any(), "new@example.com", gomock.Any()).Return(tc.count, false, tc.countErr)
			if tc.countErr == nil && tc.count < 3 {
				e.idgen.EXPECT().NextID().Return(int64(9))
				e.repo.EXPECT().CreateUser(gomock.Any(), gomock.Any()).Return(model.User{}, boom)
			}
			_, err := e.controller.FindOrCreateUser(context.Background(), entity.FindOrCreateUserRequest{Email: " New@Example.com"})
			if !errors.Is(err, tc.want) {
				t.Fatalf("err = %v, want %v", err, tc.want)
			}
		})
	}
}

func TestFindOrCreateUser_TheRootAdministratorIsNeverKeptOut(t *testing.T) {
	e := newTestController(t)
	e.controller.(*controller).license = maxUsers(1)
	boom := errors.New("boom")
	e.repo.EXPECT().FindUserByEmail(gomock.Any(), "root@agentrq.local").Return(model.User{}, base.ErrNotFound)
	// No seat count: it goes on to CreateUser.
	e.idgen.EXPECT().NextID().Return(int64(9))
	e.repo.EXPECT().CreateUser(gomock.Any(), gomock.Any()).Return(model.User{}, boom)
	if _, err := e.controller.FindOrCreateUser(context.Background(), entity.FindOrCreateUserRequest{Email: "root@agentrq.local", Root: true}); !errors.Is(err, boom) {
		t.Fatalf("err = %v", err)
	}
}

func TestFindOrCreateUser_AnExistingAccountSignsInWhenFull(t *testing.T) {
	e := newTestController(t)
	e.controller.(*controller).license = maxUsers(1)
	e.repo.EXPECT().FindUserByEmail(gomock.Any(), "old@example.com").Return(model.User{ID: 4, Email: "old@example.com", Name: "Old"}, nil)
	if rs, err := e.controller.FindOrCreateUser(context.Background(), entity.FindOrCreateUserRequest{Email: "old@example.com"}); err != nil || rs.User.ID != 4 {
		t.Fatalf("%+v %v", rs, err)
	}
}

func TestCountRunningAgents(t *testing.T) {
	e := newTestController(t)
	uid := monoflake.ID(7).String()
	e.repo.EXPECT().CountLiveSessionsByUser(gomock.Any(), int64(7)).Return(map[int64]int{1: 2, 5: 3}, nil)
	if n, err := e.controller.CountRunningAgents(context.Background(), uid); err != nil || n != 5 {
		t.Fatalf("n = %d, %v", n, err)
	}
	boom := errors.New("boom")
	e.repo.EXPECT().CountLiveSessionsByUser(gomock.Any(), int64(7)).Return(nil, boom)
	if _, err := e.controller.CountRunningAgents(context.Background(), uid); !errors.Is(err, boom) {
		t.Fatalf("err = %v", err)
	}
}
