// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package model

import (
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
)

func FromDetailedStatsModelToGetDetailedWorkspaceStatsResponseEntity(m model.DetailedStats) entity.GetDetailedWorkspaceStatsResponse {
	return entity.GetDetailedWorkspaceStatsResponse{
		Summary:    FromStatsSummaryModelToWorkspaceStatsSummaryEntity(m.Summary),
		Timeseries: FromStatsTimeseriesModelToWorkspaceStatsTimeseriesEntity(m.Timeseries),
		Heatmap:    FromStatsHeatmapModelToWorkspaceStatsHeatmapEntity(m.Heatmap),
	}
}

// FromStatsSummaryModelToWorkspaceStatsSummaryEntity is a conversion: the two
// have the same fields, and a field added to one alone fails to compile here.
func FromStatsSummaryModelToWorkspaceStatsSummaryEntity(m model.StatsSummary) entity.WorkspaceStatsSummary {
	return entity.WorkspaceStatsSummary(m)
}

func FromStatsTimeseriesModelToWorkspaceStatsTimeseriesEntity(m model.StatsTimeseries) entity.WorkspaceStatsTimeseries {
	return entity.WorkspaceStatsTimeseries{
		TasksCompleted: FromDayCountModelsToDailyStatEntities(m.TasksCompleted),
		Messages:       FromDayCountModelsToDailyStatEntities(m.Messages),
	}
}

func FromStatsHeatmapModelToWorkspaceStatsHeatmapEntity(m model.StatsHeatmap) entity.WorkspaceStatsHeatmap {
	return entity.WorkspaceStatsHeatmap{
		Granularity:    m.Granularity,
		RangeStart:     m.RangeStart,
		RangeEnd:       m.RangeEnd,
		TasksCompleted: FromBucketCountModelsToHeatmapStatEntities(m.TasksCompleted),
		Messages:       FromBucketCountModelsToHeatmapStatEntities(m.Messages),
	}
}

// FromDayCountModelsToDailyStatEntities keeps a nil list nil: the API sends it
// as null, and an empty one as [].
func FromDayCountModelsToDailyStatEntities(ms []model.DayCount) []entity.DailyStat {
	if ms == nil {
		return nil
	}
	out := make([]entity.DailyStat, len(ms))
	for i, m := range ms {
		out[i] = entity.DailyStat(m)
	}
	return out
}

// FromBucketCountModelsToHeatmapStatEntities keeps a nil list nil, as
// FromDayCountModelsToDailyStatEntities does.
func FromBucketCountModelsToHeatmapStatEntities(ms []model.BucketCount) []entity.HeatmapStat {
	if ms == nil {
		return nil
	}
	out := make([]entity.HeatmapStat, len(ms))
	for i, m := range ms {
		out[i] = entity.HeatmapStat(m)
	}
	return out
}
