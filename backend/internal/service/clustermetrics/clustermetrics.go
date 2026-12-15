// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Package clustermetrics owns cluster mode's Prometheus metrics: their names,
// help and labels, which operators' dashboards and alerts read, so they
// change only on purpose. It knows no cluster rule: the label values a
// metric starts with are handed in, and each controller sees only the few
// methods it calls, through a port of its own.
package clustermetrics

import (
	"github.com/prometheus/client_golang/prometheus"
)

// Labels are the label values each metric is created with, so a series
// reads 0 before its first count instead of being missing: a CounterVec
// with no values yet is not exported at all.
type Labels struct {
	// StreamOps and StreamResults are the stream counts' op and result.
	StreamOps     []string
	StreamResults []string
	// NoticeKinds × NoticeResults are the notices' kinds and results;
	// FenceKind × FenceResults the fences', which have fewer.
	NoticeKinds   []string
	NoticeResults []string
	FenceKind     string
	FenceResults  []string
	// FenceReasons are why this instance fenced itself.
	FenceReasons []string
	// SlackPaths are the public Slack paths; any other is counted as
	// other.
	SlackPaths []string
}

// Metrics counts what cluster mode does; built with no registerer, it counts
// nothing.
type Metrics struct {
	refusals       *prometheus.CounterVec
	streamCounts   *prometheus.CounterVec
	slack          *prometheus.CounterVec
	slackPaths     []string
	releases       prometheus.Counter
	claims         prometheus.Counter
	releasedHeld   *prometheus.CounterVec
	gitSyncJoins   *prometheus.CounterVec
	labelReads     *prometheus.CounterVec
	daemonRefusals prometheus.Counter
	notices        *prometheus.CounterVec
	swepts         prometheus.Counter
	connects       *prometheus.CounterVec
	listener       prometheus.Gauge
	heartbeats     *prometheus.CounterVec
	lockHolder     prometheus.Gauge
	publishes      prometheus.Counter
	fences         *prometheus.CounterVec
	fencedGauge    prometheus.Gauge
	registerer     prometheus.Registerer
}

