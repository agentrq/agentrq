// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package access

import (
	"context"
	"errors"
	"testing"

	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/internal/service/auth"
)

func TestStartsIn(t *testing.T) {
	if StartsIn(nil) != nil || StartsIn(&addon.Authn{}) != nil {
		t.Error("an add-on that does not say was asked")
	}
	down := errors.New("down")
	for name, tc := range map[string]struct {
		account int64
		failing error
		want    string
		err     error
	}{
		"an account": {account: 9, want: monoflake.ID(9).String()},
		"no answer":  {account: 9, failing: down, err: down},
		"none":       {err: auth.ErrUnavailable},
		"no id":      {account: -1, err: auth.ErrUnavailable},
	} {
		t.Run(name, func(t *testing.T) {
			var asked int64
			got, err := StartsIn(&addon.Authn{StartsIn: func(_ context.Context, person int64) (int64, error) {
				asked = person
				return tc.account, tc.failing
			}})(t.Context(), monoflake.ID(5).String())
			if got != tc.want || !errors.Is(err, tc.err) || asked != 5 {
				t.Errorf("%q, %v, asked of %d", got, err, asked)
			}
			if tc.err != nil && !errors.Is(err, auth.ErrUnavailable) {
				t.Errorf("%v is not said as unavailable", err)
			}
		})
	}
}
