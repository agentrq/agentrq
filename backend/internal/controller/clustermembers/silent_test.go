// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package clustermembers

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"
)

// Silent, an instance sends no heartbeat and counts none, and lets go of the
// members lock it held rather than publish.
func TestASilentMemberNeitherBeatsNorLeads(t *testing.T) {
	m := newFakeMetrics()
	ms := &membership{metrics: m, silent: func() bool { return true }}
	if err := ms.beat(context.Background()); !errors.Is(err, ErrSilent) {
		t.Errorf("beat = %v", err)
	}
	if ok, failed := m.heartbeats(); ok != 0 || failed != 0 {
		t.Errorf("%d beats, %d failed counted", ok, failed)
	}
	// With no lock, and no repository to take one from.
	ms.lead(context.Background())
}

// Lapsed, the leader lets go, another takes the lead, and the list leaves it
// out; held again, it beats and is listed.
func TestPGASilentLeaderIsLeftOutAndComesBack(t *testing.T) {
	dsn := freshPostgres(t)
	var silent atomic.Bool
	a := newMember(t, dsn, "a", fastMembers)
	a.silent = silent.Load
	a.Start()
	t.Cleanup(a.halt)
	waitFor(t, "a leads", a.holding.Load)
	b := startMember(t, dsn, "b", fastMembers)
	listed := func(id string) bool {
		list, err := b.Instances(context.Background())
		if err != nil {
			return false
		}
		for _, in := range list.Instances {
			if in.ID == id {
				return true
			}
		}
		return false
	}
	waitFor(t, "both are listed", func() bool { return listed("a") && listed("b") })

	silent.Store(true)
	beats, failed := a.metrics.heartbeats()
	waitFor(t, "b leads and a is left out", func() bool { return b.holding.Load() && !a.holding.Load() && !listed("a") })
	waitFor(t, "a fences", a.metrics.fencedGauge)
	time.Sleep(2 * fastMembers.Tick)
	// One beat may have been on its way.
	if ok, bad := a.metrics.heartbeats(); ok > beats+1 || bad != failed {
		t.Errorf("%d beats and %d failures while silent", ok-beats, bad-failed)
	}

	silent.Store(false)
	waitFor(t, "a is listed and serves", func() bool { return listed("a") && !a.metrics.fencedGauge() })
}
