// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package auth

import (
	"context"
	"errors"
	"testing"
)

func TestAgentRights(t *testing.T) {
	alone := context.WithValue(context.Background(), CtxKeyMCPClaims, &Claims{})
	member := context.WithValue(context.Background(), CtxKeyMCPClaims, &Claims{Member: "bob"})
	says := func(shared bool, err error) *AgentRights {
		return NewAgentRights(func(_ context.Context, account int64) (bool, error) {
			if account != 7 {
				t.Errorf("asked about %d", account)
			}
			return shared, err
		})
	}
	for name, tc := range map[string]struct {
		rights *AgentRights
		ctx    context.Context
		want   error
	}{
		"nobody to ask":               {nil, alone, nil},
		"an add-on that says nothing": {NewAgentRights(nil), alone, nil},
		"alone":                       {says(false, nil), alone, nil},
		"others work in the account":  {says(true, nil), alone, ErrAgentNotOwner},
		"a member's token":            {says(false, nil), member, ErrAgentNotOwner},
		"a member's, nobody to ask":   {nil, member, ErrAgentNotOwner},
		"no answer":                   {says(false, errors.New("away")), alone, ErrAgentRightsUnknown},
		"a panic": {NewAgentRights(func(context.Context, int64) (bool, error) {
			panic("boom")
		}), alone, ErrAgentRightsUnknown},
	} {
		if got := tc.rights.Own(tc.ctx, 7); got != tc.want {
			t.Errorf("%s: %v, want %v", name, got, tc.want)
		}
	}
}
