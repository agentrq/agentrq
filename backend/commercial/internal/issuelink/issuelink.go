// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: LicenseRef-AgentRQ-Commercial

// Package issuelink copies the links a task working on a team's issue holds
// onto the issue: from each message as it is saved (a reply, a card updated
// in place) and from the task's body when it starts on the issue. The rules
// (docs/agents/projects.md):
//
//   - It runs after the message's commit, with the task row the caller
//     already read: a task on no issue returns before any statement.
//   - It is best effort: a failure is logged, never returned, so it never
//     fails the message.
//   - Links are read as the task's Links panel reads them (msglinks, then
//     linkclass), at most msglinks.MaxURLs a message.
package issuelink

import (
	"context"
	"encoding/json"
	"net/url"
	"time"
	"unicode/utf8"

	"github.com/mustafaturan/monoflake"
	zlog "github.com/rs/zerolog/log"

	"github.com/agentrq/agentrq/backend/commercial/internal/projectmapper"
	"github.com/agentrq/agentrq/backend/commercial/internal/projectmodel"
	"github.com/agentrq/agentrq/backend/commercial/internal/projectrepo"
	"github.com/agentrq/agentrq/backend/internal/data/attribution"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/service/idgen"
	"github.com/agentrq/agentrq/backend/internal/service/linkclass"
	"github.com/agentrq/agentrq/backend/internal/service/msglinks"
	"github.com/agentrq/agentrq/backend/internal/service/pubsub"
)

// maxTitle is the longest title a link is stored with, in characters.
const maxTitle = 255

// Repository writes the links.
type Repository interface {
	CopyIssueLinks(ctx context.Context, c projectrepo.IssueLinkCopy) (int64, int, error)
}

// Publisher carries the event that tells the issue's team.
type Publisher interface {
	Publish(ctx context.Context, req pubsub.PublishRequest) (*pubsub.PublishResponse, error)
}

// Params are a copier's dependencies.
type Params struct {
	Repository Repository
	PubSub     Publisher
	IDGen      idgen.Service
	// Origin is this server's, against which its own task, Pano and issue
	// links are told apart.
	Origin string
	// MaxLinksPerIssue is the admin's cap; 0 is none.
	MaxLinksPerIssue int
	// Now is the clock; nil is time.Now in UTC.
	Now func() time.Time
}

// Copier copies a task's links onto its issue. A nil Copier copies nothing.
type Copier struct {
	repo   Repository
	pubsub Publisher
	ids    idgen.Service
	origin string
	// base is origin parsed, against which a relative link is resolved;
	// nil when there is none.
	base *url.URL
	max  int64
	now  func() time.Time
}

// New returns a copier.
func New(p Params) *Copier {
	c := &Copier{repo: p.Repository, pubsub: p.PubSub, ids: p.IDGen, origin: p.Origin, max: int64(p.MaxLinksPerIssue), now: p.Now}
	if c.now == nil {
		c.now = func() time.Time { return time.Now().UTC() }
	}
	if u, err := url.Parse(p.Origin); err == nil && u.Host != "" {
		c.base = u
	}
	return c
}

// FromMessage copies the links in message m, just saved on task t, onto
// t's issue: in its text and in its card's Text components. Its writer is
// m's, or the workspace and agent the context names, as the message was
// put down to them.
func (c *Copier) FromMessage(ctx context.Context, t model.Task, m model.Message) {
	if c == nil || t.IssueID == 0 {
		return
	}
	ws, agent := m.ByWorkspaceID, m.AgentID
	if ws == 0 {
		ws = attribution.Workspace(ctx)
	}
	if m.Sender == "agent" && agent == 0 {
		agent = attribution.AgentOf(ctx).ID
	}
	c.copy(ctx, t, ws, agent, append([]string{m.Text}, CardTexts(m.Metadata)...))
}

// FromBody copies the links in the body of task t, just created to work on
// its issue.
func (c *Copier) FromBody(ctx context.Context, t model.Task) {
	if c == nil || t.IssueID == 0 {
		return
	}
	c.copy(ctx, t, t.CreatedByWorkspaceID, 0, []string{t.Body})
}

