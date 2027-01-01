// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"context"
	"strings"
	"testing"

	"github.com/agentrq/agentrq/backend/addon"
)

// An add-on whose ClosedAccounts the controller turns down stops the start.
func TestCheckAddOnClosed(t *testing.T) {
	list := func(context.Context) ([]int64, error) { return nil, nil }
	whole := &addon.ClosedAccounts{List: list, Message: "closed", Pages: []string{"/billing"}}
	other := []builtAddOn{{name: "first", parts: addon.Parts{ClosedAccounts: whole}}}
	for name, c := range map[string]struct {
		closed *addon.ClosedAccounts
		before []builtAddOn
		want   string
	}{
		"none":              {},
		"none, after one":   {before: other},
		"whole":             {closed: whole, before: []builtAddOn{{name: "first"}}},
		"not whole":         {closed: &addon.ClosedAccounts{List: list}, want: "add-on billing: ClosedAccounts needs"},
		"a second one does": {closed: whole, before: other, want: "add-on billing: first closes accounts already"},
	} {
		err := checkAddOnParts("billing", addon.Parts{ClosedAccounts: c.closed}, c.before)
		if c.want == "" && err != nil || c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want)) {
			t.Errorf("%s: %v, want %q", name, err, c.want)
		}
	}
}
