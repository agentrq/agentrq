// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Package authz asks the add-on that decides what a signed-in person may do.
// Every door a session opens asks the same Checker; a nil one, which a server
// without such an add-on has, says yes to everything.
package authz

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/mustafaturan/monoflake"
	zlog "github.com/rs/zerolog/log"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/audit"
	"github.com/agentrq/agentrq/backend/internal/service/auth"
)

type err string

func (e err) Error() string { return string(e) }

const (
	// ErrForbidden is the add-on's no. About an object it is answered as
	// NotFound does: a 403 would tell a stranger which ids exist.
	ErrForbidden err = "you are not allowed to do this"
	// ErrUnavailable is a question the add-on did not answer: no yes, and no
	// no either, so the person may try again.
	ErrUnavailable err = "cannot tell what you may do right now, try again"
)

const (
	// askWait bounds each question to the add-on.
	askWait = 10 * time.Second
	// recheckEvery is how often Watch asks, unless told.
	recheckEvery = 30 * time.Second
)

// Object is one a request names; the zero Object is none.
type Object struct {
	Type addon.ObjectType
	ID   int64
}

// SessionObjects are what a session is asked about: the workspace it works
// in, when it has one, then the machine it runs on.
func SessionObjects(workspaceID, machineID int64) []Object {
	machine := Object{Type: addon.ObjectMachine, ID: machineID}
	if workspaceID == 0 {
		return []Object{machine}
	}
	return []Object{{Type: addon.ObjectWorkspace, ID: workspaceID}, machine}
}

// Checker puts questions to an add-on's Authz.
type Checker struct {
	ask   func(ctx context.Context, r addon.AuthzRequest) (bool, error)
	every time.Duration
}

// New is a Checker over a, whose Watch asks every so often, 0 for 30 s; nil
// when a is nil, as without an add-on everything is allowed.
func New(a *addon.Authz, every time.Duration) *Checker {
	if a == nil {
		return nil
	}
	return &Checker{ask: a.Check, every: every}
}

// Ask is one question. An add-on that fails, panics or does not answer is
// ErrUnavailable.
func (c *Checker) Ask(ctx context.Context, r addon.AuthzRequest) (bool, error) {
	if c == nil {
		return true, nil
	}
	ok, err := auth.AskAddOn(ctx, askWait, func(ctx context.Context) (bool, error) { return c.ask(ctx, r) })
	if err != nil {
		return false, fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	return ok, nil
}

// Allow asks whether who may do what scope names to each of the objects, or
// once, about no object, when there are none. It answers the object refused
// with ErrForbidden. Root is never asked about, as with signing in: an add-on
// that fails could otherwise lock out the one who turns it off.
func (c *Checker) Allow(ctx context.Context, who auth.Identity, scope string, objects ...Object) (Object, error) {
	if c == nil || who.IsRoot() {
		return Object{}, nil
	}
	if len(objects) == 0 {
		objects = []Object{{}}
	}
	for _, o := range objects {
		ok, err := c.Ask(ctx, addon.AuthzRequest{
			UserID: monoflake.IDFromBase62(who.UserID).Int64(), OrganizationID: who.OrganizationID,
			Scope: scope, ObjectType: o.Type, ObjectID: o.ID,
		})
		if err != nil {
			return o, err
		}
		if !ok {
			return o, ErrForbidden
		}
	}
	return Object{}, nil
}

// Watch is for an open connection, whose also closes when it must end for
// another reason: it answers a channel that closes then too, or once ask,
// asked every so often until ctx ends, answers ErrForbidden. An add-on that
// only fails to answer closes nothing. Without an add-on it is also itself.
func (c *Checker) Watch(ctx context.Context, also <-chan struct{}, ask func(ctx context.Context) error) <-chan struct{} {
	if c == nil {
		return also
	}
	out := make(chan struct{})
	go func() {
		t := time.NewTicker(cmp.Or(c.every, recheckEvery))
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-also:
			case <-t.C:
				if !errors.Is(ask(ctx), ErrForbidden) {
					continue
				}
			}
			close(out)
			return
		}
	}()
	return out
}

// Refused writes the audit line of a request r, from source, refused for o.
func Refused(r *http.Request, source, userID, scope string, o Object) {
	e := audit.RequestFailure(r, audit.AuthAccessDecide, audit.ActorUser, source, "not_allowed").
		Str("user_id", userID).Str("scope", scope)
	if o.Type != "" {
		e = e.Str("object_type", string(o.Type)).Str("object_id", monoflake.ID(o.ID).String())
	}
	e.Msg("request refused")
}

// Answer answers a request Allow did not say yes to, on a door the REST
// middleware does not see: for a no its audit line, and NotFound about an
// object or a 403 about none; else a 503.
func Answer(w http.ResponseWriter, r *http.Request, source, userID, scope string, o Object, err error) {
	if errors.Is(err, ErrForbidden) {
		Refused(r, source, userID, scope, o)
		if o.Type != "" {
			NotFound(w)
			return
		}
		http.Error(w, ErrForbidden.Error(), http.StatusForbidden)
		return
	}
	zlog.Error().Err(err).Str("scope", scope).Msg("the add-on that decides what a person may do did not answer")
	http.Error(w, ErrUnavailable.Error(), http.StatusServiceUnavailable)
}

// NotFound answers, on the doors Answer does, for an object that is not there
// and for one the add-on refuses alike.
func NotFound(w http.ResponseWriter) {
	http.Error(w, "not found", http.StatusNotFound)
}
