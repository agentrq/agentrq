// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"strings"

	"github.com/gofiber/fiber/v3"
	"github.com/rs/zerolog"

	"github.com/agentrq/agentrq/backend/audit"
	"github.com/agentrq/agentrq/backend/internal/service/signedin"
)

// How a person signed in, for the method field of an auth.login line.
const (
	_methodRoot = "root"
	_methodOIDC = "oidc"
)

// auditOK starts the audit line of an action a person took with the request
// c, carrying its client and, when signed in, who.
func auditOK(c fiber.Ctx, a audit.Action) *zerolog.Event {
	return withRequest(c, audit.Success(a, audit.ActorUser, audit.RequestSourceAPI))
}

// auditFailed starts the audit line of an action a person was refused, for
// reason, a fixed code; nil, writing nothing, past the client's limit of
// refusal lines (audit.ClientFailure).
func auditFailed(c fiber.Ctx, a audit.Action, reason string) *zerolog.Event {
	return auditFailedAs(c, a, audit.ActorUser, reason)
}

// auditAs is auditOK for an action someone other than a person took.
func auditAs(c fiber.Ctx, a audit.Action, actor string) *zerolog.Event {
	return withRequest(c, audit.Success(a, actor, audit.RequestSourceAPI))
}

// auditAdmin is auditOK for the admin signed in to the admin pages, by its
// role and id (setAdmin).
func auditAdmin(c fiber.Ctx, a audit.Action) *zerolog.Event {
	actor, _ := c.Locals(_localAuditActor).(string)
	return auditAs(c, a, actor)
}

// auditFailedAs is auditFailed for someone other than a person.
func auditFailedAs(c fiber.Ctx, a audit.Action, actor, reason string) *zerolog.Event {
	return withUser(c, audit.ClientFailure(c.RequestCtx().RemoteIP().String(), a, actor, audit.RequestSourceAPI, reason).
		Str("user_agent", audit.TrimUserAgent(c.Get(fiber.HeaderUserAgent))))
}

// withRequest adds the client's address, which clientip's middleware has
// already resolved (no header is read for it), its user agent, and the
// signed-in user's base62 id. IPAddr appends the address without building a
// string.
func withRequest(c fiber.Ctx, e *zerolog.Event) *zerolog.Event {
	return withUser(c, e.IPAddr("ip", c.RequestCtx().RemoteIP()).Str("user_agent", audit.TrimUserAgent(c.Get(fiber.HeaderUserAgent))))
}

// withUser adds the signed-in user's base62 id, when there is one.
func withUser(c fiber.Ctx, e *zerolog.Event) *zerolog.Event {
	if id := signedin.PersonID(c); id != "" {
		e = e.Str("user_id", id)
	}
	if id := signedin.AccountID(c); id != "" {
		e = e.Str("account_id", id)
	}
	return e
}

// signInFailed writes the audit line of a sign-in that started no session.
// provider names an OAuth2 provider, "" for the others.
func signInFailed(c fiber.Ctx, method, provider, reason string) {
	e := auditFailed(c, audit.AuthLogin, reason).Str("method", method)
	if provider != "" {
		e = e.Str("provider", provider)
	}
	e.Msg("sign-in refused")
}

// _localAuditActor is the actor a middleware names for its requests: the
// admin's role. Unset, the request is the signed-in person's.
const _localAuditActor = "audit_actor"

// auditClient is the REST request's client, for the controllers it calls
// (audit.SuccessFromContext). The auth and admin middlewares put it in
// Fiber's context, which add-on routes build theirs from, and newContext
// in core's: the person signed in, or the admin, from the
// address the trusted-proxy middleware resolved. The user agent is copied:
// Fiber's string lives in a buffer reused after the request.
func auditClient(c fiber.Ctx) audit.Client {
	actor, _ := c.Locals(_localAuditActor).(string)
	if actor == "" {
		actor = audit.ActorUser
	}
	userID := signedin.PersonID(c)
	return audit.Client{Actor: actor, RequestSource: audit.RequestSourceAPI, UserID: userID, AccountID: signedin.AccountID(c), AppID: appID(c),
		IP: c.RequestCtx().RemoteIP().String(), UserAgent: strings.Clone(audit.TrimUserAgent(c.Get(fiber.HeaderUserAgent)))}
}
