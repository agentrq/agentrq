// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package access

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/addon"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/rootaccount"
	"github.com/agentrq/agentrq/backend/internal/service/auth"
	"github.com/agentrq/agentrq/backend/internal/service/authz"
)

// AppAuthenticator says who an app's access token stands for: the person who
// let it in, with the app.
type AppAuthenticator func(ctx context.Context, token string) (auth.Identity, error)

// NewApps is a's Apps and the authenticator of their tokens, nil when no app
// gets in: an app is held to what it was allowed by checker alone, so without
// one there is none.
func NewApps(a *addon.Authn, checker *authz.Checker, authn auth.Authenticator, accounts Accounts) (*addon.Apps, AppAuthenticator) {
	if a == nil || a.Apps == nil || checker == nil {
		return nil, nil
	}
	return a.Apps, func(ctx context.Context, token string) (auth.Identity, error) {
		// A copy, as the add-on may keep it longer than its request's memory.
		token = strings.Clone(token)
		app, err := auth.AskAddOn(ctx, auth.AskWait, func(ctx context.Context) (addon.App, error) { return a.Apps.Authenticate(ctx, token) })
		if errors.Is(err, addon.ErrNotSignedIn) {
			return auth.Identity{}, err
		}
		// The instance was chosen by the account the token names.
		if err == nil && (app.UserID == rootaccount.ID || app.AccountID != addon.AppTokenAccount(token)) {
			return auth.Identity{}, addon.ErrNotSignedIn
		}
		if err != nil {
			return auth.Identity{}, fmt.Errorf("%w: %w", auth.ErrUnavailable, err)
		}
		who, err := identityOf(ctx, accounts, app.UserID)
		if errors.Is(err, entity.ErrNotFound) {
			return auth.Identity{}, addon.ErrNotSignedIn
		}
		if err != nil {
			return auth.Identity{}, fmt.Errorf("%w: %w", auth.ErrUnavailable, err)
		}
		if app.AccountID != app.UserID {
			who.Account = monoflake.ID(app.AccountID).String()
		}
		who.App = &app
		// The person may have been kept out, or have left the account, since.
		return authn.Identify(ctx, who)
	}
}
