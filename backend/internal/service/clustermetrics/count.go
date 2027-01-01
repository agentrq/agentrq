// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package clustermetrics

import (
	"slices"

	"github.com/prometheus/client_golang/prometheus"
)

// The steps a Slack request is counted at: the cluster proxy's lookup of
// its account, and its check on the owner.
const (
	SlackLookup = "lookup"
	SlackOwner  = "owner"
)

// NodeLease exports the node number this instance holds, its failed renewals
// and whether the lease is lapsed, each read at every scrape.
func (m *Metrics) NodeLease(node, failures, lapsed func() float64) {
	if m.registerer == nil {
		return
	}
	m.registerer.MustRegister(
		prometheus.NewGaugeFunc(prometheus.GaugeOpts{
			Name: "agentrq_cluster_node",
			Help: "The idgen node number this instance holds in the database, leased or configured.",
		}, node),
		prometheus.NewCounterFunc(prometheus.CounterOpts{
			Name: "agentrq_cluster_node_lease_renewals_failed_total",
			Help: "Renewals of this instance's node lease that failed. They are retried every 3 s; failing for 25 s lapses the lease, failing for 10 minutes, or finding the number held by another instance, exits the instance.",
		}, failures),
		prometheus.NewGaugeFunc(prometheus.GaugeOpts{
			Name: "agentrq_cluster_node_lease_lapsed",
			Help: "1 while this instance's node lease could have expired: it then mints no id, leaves the database alone and answers requests 503.",
		}, lapsed),
	)
}

// OwnedSize exports the owned set's size, read at each scrape.
func (m *Metrics) OwnedSize(size func() int) {
	if m.registerer == nil {
		return
	}
	m.registerer.MustRegister(prometheus.NewGaugeFunc(prometheus.GaugeOpts{
		Name: "agentrq_cluster_owned_accounts",
		Help: "Accounts the cluster proxy sends to this instance.",
	}, func() float64 { return float64(size()) }))
}

// Notice counts a notification by kind and result.
func (m *Metrics) Notice(kind, result string) {
	if m.notices != nil {
		m.notices.WithLabelValues(kind, result).Inc()
	}
}

// Swept counts large notifications' bodies deleted unread.
func (m *Metrics) Swept(rows int64) {
	if m.swepts != nil {
		m.swepts.Add(float64(rows))
	}
}

// ListenerConnect counts a connection the notification listener made.
func (m *Metrics) ListenerConnect(ok bool) {
	if m.connects != nil {
		result := "error"
		if ok {
			result = "ok"
		}
		m.connects.WithLabelValues(result).Inc()
	}
}

// Listening says whether the notification listener listens.
func (m *Metrics) Listening(on bool) {
	if m.listener != nil {
		m.listener.Set(gaugeBool(on))
	}
}

// Heartbeat counts one of this instance's heartbeats.
func (m *Metrics) Heartbeat(ok bool) {
	if m.heartbeats == nil {
		return
	}
	result := "ok"
	if !ok {
		result = "failed"
	}
	m.heartbeats.WithLabelValues(result).Inc()
}

// LockHeld says whether this instance holds the members lock.
func (m *Metrics) LockHeld(held bool) {
	if m.lockHolder != nil {
		m.lockHolder.Set(gaugeBool(held))
	}
}

// Published counts a live list this instance published.
func (m *Metrics) Published() {
	if m.publishes != nil {
		m.publishes.Inc()
	}
}

// Fence counts a fence, and says the instance is fenced.
func (m *Metrics) Fence(reason string) {
	if m.fences != nil {
		m.fences.WithLabelValues(reason).Inc()
	}
	m.FencedNow(true)
}

// FencedNow says whether the instance is fenced.
func (m *Metrics) FencedNow(fenced bool) {
	if m.fencedGauge != nil {
		m.fencedGauge.Set(gaugeBool(fenced))
	}
}

// ClaimedAway counts an account another instance claimed before the
// cluster proxy released it here.
func (m *Metrics) ClaimedAway() {
	if m.claims != nil {
		m.claims.Inc()
	}
}

// Released counts a release and what it ended.
func (m *Metrics) Released(links, servers int) {
	if m.releases != nil {
		m.releases.Inc()
		m.releasedHeld.WithLabelValues("acp_link").Add(float64(links))
		m.releasedHeld.WithLabelValues("mcp_server").Add(float64(servers))
	}
}

// GitSyncJoin counts an account that joined the owned set, checked for a
// failed git sync push, by result.
func (m *Metrics) GitSyncJoin(result string) {
	if m.gitSyncJoins != nil {
		m.gitSyncJoins.WithLabelValues(result).Inc()
	}
}

// HookLabelReads is the hooks controller's OnLabelRead: nil with cluster
// mode off, where m is nil and a label not kept stays "unknown" and reads
// nothing.
func (m *Metrics) HookLabelReads() func(result string) {
	if m == nil {
		return nil
	}
	return func(result string) {
		if m.labelReads != nil {
			m.labelReads.WithLabelValues(result).Inc()
		}
	}
}

// DaemonRefused counts an agentrqd connect refused for naming no account.
func (m *Metrics) DaemonRefused() {
	if m.daemonRefusals != nil {
		m.daemonRefusals.Inc()
	}
}

// Refused counts an internal call refused, by reason.
func (m *Metrics) Refused(reason string) {
	if m.refusals != nil {
		m.refusals.WithLabelValues(reason).Inc()
	}
}

// SlackStep counts Slack requests at step, by path and result. A path the
// public routes do not serve is counted as other.
func (m *Metrics) SlackStep(step string) func(path, result string) {
	return func(path, result string) {
		if m.slack == nil {
			return
		}
		if !slices.Contains(m.slackPaths, path) {
			path = "other"
		}
		m.slack.WithLabelValues(path, step, result).Inc()
	}
}
