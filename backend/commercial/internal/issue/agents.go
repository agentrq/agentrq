// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: LicenseRef-AgentRQ-Commercial

package issue

import (
	"context"
	"time"

	"github.com/agentrq/agentrq/backend/commercial/internal/projectmodel"
	"github.com/agentrq/agentrq/backend/commercial/internal/projectrepo"
)

// Agents names agents by id from the names the server keeps. A new agent's
// name is written to its table only a while after its first change, so the
// rows' join finds none for it: without this, an agent's first moves read as
// its member's.
type Agents interface {
	Names(ctx context.Context, agentIDs, modelIDs []int64) (map[int64]string, map[int64]string, error)
}

// namedRepository is the repository with the agents its rows' join left
// unnamed named. A name it cannot find stays empty: a row is never refused
// for want of one.
type namedRepository struct {
	Repository
	agents Agents
}

// name fills in the agent names rows lack. agent gives a row's name, to set,
// and its agent's id.
func name[T any](ctx context.Context, agents Agents, rows []T, agent func(*T) (*string, int64)) {
	var ids []int64
	for i := range rows {
		if n, id := agent(&rows[i]); *n == "" && id != 0 {
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		return
	}
	names, _, err := agents.Names(ctx, ids, nil)
	if err != nil {
		return
	}
	for i := range rows {
		if n, id := agent(&rows[i]); *n == "" && id != 0 {
			*n = names[id]
		}
	}
}

func issueAgent(r *projectrepo.IssueRow) (*string, int64)            { return &r.AgentName, r.AgentID }
func taskAgent(r *projectrepo.IssueTaskRow) (*string, int64)         { return &r.AgentName, r.AgentID }
func activityAgent(r *projectrepo.IssueActivityRow) (*string, int64) { return &r.AgentName, r.AgentID }
func linkAgent(r *projectrepo.IssueLinkRow) (*string, int64)         { return &r.AgentName, r.AgentID }

func (r namedRepository) one(ctx context.Context, row projectrepo.IssueRow, err error) (projectrepo.IssueRow, error) {
	if err != nil {
		return row, err
	}
	rows := []projectrepo.IssueRow{row}
	name(ctx, r.agents, rows, issueAgent)
	return rows[0], nil
}

func (r namedRepository) CreateIssue(ctx context.Context, iss projectmodel.Issue, maxIssues int64) (projectrepo.IssueRow, error) {
	row, err := r.Repository.CreateIssue(ctx, iss, maxIssues)
	return r.one(ctx, row, err)
}

func (r namedRepository) GetIssue(ctx context.Context, userID, teamID, issueID int64) (projectrepo.IssueRow, error) {
	row, err := r.Repository.GetIssue(ctx, userID, teamID, issueID)
	return r.one(ctx, row, err)
}

func (r namedRepository) GetIssueByNumber(ctx context.Context, userID, teamID, number int64) (projectrepo.IssueRow, error) {
	row, err := r.Repository.GetIssueByNumber(ctx, userID, teamID, number)
	return r.one(ctx, row, err)
}

func (r namedRepository) UpdateIssue(ctx context.Context, ch projectrepo.IssueChange, u projectrepo.IssueUpdate, maxIssues int64) (projectrepo.IssueRow, error) {
	row, err := r.Repository.UpdateIssue(ctx, ch, u, maxIssues)
	return r.one(ctx, row, err)
}

func (r namedRepository) SearchIssues(ctx context.Context, f projectrepo.IssueFilter) ([]projectrepo.IssueRow, error) {
	rows, err := r.Repository.SearchIssues(ctx, f)
	name(ctx, r.agents, rows, issueAgent)
	return rows, err
}

func (r namedRepository) ListIssueTasks(ctx context.Context, issueID int64) ([]projectrepo.IssueTaskRow, error) {
	rows, err := r.Repository.ListIssueTasks(ctx, issueID)
	name(ctx, r.agents, rows, taskAgent)
	return rows, err
}

func (r namedRepository) ListIssueActivities(ctx context.Context, issueID int64, limit int, after int64) ([]projectrepo.IssueActivityRow, error) {
	rows, err := r.Repository.ListIssueActivities(ctx, issueID, limit, after)
	name(ctx, r.agents, rows, activityAgent)
	return rows, err
}

func (r namedRepository) ListIssueLinks(ctx context.Context, issueID int64, now time.Time) ([]projectrepo.IssueLinkRow, error) {
	rows, err := r.Repository.ListIssueLinks(ctx, issueID, now)
	name(ctx, r.agents, rows, linkAgent)
	return rows, err
}
