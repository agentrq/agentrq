// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"context"
	"errors"
	"testing"
	"time"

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
			e.repo.EXPECT().CountUsers(gomock.Any()).Return(tc.count, tc.countErr)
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

// The seats taken are the accounts and the addresses add-ons reserve, each
// once across add-ons and apart from the address signing up, less those
// with an account: as the one count of accounts and open invitations was.
func TestSeatsTaken(t *testing.T) {
	ctx := context.Background()
	boom := errors.New("boom")
	e := newTestController(t)
	c := e.controller.(*controller)
	// No add-on reserves any: the accounts alone.
	e.repo.EXPECT().CountUsers(gomock.Any()).Return(int64(2), nil)
	if n, err := c.seatsTaken(ctx, "a@example.com", time.Now()); err != nil || n != 2 {
		t.Fatalf("no reservations: %d, %v", n, err)
	}
	// Accounts Ada and bo; new@ is invited twice and by a second add-on,
	// ada@ is invited but has an account.
	var reservedAt time.Time
	c.addOns.ReservedSeats = func(_ context.Context, now time.Time) ([]string, error) {
		reservedAt = now
		return []string{"ada@example.com", "new@example.com", " New@Example.com", ""}, nil
	}
	for _, tc := range []struct {
		email string
		asked []string
		known int64
		want  int64
	}{
		{"ada@example.com", []string{"new@example.com"}, 0, 3},
		{"new@example.com", []string{"ada@example.com"}, 1, 2},
		{"stranger@example.com", []string{"ada@example.com", "new@example.com"}, 1, 3},
	} {
		e.repo.EXPECT().CountUsers(gomock.Any()).Return(int64(2), nil)
		e.repo.EXPECT().CountAccountsWithEmails(gomock.Any(), tc.asked).Return(tc.known, nil)
		now := time.Unix(1700000000, 0)
		if n, err := c.seatsTaken(ctx, tc.email, now); err != nil || n != tc.want || !reservedAt.Equal(now) {
			t.Errorf("%s: %d, %v; want %d", tc.email, n, err, tc.want)
		}
	}
	// Only the address signing up reserved: nothing more to count.
	c.addOns.ReservedSeats = func(context.Context, time.Time) ([]string, error) { return []string{"a@example.com"}, nil }
	e.repo.EXPECT().CountUsers(gomock.Any()).Return(int64(2), nil)
	if n, err := c.seatsTaken(ctx, "a@example.com", time.Now()); err != nil || n != 2 {
		t.Errorf("its own reservation: %d, %v", n, err)
	}
	// Each failure stops the count.
	c.addOns.ReservedSeats = func(context.Context, time.Time) ([]string, error) { return nil, boom }
	e.repo.EXPECT().CountUsers(gomock.Any()).Return(int64(2), nil)
	if _, err := c.seatsTaken(ctx, "a@example.com", time.Now()); !errors.Is(err, boom) {
		t.Errorf("a failed reservation: %v", err)
	}
	c.addOns.ReservedSeats = func(context.Context, time.Time) ([]string, error) { return []string{"b@example.com"}, nil }
	e.repo.EXPECT().CountUsers(gomock.Any()).Return(int64(2), nil)
	e.repo.EXPECT().CountAccountsWithEmails(gomock.Any(), []string{"b@example.com"}).Return(int64(0), boom)
	if _, err := c.seatsTaken(ctx, "a@example.com", time.Now()); !errors.Is(err, boom) {
		t.Errorf("a failed account count: %v", err)
	}
}

func TestFindOrCreateUser_TheRootAdministratorIsNeverKeptOut(t *testing.T) {
	e := newTestController(t)
	e.controller.(*controller).license = maxUsers(1)
	boom := errors.New("boom")
	e.repo.EXPECT().FindUserByEmail(gomock.Any(), "root@agentrq.local").Return(model.User{}, base.ErrNotFound)
	// No seat count, and no id of its own to make: it goes on to CreateUser.
	e.repo.EXPECT().CreateUser(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, u model.User) (model.User, error) {
		if u.ID != 1 {
			t.Errorf("root is made with id %d, want 1", u.ID)
		}
		return model.User{}, boom
	})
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
