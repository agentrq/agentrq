// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package model

import (
	"reflect"
	"testing"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
)

// The repository's statistics reach the API whole: every count, and each list
// as it came, and a list with nothing in it empty, nil or not, so it is sent
// as [] and never null.
func TestFromDetailedStatsModelToGetDetailedWorkspaceStatsResponseEntity(t *testing.T) {
	cases := []struct {
		name string
		in   model.DetailedStats
		want entity.GetDetailedWorkspaceStatsResponse
	}{{
		name: "every count",
		in: model.DetailedStats{
			Summary: model.StatsSummary{TasksCompleted: 1, TasksScheduled: 2, Messages: 3, ManualApprovals: 4, AutoApprovals: 5, Denies: 6},
			Timeseries: model.StatsTimeseries{
				TasksCompleted: []model.DayCount{{Date: "2026-12-04", Count: 7}},
				Messages:       []model.DayCount{{Date: "2026-12-05", Count: 8}},
			},
			Heatmap: model.StatsHeatmap{
				Granularity:    "hour",
				RangeStart:     9,
				RangeEnd:       10,
				TasksCompleted: []model.BucketCount{{Bucket: "2026-12-04 09:00", Count: 11}},
				Messages:       []model.BucketCount{{Bucket: "2026-12-04 10:00", Count: 12}},
			},
		},
		want: entity.GetDetailedWorkspaceStatsResponse{
			Summary: entity.WorkspaceStatsSummary{TasksCompleted: 1, TasksScheduled: 2, Messages: 3, ManualApprovals: 4, AutoApprovals: 5, Denies: 6},
			Timeseries: entity.WorkspaceStatsTimeseries{
				TasksCompleted: []entity.DailyStat{{Date: "2026-12-04", Count: 7}},
				Messages:       []entity.DailyStat{{Date: "2026-12-05", Count: 8}},
			},
			Heatmap: entity.WorkspaceStatsHeatmap{
				Granularity:    "hour",
				RangeStart:     9,
				RangeEnd:       10,
				TasksCompleted: []entity.HeatmapStat{{Bucket: "2026-12-04 09:00", Count: 11}},
				Messages:       []entity.HeatmapStat{{Bucket: "2026-12-04 10:00", Count: 12}},
			},
		},
	}, {
		name: "nil lists",
		in:   model.DetailedStats{},
		want: entity.GetDetailedWorkspaceStatsResponse{
			Timeseries: entity.WorkspaceStatsTimeseries{TasksCompleted: []entity.DailyStat{}, Messages: []entity.DailyStat{}},
			Heatmap:    entity.WorkspaceStatsHeatmap{TasksCompleted: []entity.HeatmapStat{}, Messages: []entity.HeatmapStat{}},
		},
	}, {
		name: "empty lists",
		in: model.DetailedStats{
			Timeseries: model.StatsTimeseries{TasksCompleted: []model.DayCount{}, Messages: []model.DayCount{}},
			Heatmap:    model.StatsHeatmap{TasksCompleted: []model.BucketCount{}, Messages: []model.BucketCount{}},
		},
		want: entity.GetDetailedWorkspaceStatsResponse{
			Timeseries: entity.WorkspaceStatsTimeseries{TasksCompleted: []entity.DailyStat{}, Messages: []entity.DailyStat{}},
			Heatmap:    entity.WorkspaceStatsHeatmap{TasksCompleted: []entity.HeatmapStat{}, Messages: []entity.HeatmapStat{}},
		},
	}}
	for _, c := range cases {
		// DeepEqual tells a nil list from an empty one.
		if got := FromDetailedStatsModelToGetDetailedWorkspaceStatsResponseEntity(c.in); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: the statistics came out as\n%+v\nwant\n%+v", c.name, got, c.want)
		}
	}
}
