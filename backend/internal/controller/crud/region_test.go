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
	"github.com/golang/mock/gomock"
)

// In a region an account is made only for who chose that region.
func TestFindOrCreateUser_OnlyTheChosenRegionMakesAnAccount(t *testing.T) {
	boom := errors.New("boom")
	const refused = entity.ErrNoAccountInRegion
	for name, tc := range map[string]struct {
		server string
		req    entity.FindOrCreateUserRequest
		want   error
	}{
		"a plain sign-in":             {"us", entity.FindOrCreateUserRequest{}, refused},
		"a sign-up in another region": {"us", entity.FindOrCreateUserRequest{SignUpRegion: "eu"}, refused},
		"a sign-up in this one":       {"us", entity.FindOrCreateUserRequest{SignUpRegion: "us"}, boom},
		"the root administrator":      {"us", entity.FindOrCreateUserRequest{Root: true}, boom},
		"a server without regions":    {"", entity.FindOrCreateUserRequest{}, boom},
	} {
		t.Run(name, func(t *testing.T) {
			e := newTestController(t)
			e.controller.(*controller).region = tc.server
			tc.req.Email = "new@example.com"
			e.repo.EXPECT().FindUserByEmail(gomock.Any(), tc.req.Email).Return(model.User{}, base.ErrNotFound)
			if tc.want == boom {
				e.idgen.EXPECT().NextID().Return(int64(9))
				e.repo.EXPECT().CreateUser(gomock.Any(), gomock.Any()).Return(model.User{}, boom)
			}
			if _, err := e.controller.FindOrCreateUser(context.Background(), tc.req); !errors.Is(err, tc.want) {
				t.Fatalf("err = %v, want %v", err, tc.want)
			}
		})
	}
}

func TestFindOrCreateUser_AnAccountInTheRegionSignsIn(t *testing.T) {
	e := newTestController(t)
	e.controller.(*controller).region = "us"
	e.repo.EXPECT().FindUserByEmail(gomock.Any(), "old@example.com").Return(model.User{ID: 4, Email: "old@example.com"}, nil)
	got, err := e.controller.FindOrCreateUser(context.Background(), entity.FindOrCreateUserRequest{Email: "old@example.com"})
	if err != nil || got.User.ID != 4 {
		t.Fatalf("got %+v, %v", got, err)
	}
}
