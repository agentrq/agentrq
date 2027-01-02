// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package audit

import (
	"context"
	"net/http"

	"github.com/rs/zerolog"
)

// Client is who a request is from, as its entry point knows it: the REST
// API, a workspace's MCP server, CoreMCP, a hook URL. The entry point puts it
// in the request's context once, so a controller several calls down, reached
// from any of them, writes a whole audit line from ctx alone.
type Client struct {
	// Actor is ActorUser, ActorAgent and the rest.
	Actor string
	// RequestSource is RequestSourceAPI and the rest.
	RequestSource string
	// UserID is the person signed in, base62; "" when there is none.
	UserID string
	// AccountID is the account whose things they work on, base62, written as
	// account_id; "" when there is none, as for an admin.
	AccountID string
	// AppID is the app that asks for the person, base62, written as app_id;
	// "" for the person.
	AppID string
	// IP is the client's address, as the trusted-proxy middleware resolved
	// it; UserAgent the one it gave.
	IP        string
	UserAgent string
}

type clientKey struct{}

// ContextWithClient is ctx carrying c, for SuccessFromContext and
// FailureFromContext.
func ContextWithClient(ctx context.Context, c Client) context.Context {
	return context.WithValue(ctx, clientKey{}, c)
}

// ClientFromRequest is the client of the net/http request r, done by actor,
// come in from source, for the signed-in userID (base62, or "").
func ClientFromRequest(r *http.Request, actor, source, userID string) Client {
	return Client{Actor: actor, RequestSource: source, UserID: userID, IP: remoteIP(r), UserAgent: TrimUserAgent(r.UserAgent())}
}

// ClientFromContext is the client ctx carries, and whether it carries one.
func ClientFromContext(ctx context.Context) (Client, bool) {
	c, ok := ctx.Value(clientKey{}).(Client)
	return c, ok
}

// SystemClient is the server acting on its own: a job, a sweep, a worker.
var SystemClient = Client{Actor: ActorSystem, RequestSource: RequestSourceInternal}

// SuccessFromContext is Success for an action taken under ctx: done by its
// client, with the client's user_id, ip and user_agent. A ctx with no client
// is the server's own work (SystemClient). Like Success, it allocates nothing.
func SuccessFromContext(ctx context.Context, a Action) *zerolog.Event {
	c := clientOf(ctx)
	return withClient(Success(a, c.Actor, c.RequestSource), c)
}

// FailureFromContext is Failure for an action refused under ctx; for a
// client with an address, nil past its limit of refusal lines
// (ClientFailure).
func FailureFromContext(ctx context.Context, a Action, reason string) *zerolog.Event {
	c := clientOf(ctx)
	if c.IP == "" {
		return withClient(Failure(a, c.Actor, c.RequestSource, reason), c)
	}
	e := ClientFailure(c.IP, a, c.Actor, c.RequestSource, reason)
	c.IP = ""
	return withClient(e, c)
}

// EndedFromContext is FailureFromContext for how something ended whose start has
// a line: it is no refusal, so a client's limit of those never hides it.
func EndedFromContext(ctx context.Context, a Action, reason string) *zerolog.Event {
	c := clientOf(ctx)
	return withClient(Failure(a, c.Actor, c.RequestSource, reason), c)
}

func clientOf(ctx context.Context) Client {
	if c, ok := ClientFromContext(ctx); ok {
		return c
	}
	return SystemClient
}

// withClient adds who and from where; a field the client lacks is left out.
func withClient(e *zerolog.Event, c Client) *zerolog.Event {
	if c.UserID != "" {
		e = e.Str("user_id", c.UserID)
	}
	if c.AccountID != "" {
		e = e.Str("account_id", c.AccountID)
	}
	if c.AppID != "" {
		e = e.Str("app_id", c.AppID)
	}
	if c.IP != "" {
		e = e.Str("ip", c.IP)
	}
	if c.UserAgent != "" {
		e = e.Str("user_agent", c.UserAgent)
	}
	return e
}
