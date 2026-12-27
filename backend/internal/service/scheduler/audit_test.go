// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package scheduler

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"testing"

	"github.com/golang/mock/gomock"
	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/audit"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/service/eventbus"
	mock_idgen "github.com/agentrq/agentrq/backend/internal/service/mocks/idgen"
	mock_repo "github.com/agentrq/agentrq/backend/internal/service/mocks/repository"
)

func auditLines(buf *bytes.Buffer) []map[string]any {
	var out []map[string]any
	sc := bufio.NewScanner(bytes.NewReader(buf.Bytes()))
	for sc.Scan() {
		var l map[string]any
		if json.Unmarshal(sc.Bytes(), &l) == nil && l["audit"] == float64(1) {
			out = append(out, l)
		}
	}
	return out
}

// A run is the server's work for the schedule's owner: the run's own write
// carries that client. The run is not audited (its schedule is), whichever
// instance started it.
func TestAScheduledRunIsNotAudited(t *testing.T) {
	b62 := func(id int64) string { return monoflake.ID(id).String() }
	owner := audit.Client{Actor: audit.ActorSystem, RequestSource: audit.RequestSourceScheduler, UserID: b62(1)}
	for _, tc := range []struct {
		name     string
		schedule string
		won      bool
		run      int64
		checks   int // for a run still open: a one-time task has none
	}{
		{"recurring", "* * * * *", true, 2, 2},
		{"one-time", "0 9 1 1 *", true, 1, 0},
		{"recurring, lost", "* * * * *", false, 0, 2},
		{"one-time, lost", "0 9 1 1 *", false, 0, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			buf := captureLogs(t)
			ctrl := gomock.NewController(t)
			repo := mock_repo.NewMockRepository(ctrl)
			ids := mock_idgen.NewMockService(ctrl)
			s := New(repo, ids, eventbus.New(), nil, nil).(*scheduler)

			var wrote audit.Client
			write := func(ctx context.Context, _ model.Task) (bool, error) {
				wrote, _ = audit.ClientFromContext(ctx)
				return tc.won, nil
			}
			repo.EXPECT().SystemCheckTaskExists(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(
				func(ctx context.Context, _, _ int64, _ string) (bool, error) {
					if c, _ := audit.ClientFromContext(ctx); c != owner {
						t.Errorf("checked as %+v", c)
					}
					return false, nil
				}).Times(tc.checks)
			repo.EXPECT().SystemCreateCronRun(gomock.Any(), gomock.Any()).DoAndReturn(write).AnyTimes()
			repo.EXPECT().SystemStartOneTimeTask(gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(
				func(ctx context.Context, run, _ model.Task) (bool, error) { return write(ctx, run) }).AnyTimes()
			ids.EXPECT().NextID().Return(int64(2)).AnyTimes()

			s.spawn(context.Background(), model.Task{ID: 1, WorkspaceID: 10, UserID: 1, Title: "secret title", CronSchedule: tc.schedule}, spawnAt)

			if wrote != owner {
				t.Errorf("run written as %+v", wrote)
			}
			if got := auditLines(buf); len(got) != 0 {
				t.Errorf("lines %v", got)
			}
			if bytes.Contains(buf.Bytes(), []byte("secret title")) {
				t.Error("the title reached the log")
			}
		})
	}
}
