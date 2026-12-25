// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package auth

import (
	"slices"
	"testing"
)

func TestSignInProviders(t *testing.T) {
	gitlab, okta := validProvider(), validProvider()
	okta.ID, okta.Name = "okta", "Okta"
	for _, tc := range []struct {
		name           string
		google, github string
		others         []OAuth2Provider
		want           []string
	}{
		{name: "none"},
		{name: "an empty list", others: []OAuth2Provider{}},
		{name: "Google", google: "g-id", want: []string{"Google"}},
		{name: "GitHub", github: "gh-id", want: []string{"GitHub"}},
		{name: "another", others: []OAuth2Provider{gitlab}, want: []string{"GitLab"}},
		{name: "all", google: "g-id", github: "gh-id", others: []OAuth2Provider{gitlab, okta}, want: []string{"Google", "GitHub", "GitLab", "Okta"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := SignInProviders(tc.google, tc.github, tc.others); !slices.Equal(got, tc.want) {
				t.Errorf("SignInProviders = %q, want %q", got, tc.want)
			}
		})
	}
}
