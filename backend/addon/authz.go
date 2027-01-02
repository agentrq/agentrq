// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package addon

import "context"

// Authz decides what a signed-in person may do. Without an add-on that gives
// one, every answer is yes.
//
// The check only ever narrows what the server's own queries allow, which is
// why a server whose add-on does not run, its license lapsed, asks nothing. No
// change may let a yes open something the queries refuse without thinking
// about that again, and about the routes docs/ADDONS.md lists as not asked
// yet.
//
// Every route behind the sign-in is named by its scope, such as
// workspace:read; an add-on names its own routes the same way, with Fiber's
// Name.
type Authz struct {
	// Check answers whether the person may. It is asked before a request to
	// a route behind the sign-in, and about an open connection, so it should
	// be quick. false about an object is answered as one that does not exist,
	// a 404, and about none with a 403; an error is no yes, and is answered
	// with a 503.
	Check func(ctx context.Context, r AuthzRequest) (bool, error)
}

// AuthzRequest is one question put to Authz.
type AuthzRequest struct {
	// UserID is who is signed in, and OrganizationID the organization they
	// work in, as Identity has them.
	UserID         int64
	OrganizationID int64
	// AccountID is the account whose things the request is about: UserID's
	// own, unless they work on another. In a question of Host.Authorize, 0 is
	// UserID's own; a route passes Host.AccountID.
	AccountID int64
	// Scope is the route's name.
	Scope string
	// ObjectType and ObjectID are the object the route's path names; empty
	// and 0 when it names none. A task, a message and a file are asked as
	// their workspace: only what an account has at its top level is asked
	// for.
	ObjectType ObjectType
	ObjectID   int64
	// App is the app that asks for the person, which may do only what it was
	// allowed; nil for the person. Every route is asked about then, reading who is
	// signed in too.
	App *App
}
