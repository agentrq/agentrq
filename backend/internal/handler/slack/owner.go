// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package slack

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	slackctrl "github.com/agentrq/agentrq/backend/internal/controller/slack"
	svclog "github.com/agentrq/agentrq/backend/internal/service/log"
	slacksvc "github.com/agentrq/agentrq/backend/internal/service/slack"
	zlog "github.com/rs/zerolog/log"
)

// AccountFinder finds the account a Slack call acts for, as the Slack
// controller does: slackctrl.Accounts.
type AccountFinder interface {
	Event(ctx context.Context, payload slackctrl.SlackEventPayload) (int64, error)
	Command(ctx context.Context, cmd slackctrl.SlackCommand) (int64, error)
	Action(ctx context.Context, actionID string) (int64, error)
}

// ErrUnreadable is a request Account cannot read: an unknown path, a body
// its handler would refuse, or buttons of more than one account.
const ErrUnreadable err = "slack: unreadable request"

// Account finds the account a request Slack signed to path acts for,
// reading contentType and body as path's handler does: 0 when it acts for
// none, as a url_verification, an unknown command, team or channel, or
// anything its handler answers without touching an account. Any other
// error is a lookup that failed.
func Account(ctx context.Context, find AccountFinder, path, contentType string, body []byte) (int64, error) {
	r := &http.Request{Method: http.MethodPost, Header: http.Header{}}
	r.Header.Set("Content-Type", contentType)
	return accountOf(ctx, find, path, r, body)
}

// accountOf is Account of r, a request to path whose body was read: r's form
// is read as its handler reads it, the query included.
func accountOf(ctx context.Context, find AccountFinder, path string, r *http.Request, body []byte) (int64, error) {
	switch path {
	case PathEvents:
		var payload slackctrl.SlackEventPayload
		if json.Unmarshal(body, &payload) != nil {
			return 0, ErrUnreadable
		}
		if payload.Type == "url_verification" {
			return 0, nil
		}
		return find.Event(ctx, payload)
	case PathCommands:
		cmd, err := readCommand(r, body)
		if err != nil {
			return 0, ErrUnreadable
		}
		if cmd.command != "/t" {
			return 0, nil
		}
		return find.Command(ctx, cmd.SlackCommand)
	case PathInteractions:
		in, err := readInteraction(r, body)
		if err != nil {
			return 0, ErrUnreadable
		}
		if in.Type != "block_actions" {
			return 0, nil
		}
		var account int64
		for _, act := range in.Actions {
			if !strings.HasPrefix(act.ActionID, approvalPrefix) && !strings.HasPrefix(act.ActionID, permissionPrefix) {
				continue // the card's link, or a button nothing runs
			}
			found, err := find.Action(ctx, act.ActionID)
			switch {
			case err != nil:
				return 0, err
			case found == 0 || found == account:
			case account != 0:
				// One message's buttons are one workspace's: two accounts
				// can have no single owner to run them.
				return 0, ErrUnreadable
			default:
				account = found
			}
		}
		return account, nil
	}
	return 0, ErrUnreadable
}

// Results of a request on the owner's public Slack routes, as Observe is
// told: handled for its stamped account, or for none; refused, the stamp
// naming another account or none where one is needed; and the requests
// served as they are: unsigned, invalid, or whose account could not be
// read.
const (
	OwnerHandled   = "handled"
	OwnerNone      = "none"
	OwnerMismatch  = "mismatch"
	OwnerUnstamped = "unstamped"
	OwnerUnsigned  = "unsigned"
	OwnerInvalid   = "invalid"
	OwnerError     = "error"
)

// AccountDeadline bounds the owner's own lookup of a request's account, as
// the cluster proxy's lookup is bounded, so a slow read cannot spend Slack's
// 3 s before the handler starts; past it the request is refused as failed.
const AccountDeadline = 500 * time.Millisecond

// OwnerParams wires Owner.
type OwnerParams struct {
	SlackSvc slacksvc.Service
	Accounts AccountFinder
	// Stamped is the account the cluster proxy stamped on the request, from
	// a trusted peer: clusteraccount.Stamped.
	Stamped func(r *http.Request) (int64, bool)
	// Observe, if set, is told each request's result.
	Observe func(path, result string)
}

// Owner is cluster mode's Params.Wrap. The cluster proxy sends a Slack
// request to the owner of its account, stamped with it, so each runs on
// one instance only. Owner runs a request signed by Slack only when the
// account it acts for is the stamped one, or it acts for none; anything
// else is refused with 503, before the handler sees it: Slack retries an
// event, while a slash command or a button press shows Slack's error and
// is not retried.
func Owner(p OwnerParams) func(path string, next http.Handler) http.Handler {
	observe := p.Observe
	if observe == nil {
		observe = func(string, string) {}
	}
	return func(path string, next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodPost {
				next.ServeHTTP(w, r)
				return
			}
			body, err := io.ReadAll(r.Body)
			if err != nil {
				http.Error(w, "failed to read body", http.StatusBadRequest)
				return
			}
			r.Body = io.NopCloser(bytes.NewReader(body))
			if p.SlackSvc.VerifyRequest(r, body) != nil {
				// The handler refuses it, as it always has.
				observe(path, OwnerUnsigned)
				next.ServeHTTP(w, r)
				return
			}
			// A copy: the handler parses its form itself.
			ctx, cancel := context.WithTimeout(r.Context(), AccountDeadline)
			account, err := accountOf(ctx, p.Accounts, path, r.Clone(ctx), body)
			cancel()
			r.Body = io.NopCloser(bytes.NewReader(body))
			stamped, ok := p.Stamped(r)
			switch {
			case errors.Is(err, ErrUnreadable):
				observe(path, OwnerInvalid)
				http.Error(w, "invalid payload", http.StatusBadRequest)
			case err != nil:
				observe(path, OwnerError)
				zlog.Warn().Err(err).Str("path", svclog.Path(path)).Msg("[cluster/slack] find the request's account")
				w.WriteHeader(http.StatusServiceUnavailable)
			case account == 0:
				observe(path, OwnerNone)
				next.ServeHTTP(w, r)
			case !ok:
				observe(path, OwnerUnstamped)
				w.WriteHeader(http.StatusServiceUnavailable)
			case stamped != account:
				observe(path, OwnerMismatch)
				zlog.Warn().Int64("account", account).Int64("stamped", stamped).Str("path", svclog.Path(path)).Msg("[cluster/slack] refused a request stamped for another account")
				w.WriteHeader(http.StatusServiceUnavailable)
			default:
				observe(path, OwnerHandled)
				next.ServeHTTP(w, r)
			}
		})
	}
}

// Lookup answers the cluster proxy's question of which account a Slack
// request acts for, before it routes the request itself.
type Lookup struct {
	SlackSvc slacksvc.Service
	Accounts AccountFinder
}

// Verify checks Slack's signature of body, as the public routes do.
func (l Lookup) Verify(timestamp, signature string, body []byte) error {
	r := &http.Request{Header: http.Header{}}
	r.Header.Set("X-Slack-Request-Timestamp", timestamp)
	r.Header.Set("X-Slack-Signature", signature)
	return l.SlackSvc.VerifyRequest(r, body)
}

// Account is Account, with l's finder.
func (l Lookup) Account(ctx context.Context, path, contentType string, body []byte) (int64, error) {
	return Account(ctx, l.Accounts, path, contentType, body)
}