// New registers cluster mode's metrics on registerer, nil when prometheus
// is off.
func New(registerer prometheus.Registerer, l Labels) *Metrics {
	m := &Metrics{registerer: registerer, slackPaths: l.SlackPaths}
	if registerer == nil {
		return m
	}
	m.refusals = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "agentrq_cluster_internal_refusals_total",
		Help: "Internal calls refused, by reason: protocol, missing, time, skew, signature.",
	}, []string{"reason"})
	m.streamCounts = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "agentrq_cluster_stream_counts_total",
		Help: "Agent stream counts in the shared database, by op and result: write, this instance's every 15 s; prune, after each write, of counts not written for 10 min; read, every instance's for admin stats; delete, this instance's at shutdown; each ok or error.",
	}, []string{"op", "result"})
	for _, op := range l.StreamOps {
		for _, result := range l.StreamResults {
			m.streamCounts.WithLabelValues(op, result)
		}
	}
	m.slack = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "agentrq_cluster_slack_requests_total",
		Help: "Slack requests, by path, step and result. Step lookup, the cluster proxy asking which account a request acts for: account, none, unsigned, invalid, error. Step owner, a request on the public Slack routes: handled (its account the stamped one), none (it acts for no account), mismatch and unstamped (refused with 503, nothing run), unsigned, invalid, error.",
	}, []string{"path", "step", "result"})
	m.releases = prometheus.NewCounter(prometheus.CounterOpts{
		Name: "agentrq_cluster_releases_total",
		Help: "Accounts the cluster proxy released from this instance, those that held nothing included.",
	})
	m.claims = prometheus.NewCounter(prometheus.CounterOpts{
		Name: "agentrq_cluster_accounts_claimed_away_total",
		Help: "Accounts this instance let go of because another instance started serving them before the cluster proxy released them here. The proxy releases first, so this stays at zero; a rising count means a release was skipped.",
	})
	m.releasedHeld = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "agentrq_cluster_released_total",
		Help: "What releasing accounts ended here, by kind: acp_link, mcp_server.",
	}, []string{"kind"})
	m.gitSyncJoins = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "agentrq_cluster_git_sync_joins_total",
		Help: "Accounts joining the owned set, checked for a failed git sync push, by result: queued, clean, error.",
	}, []string{"result"})
	m.labelReads = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "agentrq_cluster_hook_label_reads_total",
		Help: "Hook labels this instance had not kept, read from the database, by result: known, missing, error.",
	}, []string{"result"})
	m.daemonRefusals = prometheus.NewCounter(prometheus.CounterOpts{
		Name: "agentrq_cluster_daemon_refusals_total",
		Help: "agentrqd connects refused for naming no account (no X-AgentRQ-User-Id).",
	})
	m.notices = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "agentrq_cluster_notify_total",
		Help: "Notifications of events for accounts owned elsewhere, by kind (event, crud; fence, an instance's own after joining an account) and result: published; applied here, the account's owner (a fence: came back); ignored_not_owner; dropped_self, made here; dropped_fenced, owned here but maybe applied by its previous owner; dropped_duplicate, an id already applied; dropped_overflow, the queue full; dropped_failed, a statement failed or a notification could not be read; oversize, sent through the notice table.",
	}, []string{"kind", "result"})
	for _, kind := range l.NoticeKinds {
		for _, result := range l.NoticeResults {
			m.notices.WithLabelValues(kind, result)
		}
	}
	for _, result := range l.FenceResults {
		m.notices.WithLabelValues(l.FenceKind, result)
	}
	m.heartbeats = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "agentrq_cluster_heartbeats_total",
		Help: "This instance's heartbeats in the database, by result: ok, failed.",
	}, []string{"result"})
	for _, result := range []string{"ok", "failed"} {
		m.heartbeats.WithLabelValues(result)
	}
	m.lockHolder = prometheus.NewGauge(prometheus.GaugeOpts{
		Name: "agentrq_cluster_members_lock_held",
		Help: "1 while this instance holds the members lock and publishes the live list of instances, else 0.",
	})
	m.publishes = prometheus.NewCounter(prometheus.CounterOpts{
		Name: "agentrq_cluster_member_lists_published_total",
		Help: "Live lists of instances this instance published, holding the members lock.",
	})
	m.fences = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "agentrq_cluster_fences_total",
		Help: "Times this instance fenced itself, dropping every account it owned, by reason: not_listed, out of the list in force; heartbeat, its heartbeats failing.",
	}, []string{"reason"})
	for _, reason := range l.FenceReasons {
		m.fences.WithLabelValues(reason)
	}
	m.fencedGauge = prometheus.NewGauge(prometheus.GaugeOpts{
		Name: "agentrq_cluster_fenced",
		Help: "1 while this instance is fenced and serves no account, else 0.",
	})
	m.swepts = prometheus.NewCounter(prometheus.CounterOpts{
		Name: "agentrq_cluster_notify_swept_total",
		Help: "Large notifications' bodies deleted unread after their time.",
	})
	m.connects = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "agentrq_cluster_notify_listener_connects_total",
		Help: "Connections the notification listener made, by result: ok, listening; error. Notifications sent between a lost connection and the next are never applied.",
	}, []string{"result"})
	m.listener = prometheus.NewGauge(prometheus.GaugeOpts{
		Name: "agentrq_cluster_notify_listening",
		Help: "1 while the notification listener is connected and listening, else 0.",
	})
	registerer.MustRegister(m.refusals, m.streamCounts, m.slack, m.releases, m.claims, m.releasedHeld, m.gitSyncJoins, m.labelReads, m.daemonRefusals, m.notices, m.swepts, m.connects, m.listener,
		m.heartbeats, m.lockHolder, m.publishes, m.fences, m.fencedGauge)
	return m
}

// gaugeBool is a gauge's value for a flag.
func gaugeBool(b bool) float64 {
	if b {
		return 1
	}
	return 0
}
