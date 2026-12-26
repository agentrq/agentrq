// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"context"
	"errors"
	"fmt"
	"net/http"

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
	scopeSiteShare       = "workspace_site:share"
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

// asPerson asks, on a door outside the REST routes, whether who may do what
// scope names to the objects. Who they are is asked afresh, as the add-on that
// signs people in may have moved them since the door opened. A no is audited
// as r's.
func asPerson(checker *authz.Checker, authn auth.Authenticator, r *http.Request, who auth.Identity, scope string, objects []authz.Object) func(ctx context.Context) error {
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
			authz.Refused(r, audit.RequestSourceAPI, now.UserID, scope, refused)
		}
		return err
	}
}

// terminalAllowed asks about a terminal a person is attaching to, as the
// session's workspace and its machine, and answers the watch an open one
// keeps; nil without an add-on that decides.
func terminalAllowed(checker *authz.Checker, authn auth.Authenticator, accounts userFinder) func(r *http.Request, userID, workspaceID, machineID int64) (machine.Watch, error) {
	if checker == nil {
		return nil
	}
	return func(r *http.Request, userID, workspaceID, machineID int64) (machine.Watch, error) {
		// A ticket names the person by id alone.
		who, err := identityOf(r.Context(), accounts, userID)
		if err != nil {
			return nil, err
		}
		ask := asPerson(checker, authn, r, who, scopeTerminal, handlerapi.SessionObjects(workspaceID, machineID))
		if err := ask(r.Context()); err != nil {
			return nil, err
		}
		return func(ctx context.Context, also <-chan struct{}) <-chan struct{} { return checker.Watch(ctx, also, ask) }, nil
	}
}

// shareAllowed asks about a website a person shares into a workspace from the
// extension; nil without an add-on that decides.
func shareAllowed(checker *authz.Checker, authn auth.Authenticator, accounts userFinder) func(ctx context.Context, r *http.Request, userID, workspaceID int64) error {
	if checker == nil {
		return nil
	}
	return func(ctx context.Context, r *http.Request, userID, workspaceID int64) error {
		who, err := identityOf(ctx, accounts, userID)
		if err != nil {
			return err
		}
		return asPerson(checker, authn, r, who, scopeSiteShare, []authz.Object{{Type: addon.ObjectWorkspace, ID: workspaceID}})(ctx)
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
