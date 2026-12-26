// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/audit"
	"github.com/agentrq/agentrq/backend/internal/controller/machine"
	"github.com/agentrq/agentrq/backend/internal/service/auth"
	"github.com/agentrq/agentrq/backend/internal/service/authz"
	"github.com/agentrq/agentrq/backend/internal/service/config"

	handlerapi "github.com/agentrq/agentrq/backend/internal/handler/api"
)

// The scopes of the doors outside the REST routes, which are no route of
// their own to be named.
const (
	scopeAccountStream   = "stream:read"
	scopeWorkspaceStream = "workspace_stream:read"
	scopeTerminal        = "session_terminal:attach"
)

// checkOneAuthorizes refuses a config with two add-ons on that decide what a
// person may do.
func checkOneAuthorizes(c config.Service) error {
	first := ""
	for _, a := range addon.Registered() {
		if on, _ := addon.Enabled(c, a); !on || !a.Authorizes {
			continue
		}
		if first != "" {
			return fmt.Errorf("add-on %s: %s already decides what a person may do, turn one off", a.Name, first)
		}
		first = a.Name
	}
	return nil
}

// checkAddOnAuthz refuses an add-on that decides what a person may do when it
// lacks the check, or does not say so where checkOneAuthorizes reads it.
func checkAddOnAuthz(a addon.AddOn, authz *addon.Authz) error {
	switch {
	case (authz != nil) != a.Authorizes:
		return fmt.Errorf("add-on %s: Authorizes and Parts.Authz go together", a.Name)
	case authz != nil && authz.Check == nil:
		return fmt.Errorf("add-on %s: Authz needs Check", a.Name)
	}
	return nil
}

// addOnAuthz is the add-on that decides what a person may do; nil without
// one, as when it is on without its license: the server's own queries still
// hold each person to what is theirs.
func addOnAuthz(built []builtAddOn) *addon.Authz {
	for _, b := range built {
		if b.parts.Authz != nil {
			return b.parts.Authz
		}
	}
	return nil
}

// streamQuestion is what an event stream is asked about: the account's when
// workspaceID is 0, else that workspace's.
func streamQuestion(workspaceID int64) (string, []authz.Object) {
	if workspaceID == 0 {
		return scopeAccountStream, nil
	}
	return scopeWorkspaceStream, []authz.Object{{Type: addon.ObjectWorkspace, ID: workspaceID}}
}

// terminalAllowed asks about a terminal a person is attaching to, as the
// session's workspace and its machine, and answers the watch an open one
// keeps; nil without an add-on that decides.
func terminalAllowed(checker *authz.Checker, authn auth.Authenticator, accounts userFinder) func(r *http.Request, userID, workspaceID, machineID int64) (machine.Watch, error) {
	if checker == nil {
		return nil
	}
	return func(r *http.Request, userID, workspaceID, machineID int64) (machine.Watch, error) {
		// Asked afresh each time: a ticket names the person by id alone.
		ask := func(ctx context.Context) (authz.Object, error) {
			who, err := identityOf(ctx, accounts, userID)
			if err != nil {
				return authz.Object{}, err
			}
			if who, err = authn.Identify(ctx, who); err != nil {
				return authz.Object{}, fmt.Errorf("%w: %w", authz.ErrUnavailable, err)
			}
			return checker.Allow(ctx, who, scopeTerminal, handlerapi.SessionObjects(workspaceID, machineID)...)
		}
		if refused, err := ask(r.Context()); err != nil {
			if errors.Is(err, authz.ErrForbidden) {
				authz.Refused(r, audit.RequestSourceAPI, monoflake.ID(userID).String(), scopeTerminal, refused)
			}
			return nil, err
		}
		return func(ctx context.Context, also <-chan struct{}) <-chan struct{} {
			return checker.Watch(ctx, also, func(ctx context.Context) error {
				_, err := ask(ctx)
				return err
			})
		}, nil
	}
}

// hostAuthorize is Host.Authorize: what the check answers about r, for an
// add-on whose request names more objects than its path does.
func hostAuthorize(checker func() *authz.Checker, accounts func() userFinder) func(ctx context.Context, r addon.AuthzRequest) (bool, error) {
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
		return c.Ask(ctx, r)
	}
}
