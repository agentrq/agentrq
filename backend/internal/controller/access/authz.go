// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package access

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/audit"
	"github.com/agentrq/agentrq/backend/internal/controller/machine"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/service/auth"
	"github.com/agentrq/agentrq/backend/internal/service/authz"
)

// The scopes of the doors outside the REST routes, which are no route of
// their own to be named.
const (
	scopeAccountStream   = "stream:read"
	scopeWorkspaceStream = "workspace_stream:read"
	scopeTerminal        = "session_terminal:attach"
	scopeSiteShare       = "workspace_site:share"
)

// StreamQuestion is what an event stream is asked about: the account's when
// workspaceID is 0, else that workspace's.
func StreamQuestion(workspaceID int64) (string, []authz.Object) {
	if workspaceID == 0 {
		return scopeAccountStream, nil
	}
	return scopeWorkspaceStream, []authz.Object{{Type: addon.ObjectWorkspace, ID: workspaceID}}
}

// AsPerson asks, on a door outside the REST routes, whether who may do what
// scope names to the objects. Who they are is asked afresh, as the add-on that
// signs people in may have moved them since the door opened. A no is audited
// as r's.
func AsPerson(checker *authz.Checker, authn auth.Authenticator, r *http.Request, who auth.Identity, scope string, objects []authz.Object) func(ctx context.Context) error {
	return func(ctx context.Context) error {
		now, err := authn.Identify(ctx, who)
		if errors.Is(err, auth.ErrUnavailable) {
			return fmt.Errorf("%w: %w", authz.ErrUnavailable, err)
		}
		if err != nil {
			return err
		}
		refused, err := checker.Allow(ctx, now, scope, objects...)
		if errors.Is(err, authz.ErrForbidden) {
			authz.Refused(r, audit.RequestSourceAPI, now.PersonID, now.AccountID(), scope, refused)
		}
		return err
	}
}

// TerminalStillAllowed asks what opening a terminal is asked, of a person
// named by id, for what is read of one with no socket; nil without an add-on
// that decides. authz.ErrUnavailable when it cannot be answered.
func TerminalStillAllowed(checker *authz.Checker, authn auth.Authenticator, accounts Accounts) func(ctx context.Context, userID, accountID, workspaceID, machineID int64) error {
	if checker == nil {
		return nil
	}
	return func(ctx context.Context, userID, accountID, workspaceID, machineID int64) error {
		who, err := identityOf(ctx, accounts, userID)
		if accountID != userID {
			who.Account = monoflake.ID(accountID).String()
		}
		if errors.Is(err, entity.ErrNotFound) {
			return err
		}
		if err != nil {
			return fmt.Errorf("%w: %w", authz.ErrUnavailable, err)
		}
		now, err := authn.Identify(ctx, who)
		if errors.Is(err, auth.ErrUnavailable) {
			return fmt.Errorf("%w: %w", authz.ErrUnavailable, err)
		}
		if err != nil {
			return err
		}
		_, err = checker.Allow(ctx, now, scopeTerminal, authz.SessionObjects(workspaceID, machineID)...)
		return err
	}
}

// TerminalAllowed asks about a terminal a person is attaching to, as the
// session's workspace and its machine, and answers the watch an open one
// keeps; nil without an add-on that decides.
func TerminalAllowed(checker *authz.Checker, authn auth.Authenticator) func(r *http.Request, who auth.Identity, workspaceID, machineID int64) (machine.Watch, error) {
	if checker == nil {
		return nil
	}
	return func(r *http.Request, who auth.Identity, workspaceID, machineID int64) (machine.Watch, error) {
		ask := AsPerson(checker, authn, r, who, scopeTerminal, authz.SessionObjects(workspaceID, machineID))
		if err := ask(r.Context()); err != nil {
			return nil, err
		}
		return func(ctx context.Context, also <-chan struct{}) <-chan struct{} { return checker.Watch(ctx, also, ask) }, nil
	}
}

// ShareAllowed asks about a website a person shares into a workspace from the
// extension; nil without an add-on that decides.
func ShareAllowed(checker *authz.Checker, authn auth.Authenticator, accounts Accounts) func(ctx context.Context, r *http.Request, personID, workspaceID int64) error {
	if checker == nil {
		return nil
	}
	return func(ctx context.Context, r *http.Request, personID, workspaceID int64) error {
		who, err := identityOf(ctx, accounts, personID)
		if err != nil {
			return err
		}
		return AsPerson(checker, authn, r, who, scopeSiteShare, []authz.Object{{Type: addon.ObjectWorkspace, ID: workspaceID}})(ctx)
	}
}

// HostAuthorize is Host.Authorize: what the check answers about r, for an
// add-on whose request names more objects than its path does.
func HostAuthorize(checker func() *authz.Checker, accounts func() Accounts) func(ctx context.Context, r addon.AuthzRequest) (bool, error) {
	return func(ctx context.Context, r addon.AuthzRequest) (bool, error) {
		c := checker()
		if c == nil {
			return true, nil
		}
		// Root is never asked about, as in the server's own check.
		who, err := identityOf(ctx, accounts(), r.UserID)
		if err != nil {
			return false, err
		}
		if who.IsRoot() {
			return true, nil
		}
		// One that names no account is about the user's own.
		r.AccountID = cmp.Or(r.AccountID, r.UserID)
		return c.Ask(ctx, r)
	}
}
