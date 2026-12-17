// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package auth

import (
	"context"

	"golang.org/x/oauth2"
)

// ErrEmailNotVerified is returned by Exchange when the provider has no
// verified email address for the account. Accounts are matched by email, so
// such a sign-in is refused rather than trusted.
const ErrEmailNotVerified err = "no verified email address"

type User struct {
	ID      string `json:"id"`
	Sub     string `json:"sub"`
	Email   string `json:"email"`
	Name    string `json:"name"`
	Picture string `json:"picture"`
}

type Service interface {
	// GetAuthURL and Exchange send the provider back to callbackURL, or with
	// none to the one the service was made with. Both of one sign-in name the
	// same, as a provider refuses a code sent back anywhere else.
	GetAuthURL(state, callbackURL string) string
	Exchange(ctx context.Context, code, callbackURL string) (*User, error)
}

// backTo names callbackURL as the provider's redirect_uri in place of the
// configured one; nothing for none.
func backTo(callbackURL string) []oauth2.AuthCodeOption {
	if callbackURL == "" {
		return nil
	}
	return []oauth2.AuthCodeOption{oauth2.SetAuthURLParam("redirect_uri", callbackURL)}
}
