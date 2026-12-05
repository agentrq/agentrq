// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package model

// DetailedStats is what the statistics pages show of a window: the actions
// counted by kind, and completions and messages over time. No type in this
// file is a table: the repository counts them from the telemetries.
type DetailedStats struct {
	Summary    StatsSummary
	Timeseries StatsTimeseries
	Heatmap    StatsHeatmap
}

// StatsSummary counts the window's actions by kind.
type StatsSummary struct {
	TasksCompleted  int64
	TasksScheduled  int64
	Messages        int64
	ManualApprovals int64
	AutoApprovals   int64
	Denies          int64
}

// StatsTimeseries is the window's completions and messages, by day.
type StatsTimeseries struct {
	TasksCompleted []DayCount
	Messages       []DayCount
}

// DayCount is one day's count; Date is YYYY-MM-DD.
type DayCount struct {
	Date  string
	Count int64
}

// StatsHeatmap is the window's completions and messages by hour, for a week
// or less, or else by day, as Granularity says.
type StatsHeatmap struct {
	Granularity    string
	RangeStart     int64
	RangeEnd       int64
	TasksCompleted []BucketCount
	Messages       []BucketCount
}

// BucketCount is one hour's or day's count.
type BucketCount struct {
	Bucket string
	Count  int64
}

// UserStats is DetailedStats over every workspace of a user, with each
// workspace's share.
type UserStats struct {
	Summary    StatsSummary
	Timeseries StatsTimeseries
	Heatmap    StatsHeatmap
	Workspaces []WorkspaceStatsRow
}

// WorkspaceStatsRow is one workspace's share of UserStats, by its raw id.
type WorkspaceStatsRow struct {
	WorkspaceID    int64
	Name           string
	TasksCompleted int64
	Messages       int64
}
