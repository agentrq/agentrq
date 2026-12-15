// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"
)

type testErr string

func (e testErr) Error() string { return string(e) }

// errFlaky is a failure a test injects.
const errFlaky testErr = "flaky: refused"

// waitMembers waits within for cond, named what.
func waitMembers(t *testing.T, within time.Duration, what string, cond func() bool) {
	t.Helper()
	for deadline := time.Now().Add(within); !cond(); {
		if time.Now().After(deadline) {
			t.Fatalf("timed out after %s waiting for %s", within, what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// clusterMetric reads a's /metrics, as an operator does: the value of the
// series named name whose labels include each of labels, written
// key="value"; -1 when there is none.
func clusterMetric(a *App, name string, labels ...string) float64 {
	line := regexp.MustCompile(`(?m)^` + regexp.QuoteMeta(name) + `\{([^}]*)\} (\S+)$`)
	for _, m := range line.FindAllStringSubmatch(scrapeMetrics(a), -1) {
		matches := true
		for _, l := range labels {
			matches = matches && strings.Contains(","+m[1]+",", ","+l+",")
		}
		if matches {
			v, _ := strconv.ParseFloat(m[2], 64)
			return v
		}
	}
	return -1
}

// noticeCount is agentrq_cluster_notify_total for kind and result on a.
func noticeCount(a *App, kind, result string) float64 {
	return clusterMetric(a, "agentrq_cluster_notify_total", `kind="`+kind+`"`, `result="`+result+`"`)
}
