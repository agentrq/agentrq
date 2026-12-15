// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package clustermetrics

import (
	"strings"
	"testing"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"
)

var testLabels = Labels{
	StreamOps:     []string{"write", "read"},
	StreamResults: []string{"ok", "error"},
	NoticeKinds:   []string{"event", "crud"},
	NoticeResults: []string{"published", "applied"},
	FenceKind:     "fence",
	FenceResults:  []string{"published"},
	FenceReasons:  []string{"not_listed", "heartbeat"},
	SlackPaths:    []string{"/slack/events"},
}

// families gathers reg: each metric family's name, and how many series it
// has.
func families(t *testing.T, reg *prometheus.Registry) map[string]int {
	t.Helper()
	got, err := reg.Gather()
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]int{}
	for _, f := range got {
		out[f.GetName()] = len(f.GetMetric())
	}
	return out
}

func TestEverySeriesStartsAtZero(t *testing.T) {
	reg := prometheus.NewRegistry()
	New(reg, testLabels)
	got := families(t, reg)
	for name, series := range map[string]int{
		"agentrq_cluster_stream_counts_total":          4,
		"agentrq_cluster_notify_total":                 5,
		"agentrq_cluster_heartbeats_total":             2,
		"agentrq_cluster_fences_total":                 2,
		"agentrq_cluster_members_lock_held":            1,
		"agentrq_cluster_member_lists_published_total": 1,
		"agentrq_cluster_fenced":                       1,
		"agentrq_cluster_notify_swept_total":           1,
		"agentrq_cluster_notify_listening":             1,
		"agentrq_cluster_releases_total":               1,
		"agentrq_cluster_accounts_claimed_away_total":  1,
		"agentrq_cluster_daemon_refusals_total":        1,
	} {
		if got[name] != series {
			t.Errorf("%s: %d series, want %d", name, got[name], series)
		}
	}
}

func TestEveryCountLands(t *testing.T) {
	reg := prometheus.NewRegistry()
	m := New(reg, testLabels)
	m.NodeLease(func() float64 { return 3 }, func() float64 { return 2 })
	m.OwnedSize(func() int { return 4 })
	m.Notice("event", "applied")
	m.Swept(5)
	m.ListenerConnect(true)
	m.ListenerConnect(false)
	m.Listening(true)
	m.Heartbeat(true)
	m.Heartbeat(false)
	m.LockHeld(true)
	m.Published()
	m.Fence("heartbeat")
	m.ClaimedAway()
	m.Released(2, 3)
	m.GitSyncJoin("queued")
	m.HookLabelReads()("known")
	m.DaemonRefused()
	m.Refused("time")
	m.StreamCount("write", "ok")
	m.SlackStep(SlackOwner)("/slack/events", "handled")
	m.SlackStep(SlackLookup)("/slack/elsewhere", "none")

	for _, c := range []struct {
		c    prometheus.Collector
		want float64
	}{
		{m.notices.WithLabelValues("event", "applied"), 1},
		{m.swepts, 5},
		{m.connects.WithLabelValues("ok"), 1},
		{m.connects.WithLabelValues("error"), 1},
		{m.listener, 1},
		{m.heartbeats.WithLabelValues("ok"), 1},
		{m.heartbeats.WithLabelValues("failed"), 1},
		{m.lockHolder, 1},
		{m.publishes, 1},
		{m.fences.WithLabelValues("heartbeat"), 1},
		{m.fencedGauge, 1},
		{m.claims, 1},
		{m.releases, 1},
		{m.releasedHeld.WithLabelValues("acp_link"), 2},
		{m.releasedHeld.WithLabelValues("mcp_server"), 3},
		{m.gitSyncJoins.WithLabelValues("queued"), 1},
		{m.labelReads.WithLabelValues("known"), 1},
		{m.daemonRefusals, 1},
		{m.refusals.WithLabelValues("time"), 1},
		{m.streamCounts.WithLabelValues("write", "ok"), 1},
		{m.slack.WithLabelValues("/slack/events", SlackOwner, "handled"), 1},
		{m.slack.WithLabelValues("other", SlackLookup, "none"), 1},
	} {
		if got := testutil.ToFloat64(c.c); got != c.want {
			t.Errorf("%v: %v, want %v", c.c, got, c.want)
		}
	}
	m.FencedNow(false)
	m.LockHeld(false)
	m.Listening(false)
	for _, g := range []prometheus.Gauge{m.fencedGauge, m.lockHolder, m.listener} {
		if testutil.ToFloat64(g) != 0 {
			t.Errorf("%v stays set", g)
		}
	}

	scrape, err := testutil.GatherAndCount(reg, "agentrq_cluster_node", "agentrq_cluster_node_lease_renewals_failed_total", "agentrq_cluster_owned_accounts")
	if err != nil || scrape != 3 {
		t.Fatalf("read at scrape: %d series, %v", scrape, err)
	}
	if err := testutil.GatherAndCompare(reg, strings.NewReader(`
# HELP agentrq_cluster_owned_accounts Accounts the cluster proxy sends to this instance.
# TYPE agentrq_cluster_owned_accounts gauge
agentrq_cluster_owned_accounts 4
`), "agentrq_cluster_owned_accounts"); err != nil {
		t.Fatal(err)
	}
}

// Without a registerer, as with prometheus off, every count is a no-op.
func TestWithoutARegistererNothingIsCounted(t *testing.T) {
	m := New(nil, testLabels)
	m.NodeLease(nil, nil)
	m.OwnedSize(nil)
	m.Notice("event", "applied")
	m.Swept(1)
	m.ListenerConnect(true)
	m.Listening(true)
	m.Heartbeat(true)
	m.LockHeld(true)
	m.Published()
	m.Fence("heartbeat")
	m.FencedNow(false)
	m.ClaimedAway()
	m.Released(1, 1)
	m.GitSyncJoin("clean")
	m.HookLabelReads()("known")
	m.DaemonRefused()
	m.Refused("time")
	m.StreamCount("write", "ok")
	m.SlackStep(SlackOwner)("/slack/events", "handled")
}

// A nil Metrics is cluster mode off: the hooks controller then reads no
// label it did not keep.
func TestNoMetricsReadNoHookLabels(t *testing.T) {
	var m *Metrics
	if m.HookLabelReads() != nil {
		t.Fatal("cluster mode off reads hook labels")
	}
}
