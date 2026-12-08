// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"testing"

	"github.com/agentrq/agentrq/backend/internal/repository/sqlguard"
)

// dynamicSQL names each fragment that puts SQL text together at run time,
// as function:fragment, and why it is safe: the fragment is one of our own
// constants, never a value from a caller. Values always go through a ?
// placeholder. A fragment is a non-constant operand of a + or of
// fmt.Sprintf, or the whole argument when it is neither.
var dynamicSQL = map[string]string{
	"listTasks:metadataExpr":                           "the per-database metadata filter",
	"listTasks:orderBy":                                "the per-database sort order, and an ORDER BY picked from constants by the status filter",
	"GetNextTask:sortExpr":                             "the per-database sort order",
	"taskCountsByCategory:metadataExpr":                "the per-database metadata filter",
	"ListTaskPreviews:queueExpr":                       "the per-database sort order",
	"syncNeedsInput:pendingRequestClause(tx)":          "pendingRequestClause, a per-database constant",
	"AnswerCard:setAnsweredExpr(tx)":                   "setAnsweredExpr, a per-database constant",
	"listTasks:awaitingReplyClause(r.conn(ctx))":       "awaitingReplyClause, a per-database constant",
	"awaitingReplyMessages:clause":                     "the per-database reply messages filter",
	"ListTaskChanges:changed":                          "the per-database changed-tasks filter",
	"ListTaskChanges:order":                            "the per-database change-time order",
	"CountNewMessages:clause":                          "the per-database conversation filter",
	"ListNewestMessages:clause":                        "the per-database conversation filter",
	"detailedStats:scopeClause":                        "a scope its three callers pass as a literal",
	"detailedStats:dateExpr":                           "the per-database date buckets",
	"detailedStats:bucketExpr":                         "the per-database date buckets",
	"telemetryCounts:table":                            "a rollup table name its callers pass as a literal",
	"moveTelemetry:table":                              "the rollup table names in telemetryRollupTables",
	"ListTaskLatencyRollups:taskLatencyRollupTable[g]": "a table from taskLatencyRollupTable",
	"mergeTaskLatencyRollups:from":                     "latency table constants from its two callers",
	"writeTaskLatencyRollups:table":                    "latency table constants from every caller",
	"moveTaskLatencyRollups:table":                     "the three latency table constants",
}

// TestSQLTextIsConstant fails when SQL text reaching GORM is not a
// compile-time constant outside the expressions in dynamicSQL. Request input
// pasted into a query is SQL injection; a value must go through ? instead.
func TestSQLTextIsConstant(t *testing.T) { sqlguard.Run(t, ".", dynamicSQL) }