func (c *Copier) copy(ctx context.Context, t model.Task, ws, agent int64, texts []string) {
	links := c.links(t, ws, agent, texts)
	if len(links) == 0 {
		return
	}
	teamID, added, err := c.repo.CopyIssueLinks(ctx, projectrepo.IssueLinkCopy{IssueID: t.IssueID, Links: links, Max: c.max, At: c.now()})
	if err != nil {
		zlog.Warn().Err(err).Int64("task", t.ID).Int64("issue", t.IssueID).Msg("[issues] failed to copy a task's links onto its issue")
		return
	}
	if added == 0 || c.pubsub == nil {
		return
	}
	actor, origin := entity.ActorHuman, entity.GetOrigin(ctx)
	if agent != 0 || origin == entity.OriginMCP {
		actor = entity.ActorAgent
	}
	if origin == entity.OriginInvalid {
		origin = entity.OriginAPI
	}
	_, _ = c.pubsub.Publish(ctx, pubsub.PublishRequest{PubSubID: entity.PubSubTopicCRUD, Event: entity.CRUDEvent{
		Action: entity.ActionIssueLinkCopy, UserID: t.UserID, WorkspaceID: t.WorkspaceID, TeamID: teamID,
		ResourceType: entity.ResourceTeamIssue, ResourceID: t.IssueID, Actor: actor, Origin: origin,
	}})
}

// links are the links in texts as the issue stores them, each once, in the
// order they first appear, at most msglinks.MaxURLs; a link to the task
// itself is left out, as its Links panel leaves it out.
func (c *Copier) links(t model.Task, ws, agent int64, texts []string) []projectmodel.IssueLink {
	var out []projectmodel.IssueLink
	seen := map[int64]bool{}
	for _, text := range texts {
		for _, u := range msglinks.Resolved(text, c.base) {
			if len(out) == msglinks.MaxURLs {
				return out
			}
			l, ok := c.link(t, u)
			if !ok || seen[l.KeyHash] {
				continue
			}
			seen[l.KeyHash] = true
			l.ID, l.FromTaskID, l.AddedByUserID, l.ByWorkspaceID, l.AgentID = c.ids.NextID(), t.ID, t.UserID, ws, agent
			out = append(out, l)
		}
	}
	return out
}

// link is URL u as an issue stores it: a Pano doc by its id, anything else
// by its URL and the key the Links panel gives it.
func (c *Copier) link(t model.Task, u string) (projectmodel.IssueLink, bool) {
	found, ok := linkclass.Classify(u, "", c.origin)
	if !ok || !linkclass.Valid(u) {
		return projectmodel.IssueLink{}, false
	}
	l := projectmodel.IssueLink{Kind: projectmapper.FromLinkClassKindToLinkKindModel(found.Kind), Provider: projectmapper.FromLinkClassProviderToLinkProviderModel(found.Provider),
		URL: u, KeyHash: linkclass.KeyHash(found.Key), Title: cut(found.Label)}
	switch found.Kind {
	case linkclass.KindPano:
		id := monoflake.IDFromBase62(found.ID).Int64()
		if id <= 0 {
			return projectmodel.IssueLink{}, false
		}
		l.URL, l.TargetID, l.KeyHash = "", id, linkclass.KeyHash(monoflake.ID(id).String())
	case linkclass.KindTask:
		id := monoflake.IDFromBase62(found.ID).Int64()
		if id == t.ID {
			return projectmodel.IssueLink{}, false
		}
		if id > 0 {
			l.TargetID = id
		}
	}
	return l, true
}

// cut is s at most maxTitle characters.
func cut(s string) string {
	if utf8.RuneCountInString(s) <= maxTitle {
		return s
	}
	return string([]rune(s)[:maxTitle])
}

// card is the part of a message's metadata that holds its card: A2UI
// messages, each creating a surface or updating its components.
type card struct {
	Messages []struct {
		CreateSurface    *components `json:"createSurface"`
		UpdateComponents *components `json:"updateComponents"`
	} `json:"messages"`
}

type components struct {
	Components []struct {
		Component string          `json:"component"`
		Text      json.RawMessage `json:"text"`
	} `json:"components"`
}

// CardTexts is the literal markdown of the Text components of the card in a
// message's metadata, as the Links panel reads them; a bound value is left
// out.
func CardTexts(metadata []byte) []string {
	if len(metadata) == 0 {
		return nil
	}
	var c card
	if json.Unmarshal(metadata, &c) != nil {
		return nil
	}
	var out []string
	for _, m := range c.Messages {
		part := m.CreateSurface
		if part == nil || part.Components == nil {
			part = m.UpdateComponents
		}
		if part == nil {
			continue
		}
		for _, comp := range part.Components {
			var text string
			if comp.Component == "Text" && json.Unmarshal(comp.Text, &text) == nil {
				out = append(out, text)
			}
		}
	}
	return out
}
