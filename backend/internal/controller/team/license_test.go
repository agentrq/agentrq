// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package team

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/service/license"
)

type maxUsers int

func (m maxUsers) Limits(context.Context) license.Limits { return license.Limits{MaxUsers: int(m)} }

func withMaxUsers(n int) option { return func(p *Params) { p.License = maxUsers(n) } }

func (f failing) LicenseSeats(ctx context.Context, email string, now time.Time) (int64, bool, error) {
	if f.method == "LicenseSeats" {
		return 0, false, errDB
	}
	return f.Repository.LicenseSeats(ctx, email, now)
}

func wantLicenseRefusal(t *testing.T, err error) {
	t.Helper()
	var te *entity.TeamError
	if !errors.As(err, &te) || te.Kind != entity.TeamForbidden || !strings.Contains(te.Message, "license allows") {
		t.Fatalf("err = %v, want the license's refusal", err)
	}
}

// The fixture has five accounts: alice, bob, carol, dave and eve.
func TestCreateInvitation_TheLicenseCountsAccountsAndOpenInvitations(t *testing.T) {
	each(t, func(f *fixture) {
		if _, err := f.c.CreateInvitation(f.ctx, f.ch(alice), "new1@example.com"); err != nil {
			t.Fatalf("the sixth seat: %v", err)
		}
		_, err := f.c.CreateInvitation(f.ctx, f.ch(alice), "new2@example.com")
		wantLicenseRefusal(t, err)

		// The invited address holds its seat already: inviting it again is
		// no new one, and meets the pending invitation, not the license.
		_, err = f.c.CreateInvitation(f.ctx, f.ch(alice), "New1@example.com")
		var te *entity.TeamError
		if !errors.As(err, &te) || te.Kind != entity.TeamConflict {
			t.Fatalf("inviting new1 again: err = %v, want the pending invitation's conflict", err)
		}

		// An account already on the server takes no new seat.
		if _, err := f.c.CreateInvitation(f.ctx, f.ch(alice), "Dave@example.com"); err != nil {
			t.Fatalf("an existing account: %v", err)
		}

		// An invitation that expired holds its seat no longer.
		f.now = f.now.Add(InvitationTTL + time.Hour)
		if _, err := f.c.CreateInvitation(f.ctx, f.ch(alice), "new2@example.com"); err != nil {
			t.Fatalf("after the first expired: %v", err)
		}
	}, withMaxUsers(6))
}

func TestCreateInvitation_AFullLicenseRefusesANewAddress(t *testing.T) {
	each(t, func(f *fixture) {
		_, err := f.c.CreateInvitation(f.ctx, f.ch(alice), "new@example.com")
		wantLicenseRefusal(t, err)

		f.c.(*controller).repo = failing{f.repo, "LicenseSeats"}
		if _, err := f.c.CreateInvitation(f.ctx, f.ch(alice), "new@example.com"); err == nil {
			t.Fatal("a failing count let the invitation through")
		}
	}, withMaxUsers(5))
}
