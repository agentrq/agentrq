// Copyright 2027 Contextual, Inc. https://agentrq.com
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
	"github.com/golang/mock/gomock"
)

// With sign-ups off a new account is made for root and for an address with a
// reserved seat alone, in its region.
func TestFindOrCreateUser_SignUpsOff(t *testing.T) {
	boom, down := errors.New("boom"), errors.New("database is down")
	holds := func(emails ...string) func(context.Context, time.Time) ([]string, error) {
		return func(context.Context, time.Time) ([]string, error) { return emails, nil }
	}
	for name, tc := range map[string]struct {
		region   string
		reserved func(context.Context, time.Time) ([]string, error)
		req      entity.FindOrCreateUserRequest
		want     error // boom once it goes on, to CreateUser
	}{
		"no add-on that invites":      {want: entity.ErrSignUpsOff},
		"nobody is invited":           {reserved: holds(), want: entity.ErrSignUpsOff},
		"somebody else is invited":    {reserved: holds("other@example.com"), want: entity.ErrSignUpsOff},
		"invited":                     {reserved: holds("other@example.com", " new@example.COM"), want: boom},
		"the invitations fail":        {reserved: func(context.Context, time.Time) ([]string, error) { return nil, down }, want: down},
		"the root administrator":      {req: entity.FindOrCreateUserRequest{Root: true}, want: boom},
		"the region's sign-up page":   {region: "us", req: entity.FindOrCreateUserRequest{SignUpRegion: "us"}, want: entity.ErrSignUpsOff},
		"a sign-in in a region":       {region: "us", want: entity.ErrSignUpsOff},
		"invited, signs in there":     {region: "us", reserved: holds("new@example.com"), want: entity.ErrNoAccountInRegion},
		"invited, signs up in region": {region: "us", reserved: holds("new@example.com"), req: entity.FindOrCreateUserRequest{SignUpRegion: "us"}, want: boom},
	} {
		t.Run(name, func(t *testing.T) {
			e := newTestController(t)
			c := e.controller.(*controller)
			c.signUpsOff, c.region, c.addOns.ReservedSeats = true, tc.region, tc.reserved
			tc.req.Email = "New@Example.com"
			e.repo.EXPECT().FindUserByEmail(gomock.Any(), tc.req.Email).Return(model.User{}, base.ErrNotFound)
			if tc.want == boom {
				e.idgen.EXPECT().NextID().Return(int64(9))
				e.repo.EXPECT().CreateUser(gomock.Any(), gomock.Any()).Return(model.User{}, boom)
			}
			if _, err := c.FindOrCreateUser(context.Background(), tc.req); !errors.Is(err, tc.want) {
				t.Fatalf("err = %v, want %v", err, tc.want)
			}
		})
	}
}

func TestFindOrCreateUser_AnAccountSignsInWithSignUpsOff(t *testing.T) {
	e := newTestController(t)
	e.controller.(*controller).signUpsOff = true
	e.repo.EXPECT().FindUserByEmail(gomock.Any(), "old@example.com").Return(model.User{ID: 4, Email: "old@example.com"}, nil)
	if rs, err := e.controller.FindOrCreateUser(context.Background(), entity.FindOrCreateUserRequest{Email: "old@example.com"}); err != nil || rs.User.ID != 4 {
		t.Fatalf("%+v %v", rs, err)
	}
}
