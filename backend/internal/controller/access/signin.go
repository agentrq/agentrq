// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Package access answers, on the doors outside the REST routes, who is at one
// and what they may do there: the event streams, the terminals, the shared
// websites, and what is sent to an account.
package access

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"time"

	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/addon"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/rootaccount"
	mapper "github.com/agentrq/agentrq/backend/internal/mapper/model"
	"github.com/agentrq/agentrq/backend/internal/service/auth"
)

// Accounts reads an account.
type Accounts interface {
	FindUserByID(ctx context.Context, id int64) (entity.User, error)
}

func identityOf(ctx context.Context, accounts Accounts, userID int64) (auth.Identity, error) {
	u, err := accounts.FindUserByID(ctx, userID)
	return mapper.FromUserEntityToIdentity(userID, u), err
}

// NewAuthenticator says who a session stands for: the server's own check, and
// then the add-on that signs people in, asked again every recheckEvery about a
// connection that stays open. With no add-on, only root's session is one.
func NewAuthenticator(tokens auth.TokenService, a *addon.Authn, recheckEvery time.Duration) auth.Authenticator {
	if a == nil {
		return auth.NewRootAuthenticator(tokens)
	}
	var worksOn auth.WorksOn
	if a.WorksOn != nil {
		worksOn = func(ctx context.Context, personID, accountID string) (bool, error) {
			return a.WorksOn(ctx, monoflake.IDFromBase62(personID).Int64(), monoflake.IDFromBase62(accountID).Int64())
		}
	}
	return auth.NewAddOnAuthenticator(tokens, recheckEvery, func(ctx context.Context, token string) (auth.Identity, error) {
		id, err := a.Authenticate(ctx, token)
		if err != nil {
			return auth.Identity{}, err
		}
		return mapper.FromAddOnIdentityToIdentity(id), nil
	}, worksOn, noAccount(a))
}

// noAccount asks the add-on who has no account of their own; nil with none
// that says.
func noAccount(a *addon.Authn) auth.NoAccount {
	if a.NoAccount == nil {
		return nil
	}
	return func(ctx context.Context, personID string) (bool, error) {
		return a.NoAccount.Is(ctx, monoflake.IDFromBase62(personID).Int64())
	}
}

// startsInWait bounds the question of where a person starts.
const startsInWait = 10 * time.Second

// StartsIn says which account a browser that keeps no choice for personID
// starts on, as the add-on that signs people in answers it: nil with none that
// does. No answer, and no account, are ErrUnavailable, never their own.
func StartsIn(a *addon.Authn) func(ctx context.Context, personID string) (string, error) {
	if a == nil || a.StartsIn == nil {
		return nil
	}
	return func(ctx context.Context, personID string) (string, error) {
		account, err := auth.AskAddOn(ctx, startsInWait, func(ctx context.Context) (int64, error) {
			return a.StartsIn(ctx, monoflake.IDFromBase62(personID).Int64())
		})
		if err != nil {
			// Not wrapped: an ErrNotSignedIn from here must not pass for one of
			// Authenticate's, which signs them in on their own.
			return "", fmt.Errorf("%w: %v", auth.ErrUnavailable, err)
		}
		if account <= 0 {
			return "", fmt.Errorf("%w: it starts them on no account", auth.ErrUnavailable)
		}
		return monoflake.ID(account).String(), nil
	}
}

// KeptOut watches over a person's open connection to accountID, and closes the
// channel once the person is kept out or deleted, or may no longer work on that
// account. The person is read each time, as a ticket names them by id alone. Root on its
// own account is never kept out, so not read: a database that fails for a
// moment would close its connections.
func KeptOut(authn auth.Authenticator, accounts Accounts) func(ctx context.Context, personID, accountID int64) <-chan struct{} {
	return func(ctx context.Context, personID, accountID int64) <-chan struct{} {
		if personID == rootaccount.ID && accountID == personID {
			return nil
		}
		return authn.Watch(ctx, func(ctx context.Context) (auth.Identity, error) {
			who, err := identityOf(ctx, accounts, personID)
			// Deleted: a server that has not yet read of it need not wait to. A
			// failed look-up is no deletion.
			if errors.Is(err, entity.ErrNotFound) {
				err = addon.ErrNotSignedIn
			}
			if accountID != personID {
				who.Account = monoflake.ID(accountID).String()
			}
			return who, err
		})
	}
}

// AccountKeptOut is KeptOut about an account and not about who holds it: what
// its agents show goes on for those who work there.
func AccountKeptOut(authn auth.Authenticator, accounts Accounts) func(ctx context.Context, accountID int64) <-chan struct{} {
	return func(ctx context.Context, accountID int64) <-chan struct{} {
		return KeptOut(ofItsAccount{authn}, accounts)(ctx, accountID, accountID)
	}
}

type ofItsAccount struct{ auth.Authenticator }

func (a ofItsAccount) Watch(ctx context.Context, who func(ctx context.Context) (auth.Identity, error)) <-chan struct{} {
	return a.Authenticator.Watch(ctx, func(ctx context.Context) (auth.Identity, error) {
		id, err := who(ctx)
		id.ForItsAccount = true
		return id, err
	})
}

// StillAdmitted asks once, before a connection a ticket opens, what KeptOut
// asks while it is open: the ticket may be from before.
func StillAdmitted(authn auth.Authenticator, accounts Accounts) func(ctx context.Context, personID, accountID int64) error {
	return func(ctx context.Context, personID, accountID int64) error {
		if personID == rootaccount.ID && accountID == personID {
			return nil
		}
		who, err := identityOf(ctx, accounts, personID)
		if errors.Is(err, entity.ErrNotFound) {
			return addon.ErrNotSignedIn
		}
		if err != nil {
			return fmt.Errorf("%w: %w", auth.ErrUnavailable, err)
		}
		if accountID != personID {
			who.Account = monoflake.ID(accountID).String()
		}
		return authn.Recheck(ctx, who)
	}
}

const (
	// SendWait is an add-on's to answer in before something is sent.
	SendWait = 2 * time.Second
	// sendRest is how long one that let it pass is not asked again.
	sendRest = 30 * time.Second
)

// IsKeptOut asks once, before an account is sent something. a is the add-on
// that signs people in; nil, nothing is sent to anyone but root. One that only
// fails, as one that is on but not running does, keeps nobody out. One that
// hangs is left alone for a while: every account's email waits on the same two
// workers.
func IsKeptOut(a *addon.Authn, authn auth.Authenticator, accounts Accounts, wait time.Duration) func(ctx context.Context, userID int64) bool {
	if a == nil {
		return func(_ context.Context, userID int64) bool { return userID != rootaccount.ID }
	}
	var hung atomic.Int64 // when it last did, in Unix nanoseconds
	return func(ctx context.Context, userID int64) bool {
		if time.Since(time.Unix(0, hung.Load())) < sendRest {
			return false
		}
		who, err := identityOf(ctx, accounts, userID)
		if err != nil {
			return false
		}
		ctx, cancel := context.WithTimeout(ctx, wait)
		defer cancel()
		asked := time.Now()
		err = authn.Recheck(ctx, who)
		if errors.Is(err, auth.ErrUnavailable) && time.Since(asked) >= wait/2 {
			hung.Store(time.Now().UnixNano())
		}
		return errors.Is(err, addon.ErrNotSignedIn)
	}
}
