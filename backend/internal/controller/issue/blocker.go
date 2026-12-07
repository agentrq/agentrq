// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package issue

import (
	"context"
	"errors"
	"slices"
	"strings"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	mapper "github.com/agentrq/agentrq/backend/internal/mapper/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
)

// An issue can wait on ("is blocked by") other issues of its team, and the
// edges never close a loop: the repository refuses one that would, naming
// the chain already there. A blocker is open while it is not completed or
// rejected; the waiting issue's own status never changes by itself.

// blockerEntities are edge rows as their members see them, open ones
// first, each group by number.
func blockerEntities(key string, rows []base.IssueBlockerRow) []entity.IssueBlocker {
	out := make([]entity.IssueBlocker, len(rows))
	for i, r := range rows {
		out[i] = entity.IssueBlocker{ID: r.ID, Identifier: mapper.IssueIdentifier(key, r.Number), Title: r.Title,
			Status: mapper.FromIssueStatusModelToEntity(r.Status), ProjectID: r.ProjectID}
	}
	// The rows come by number: a stable sort keeps that within each group.
	slices.SortStableFunc(out, func(a, b entity.IssueBlocker) int {
		switch {
		case a.Open() == b.Open():
			return 0
		case a.Open():
			return -1
		}
		return 1
	})
	return out
}

// blockers are what the issue waits on and the issues waiting on it.
func (c *controller) blockers(ctx context.Context, r base.IssueRow) ([]entity.IssueBlocker, []entity.IssueBlocker, error) {
	by, blocks, err := c.repo.ListIssueBlockers(ctx, r.ID)
	if err != nil {
		return nil, nil, err
	}
	return blockerEntities(r.TeamKey, by), blockerEntities(r.TeamKey, blocks), nil
}

// blockerOf is the id of the blocker a request names, an issue of the
// waiting issue r's team: by its id, or by its identifier, which must carry
// the team's key.
func (c *controller) blockerOf(ctx context.Context, userID int64, r base.IssueRow, ref entity.IssueRef) (int64, error) {
	if ref.IssueID != 0 {
		return ref.IssueID, nil
	}
	name := strings.ToUpper(ref.Key) + "-" + itoa(ref.Number)
	if !strings.EqualFold(ref.Key, r.TeamKey) {
		return 0, invalid(name + " is not an issue of this team: an issue waits only on issues of its own team")
	}
	b, err := c.repo.GetIssueByNumber(ctx, userID, r.TeamID, ref.Number)
	if errors.Is(err, base.ErrNotFound) {
		return 0, invalid("this team has no issue " + name)
	}
	if err != nil {
		return 0, err
	}
	return b.ID, nil
}

// cycleError names the chain an edge would close: the blocker waits, maybe
// through others, on the issue that would wait on it.
func cycleError(key string, numbers []int64) error {
	path := make([]string, len(numbers))
	for i, n := range numbers {
		path[i] = mapper.IssueIdentifier(key, n)
	}
	from, to := path[0], path[len(path)-1]
	msg := from + " already waits on " + to
	if through := path[1 : len(path)-1]; len(through) > 0 {
		msg += " (through " + list(through) + ")"
	}
	return &entity.IssueCycleError{Message: msg + ", so " + to + " can't wait on " + from, Path: path}
}

// list names items as a sentence does: "A", "A and B", "A, B and C".
func list(items []string) string {
	if len(items) == 1 {
		return items[0]
	}
	return strings.Join(items[:len(items)-1], ", ") + " and " + items[len(items)-1]
}

// changeBlocker runs an edge change, add or remove, on the issue the
// request names by its id, and answers the issue as it is now. Both issues'
// pages are told: the waiting issue by action, which telemetry counts, the
// blocker's by a sync, which it does not.
func (c *controller) changeBlocker(ctx context.Context, req entity.IssueBlockerRequest, action entity.Action,
	write func(ch base.IssueChange, blockerID int64) error) (entity.IssueDetail, error) {
	if err := c.enabled(); err != nil {
		return entity.IssueDetail{}, err
	}
	r, err := c.get(ctx, req.Ref)
	if err != nil {
		return entity.IssueDetail{}, err
	}
	blockerID, err := c.blockerOf(ctx, req.Ref.UserID, r, req.Blocker)
	if err != nil {
		return entity.IssueDetail{}, err
	}
	if err := write(c.change(ctx, req.Ref.UserID, r.TeamID, r.ID, 0), blockerID); err != nil {
		var cycle *base.IssueBlockerCycle
		if errors.As(err, &cycle) {
			return entity.IssueDetail{}, cycleError(r.TeamKey, cycle.Path)
		}
		return entity.IssueDetail{}, fromRepo(err, "")
	}
	c.emit(ctx, action, req.Ref.UserID, r.TeamID, r.ID, 0)
	c.emit(ctx, entity.ActionIssueSync, req.Ref.UserID, r.TeamID, blockerID, 0)
	if r, err = c.repo.GetIssue(ctx, req.Ref.UserID, r.TeamID, r.ID); err != nil {
		return entity.IssueDetail{}, err
	}
	return c.detail(ctx, req.Ref.UserID, r)
}

func (c *controller) AddBlocker(ctx context.Context, req entity.IssueBlockerRequest) (entity.IssueDetail, error) {
	return c.changeBlocker(ctx, req, entity.ActionIssueBlockerAdd, func(ch base.IssueChange, blockerID int64) error {
		return c.repo.AddIssueBlocker(ctx, ch, blockerID, int64(c.caps.MaxBlockersPerIssue))
	})
}

func (c *controller) RemoveBlocker(ctx context.Context, req entity.IssueBlockerRequest) (entity.IssueDetail, error) {
	return c.changeBlocker(ctx, req, entity.ActionIssueBlockerRemove, func(ch base.IssueChange, blockerID int64) error {
		return c.repo.RemoveIssueBlocker(ctx, ch, blockerID)
	})
}
