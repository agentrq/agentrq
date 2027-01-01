// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Package slacklinks ends the bot token of a Slack link that is going away,
// and removes the links of workspaces that are gone.
package slacklinks

import (
	"context"
	"slices"
	"time"

	"github.com/agentrq/agentrq/backend/audit"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	mapper "github.com/agentrq/agentrq/backend/internal/mapper/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/agentrq/agentrq/backend/internal/service/security"
	slacksvc "github.com/agentrq/agentrq/backend/internal/service/slack"
	"github.com/mustafaturan/monoflake"
	zlog "github.com/rs/zerolog/log"
)

// Params wires the controller.
type Params struct {
	Repository base.Repository
	SlackSvc   slacksvc.Service
	TokenKey   string
	// TokenOtherKey only opens what TokenKey does not.
	TokenOtherKey string
}

// Controller takes a link's token away at Slack. A token is ended only where
// no link that stays may use its bot, and what fails is logged: it never
// holds back the deletion that follows.
type Controller interface {
	// End ends the tokens of the stored links going answers true for. Call
	// it before they are deleted.
	End(ctx context.Context, going func(entity.SlackLink) bool)
	// EndReplaced ends the token of a link that is no longer stored, or that
	// no workspace holds.
	EndReplaced(ctx context.Context, old entity.SlackLink)
	// Sweep removes the links of workspaces that are gone, which releases
	// before v0.31.0 left behind. It is safe on several servers at once; one
	// cut short, or that cannot read the links that stay, goes on at the next
	// start.
	Sweep(ctx context.Context)
}

// revokeTimeout bounds each call to Slack.
var revokeTimeout = 5 * time.Second

// sweepBatch is how many links Sweep reads at a time.
var sweepBatch = 100

// revokeTries is how often Sweep asks Slack to end a token while Slack limits
// the rate of calls, waiting what it asks, at most maxRetryWait.
const revokeTries = 3

var maxRetryWait = time.Minute

type controller struct {
	repo  base.Repository
	slack slacksvc.Service
	keys  security.Keys
}

// New returns the controller.
func New(p Params) Controller {
	return &controller{repo: p.Repository, slack: p.SlackSvc, keys: security.Keys{Current: p.TokenKey, Other: p.TokenOtherKey}}
}

func (c *controller) End(ctx context.Context, going func(entity.SlackLink) bool) {
	links, ok := c.stored(ctx)
	if !ok {
		return
	}
	var gone, stay []entity.SlackLink
	for _, l := range links {
		if going(l) {
			gone = append(gone, l)
		} else {
			stay = append(stay, l)
		}
	}
	for _, l := range gone {
		c.end(ctx, l, stay)
	}
}

func (c *controller) EndReplaced(ctx context.Context, old entity.SlackLink) {
	if stay, ok := c.stored(ctx); ok {
		c.end(ctx, old, stay)
	}
}

// stored are the links of the workspaces there are.
func (c *controller) stored(ctx context.Context) ([]entity.SlackLink, bool) {
	rows, err := c.repo.ListSlackWorkspaceLinks(ctx)
	if err != nil {
		zlog.Warn().Err(err).Msg("[slack] could not read the links: no token is ended at Slack")
		return nil, false
	}
	links := make([]entity.SlackLink, len(rows))
	for i, row := range rows {
		links[i] = mapper.FromSlackChannelLinkModelToSlackLinkEntity(row)
	}
	return links, true
}

// end ends l's token at Slack, unless a link that stays may use its bot. It
// logs what Slack answers when the token may still work, and returns it.
func (c *controller) end(ctx context.Context, l entity.SlackLink, stay []entity.SlackLink) error {
	if l.Token == "" || !c.slack.IsEnabled() {
		return nil
	}
	if slices.ContainsFunc(stay, func(other entity.SlackLink) bool { return mayShareBot(l, other) }) {
		return nil
	}
	token, err := c.keys.Decrypt(l.Token, l.TokenNonce)
	if err != nil {
		zlog.Warn().Err(err).Int64("workspaceID", l.WorkspaceID).Msg("[slack] could not read a link's token to end it")
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, revokeTimeout)
	defer cancel()
	if err := c.slack.RevokeToken(ctx, token); err != nil && !slacksvc.IsTokenDead(err) {
		zlog.Warn().Err(err).Int64("workspaceID", l.WorkspaceID).Msg("[slack] could not end a link's token at Slack")
		return err
	}
	return nil
}

// endOrphan ends the token of a link no workspace holds, waiting while Slack
// limits the rate of calls. It answers false when the link is to be kept for
// the next start: the server is stopping, or the links that stay cannot be
// read.
func (c *controller) endOrphan(ctx context.Context, l entity.SlackLink) bool {
	for try := 1; ctx.Err() == nil; try++ {
		// Read each time: a team may connect again while the sweep runs.
		stay, ok := c.stored(ctx)
		if !ok {
			return false
		}
		wait, limited := slacksvc.RetryAfter(c.end(ctx, l, stay))
		if !limited || try == revokeTries {
			return ctx.Err() == nil
		}
		select {
		case <-ctx.Done():
		case <-time.After(min(wait, maxRetryWait)):
		}
	}
	return false
}

// mayShareBot reports whether ending a's token could reach b. Slack has one
// bot for an app in a team, an organisation-wide install's serves every team
// of the organisation, and what is not known counts as shared.
func mayShareBot(a, b entity.SlackLink) bool {
	return a.TeamID == "" || b.TeamID == "" || a.TeamID == b.TeamID || spans(a, b) || spans(b, a)
}

// spans reports whether org is an organisation-wide install, which has its
// organisation's id for a team, that team may be of.
func spans(org, team entity.SlackLink) bool {
	return org.EnterpriseID != nil && *org.EnterpriseID == org.TeamID &&
		(team.EnterpriseID == nil || *team.EnterpriseID == org.TeamID)
}

func (c *controller) Sweep(ctx context.Context) {
	removed := 0
	defer func() {
		if removed > 0 {
			zlog.Info().Int("removed", removed).Msg("[slack] removed the links of workspaces that are gone")
		}
	}()
	for after := int64(0); ctx.Err() == nil; {
		orphans, err := c.repo.ListSlackWorkspaceLinksWithoutWorkspace(ctx, after, sweepBatch)
		if err != nil {
			zlog.Warn().Err(err).Msg("[slack] could not look for links of workspaces that are gone")
			return
		}
		if len(orphans) == 0 {
			return
		}
		for _, row := range orphans {
			l := mapper.FromSlackWorkspaceLinkModelToSlackLinkEntity(row)
			after = l.WorkspaceID
			if !c.endOrphan(ctx, l) {
				return
			}
			gone, err := c.repo.DeleteSlackWorkspaceLinkWithoutWorkspace(ctx, l.WorkspaceID)
			if err != nil {
				zlog.Warn().Err(err).Int64("workspaceID", l.WorkspaceID).Msg("[slack] could not remove the link of a workspace that is gone")
				continue
			}
			// Not when another server removed it first.
			if gone {
				removed++
				audit.SuccessFromContext(ctx, audit.WorkspaceSlackSweep).Str("workspace_id", monoflake.ID(l.WorkspaceID).String()).Msg("slack link of a workspace that is gone removed")
			}
		}
	}
}
