// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package access

import (
	"context"
	"errors"
	"testing"
	"time"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/service/auth"
)

// memberAccounts finds everybody, or fails with no.
type memberAccounts struct{ no error }

func (a memberAccounts) FindUserByID(context.Context, int64) (entity.User, error) {
	return entity.User{}, a.no
}

// recheck answers no about whoever it is asked of, and keeps who that was.
type recheck struct {
	auth.Authenticator
	no    error
	asked *auth.Identity
}

func (r recheck) Recheck(_ context.Context, who auth.Identity) error {
	*r.asked = who
	return r.no
}

func TestMembersAnswerAsASessionWould(t *testing.T) {
	ctx := context.Background()
	m := NewMembers()
	if err := m.Check(ctx, "2", "1"); !errors.Is(err, auth.ErrAccountNotAllowed) || m.Gone(ctx, "2", "1") != nil {
		t.Errorf("with nobody to ask: %v", err)
	}

	var asked auth.Identity
	down := errors.New("down")
	for name, tc := range map[string]struct {
		found, answer, want error
	}{
		"a member":      {},
		"removed":       {answer: auth.ErrAccountNotAllowed, want: auth.ErrAccountNotAllowed},
		"deleted":       {found: entity.ErrNotFound, want: auth.ErrAccountNotAllowed},
		"no account DB": {found: down, want: auth.ErrUnavailable},
	} {
		m.Use(recheck{no: tc.answer, asked: &asked}, memberAccounts{tc.found})
		if err := m.Check(ctx, "2", "1"); !errors.Is(err, tc.want) {
			t.Errorf("%s: %v, want %v", name, err, tc.want)
		}
	}
	if asked.PersonID == "" || asked.Account != "1" {
		t.Errorf("asked about %+v", asked)
	}
}

// A member whose own account is deleted keeps nothing open either.
func TestADeletedMembersConnectionIsClosed(t *testing.T) {
	m := NewMembers()
	m.Use(auth.NewAddOnAuthenticator(nil, 0, nil, nil), memberAccounts{entity.ErrNotFound})
	select {
	case <-m.Gone(context.Background(), "2", "1"):
	case <-time.After(5 * time.Second):
		t.Error("still open")
	}
}
