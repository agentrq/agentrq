// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package issue

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/agentrq/agentrq/backend/internal/service/mocks/repository"
	"github.com/golang/mock/gomock"
)

// agentNames knows agent 7 as claude-code, or fails; asked keeps every list asked.
type agentNames struct {
	err   error
	asked [][]int64
}

func (a *agentNames) Names(_ context.Context, ids, _ []int64) (map[int64]string, map[int64]string, error) {
	a.asked = append(a.asked, ids)
	if a.err != nil {
		return nil, nil, a.err
	}
	return map[int64]string{7: "claude-code"}, nil, nil
}

// An agent whose name is not in its table yet is named from the server's
// names, on every read that carries one; a row already named, or with no
// agent, is left as it is, and is not asked about.
func TestIssueRowsNameAnAgentTheJoinMissed(t *testing.T) {
	ctx := context.Background()
	any := gomock.Any()
	unnamed := base.IssueRow{Issue: model.Issue{ID: 1, AgentID: 7}}
	named := base.IssueRow{Issue: model.Issue{ID: 2, AgentID: 8}, AgentName: "codex"}
	none := base.IssueRow{Issue: model.Issue{ID: 3}}

	ctrl := gomock.NewController(t)
	m := repository.NewMockRepository(ctrl)
	names := &agentNames{}
	r := namedRepository{Repository: m, agents: names}

	m.EXPECT().CreateIssue(any, any, any).Return(unnamed, nil)
	m.EXPECT().GetIssue(any, any, any, any).Return(unnamed, nil)
	m.EXPECT().GetIssueByNumber(any, any, any, any).Return(unnamed, nil)
	m.EXPECT().UpdateIssue(any, any, any, any).Return(unnamed, nil)
	for what, read := range map[string]func() (base.IssueRow, error){
		"create": func() (base.IssueRow, error) { return r.CreateIssue(ctx, model.Issue{}, 0) },
		"get":    func() (base.IssueRow, error) { return r.GetIssue(ctx, 1, 1, 1) },
		"number": func() (base.IssueRow, error) { return r.GetIssueByNumber(ctx, 1, 1, 1) },
		"update": func() (base.IssueRow, error) { return r.UpdateIssue(ctx, base.IssueChange{}, base.IssueUpdate{}, 0) },
	} {
		if row, err := read(); err != nil || row.AgentName != "claude-code" {
			t.Errorf("%s: %q, %v", what, row.AgentName, err)
		}
	}

	m.EXPECT().SearchIssues(any, any).Return([]base.IssueRow{unnamed, named, none}, nil)
	rows, err := r.SearchIssues(ctx, base.IssueFilter{})
	if got := []string{rows[0].AgentName, rows[1].AgentName, rows[2].AgentName}; err != nil || !reflect.DeepEqual(got, []string{"claude-code", "codex", ""}) {
		t.Errorf("search: %q, %v", got, err)
	}
	if last := names.asked[len(names.asked)-1]; !reflect.DeepEqual(last, []int64{7}) {
		t.Errorf("asked about %v, want only the unnamed agent", last)
	}

	m.EXPECT().ListIssueTasks(any, any).Return([]base.IssueTaskRow{{TaskID: 1, AgentID: 7}, {TaskID: 2}}, nil)
	tasks, err := r.ListIssueTasks(ctx, 1)
	if err != nil || tasks[0].AgentName != "claude-code" || tasks[1].AgentName != "" {
		t.Errorf("tasks: %+v, %v", tasks, err)
	}
	m.EXPECT().ListIssueActivities(any, any, any, any).Return([]base.IssueActivityRow{{IssueActivity: model.IssueActivity{ID: 1, AgentID: 7}}}, nil)
	history, err := r.ListIssueActivities(ctx, 1, 10, 0)
	if err != nil || history[0].AgentName != "claude-code" {
		t.Errorf("history: %+v, %v", history, err)
	}
	// A link found in the agent's first reply names it at once.
	m.EXPECT().ListIssueLinks(any, any, any).Return([]base.IssueLinkRow{{IssueLink: model.IssueLink{ID: 1, AgentID: 7}}, {IssueLink: model.IssueLink{ID: 2}}}, nil)
	links, err := r.ListIssueLinks(ctx, 1, time.Time{})
	if err != nil || links[0].AgentName != "claude-code" || links[1].AgentName != "" {
		t.Errorf("links: %+v, %v", links, err)
	}

	// Nothing to name asks nothing.
	asked := len(names.asked)
	m.EXPECT().SearchIssues(any, any).Return([]base.IssueRow{named, none}, nil)
	if _, err := r.SearchIssues(ctx, base.IssueFilter{}); err != nil || len(names.asked) != asked {
		t.Errorf("asked %d times for named rows, %v", len(names.asked)-asked, err)
	}
}

// The names failing leaves the rows as read; the repository failing is
// passed on, with nothing asked.
func TestIssueRowsKeepTheirNamesOnAFailure(t *testing.T) {
	ctx := context.Background()
	any := gomock.Any()
	ctrl := gomock.NewController(t)
	m := repository.NewMockRepository(ctrl)
	names := &agentNames{err: errDB}
	r := namedRepository{Repository: m, agents: names}

	m.EXPECT().GetIssue(any, any, any, any).Return(base.IssueRow{Issue: model.Issue{ID: 1, AgentID: 7}}, nil)
	if row, err := r.GetIssue(ctx, 1, 1, 1); err != nil || row.AgentName != "" {
		t.Errorf("a failed naming: %q, %v", row.AgentName, err)
	}

	names.asked = nil
	m.EXPECT().GetIssue(any, any, any, any).Return(base.IssueRow{}, errDB)
	if _, err := r.GetIssue(ctx, 1, 1, 1); !errors.Is(err, errDB) || names.asked != nil {
		t.Errorf("a failed read: %v, asked %v", err, names.asked)
	}
}

// New names agents only when given the names.
func TestIssueControllerNamesAgentsWhenGivenTheNames(t *testing.T) {
	ctrl := gomock.NewController(t)
	m := repository.NewMockRepository(ctrl)
	if c := New(Params{Repository: m}).(*controller); c.repo != Repository(m) {
		t.Errorf("without names the repository is wrapped: %T", c.repo)
	}
	if c := New(Params{Repository: m, Agents: &agentNames{}}).(*controller); reflect.TypeOf(c.repo) != reflect.TypeOf(namedRepository{}) {
		t.Errorf("with names the repository is %T", c.repo)
	}
}
