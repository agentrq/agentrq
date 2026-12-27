// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package internalapi

import (
	"context"
	"errors"
	"time"

	mapper "github.com/agentrq/agentrq/backend/internal/mapper/api"
	svclog "github.com/agentrq/agentrq/backend/internal/service/log"
	"github.com/gofiber/fiber/v3"
	zlog "github.com/rs/zerolog/log"
)

// SlackAccountPath is where the cluster proxy asks which account a request
// Slack signed acts for, so it can send the request to that account's
// owner.
const SlackAccountPath = Prefix + "/slack/account"

// ErrorSlackInvalid refuses a body that is not a Slack request this instance
// can read.
const ErrorSlackInvalid = "cluster_slack_invalid"

// SlackAccountDeadline bounds the lookup: the cluster proxy waits a little
// longer, then asks another instance, all within Slack's own 3 s.
const SlackAccountDeadline = 500 * time.Millisecond

// Results of a lookup, as Observe is told: an account, or none; refused,
// Slack's signature failing or the body unreadable; or failed, the lookup
// not done in time or its database read failing.
const (
	SlackAccountFound    = "account"
	SlackAccountNone     = "none"
	SlackAccountUnsigned = "unsigned"
	SlackAccountInvalid  = "invalid"
	SlackAccountError    = "error"
)

// SlackLookup verifies a Slack request and finds its account:
// handlerslack.Lookup.
type SlackLookup interface {
	Verify(timestamp, signature string, body []byte) error
	// Account is 0 for a request that acts for none, and returns
	// SlackParams.Unreadable for one it cannot read.
	Account(ctx context.Context, path, contentType string, body []byte) (int64, error)
}

// SlackParams wires the Slack account lookup.
type SlackParams struct {
	// Routes is the group New returned, behind the signature check.
	Routes fiber.Router
	Lookup SlackLookup
	// Unreadable is the error Lookup.Account returns for a request it
	// cannot read.
	Unreadable error
	// Observe, if set, is told each lookup's path and result.
	Observe func(path, result string)
}

// Slack serves SlackAccountPath. Slack's signature over the raw body is
// verified first: an unsigned request is a bare 401.
func Slack(p SlackParams) {
	observe := p.Observe
	if observe == nil {
		observe = func(string, string) {}
	}
	p.Routes.Post(SlackAccountPath[len(Prefix):], func(c fiber.Ctx) error {
		rq := mapper.FromHTTPRequestToClusterSlackAccountRequestEntity(c)
		if rq == nil {
			observe("", SlackAccountInvalid)
			return refuseSlack(c)
		}
		if p.Lookup.Verify(rq.Timestamp, rq.Signature, rq.Body) != nil {
			observe(rq.Path, SlackAccountUnsigned)
			c.Status(fiber.StatusUnauthorized)
			return nil
		}
		ctx, cancel := context.WithTimeout(c.Context(), SlackAccountDeadline)
		defer cancel()
		account, err := p.Lookup.Account(ctx, rq.Path, rq.ContentType, rq.Body)
		switch {
		case errors.Is(err, p.Unreadable):
			observe(rq.Path, SlackAccountInvalid)
			return refuseSlack(c)
		case err != nil:
			// Never "no account": the proxy would send it anywhere.
			observe(rq.Path, SlackAccountError)
			zlog.Warn().Err(err).Str("path", svclog.Path(rq.Path)).Msg("[cluster/slack] find a request's account")
			c.Status(fiber.StatusServiceUnavailable)
			return nil
		case account == 0:
			observe(rq.Path, SlackAccountNone)
		default:
			observe(rq.Path, SlackAccountFound)
		}
		c.Set(fiber.HeaderContentType, fiber.MIMEApplicationJSON)
		return c.Send(mapper.FromClusterSlackAccountToHTTPResponse(account))
	})
}

func refuseSlack(c fiber.Ctx) error {
	c.Set(fiber.HeaderContentType, fiber.MIMEApplicationJSON)
	return c.Status(fiber.StatusBadRequest).Send(mapper.FromClusterErrorToHTTPResponse(ErrorSlackInvalid))
}
