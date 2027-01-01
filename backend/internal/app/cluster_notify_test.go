// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/internal/controller/acpv1"
	"github.com/agentrq/agentrq/backend/internal/controller/mcp"
	"github.com/agentrq/agentrq/backend/internal/service/eventbus"
	"github.com/mustafaturan/monoflake"
	"github.com/prometheus/client_golang/prometheus"
)

const testEventAccount = int64(482467435371298817)

// newNotifyNode is a cluster node named id on bus and store, its metrics in
// a registry of its own; it is stopped when the test ends, started or not.
func newNotifyNode(t *testing.T, id string, bus *eventbus.Bus, store notifyStore) *clusterNode {
	t.Helper()
	block := clusterBlock("127.0.0.1:0")
	block.InstanceID = id
	held := clusterHeld{acp: acpv1.NewHub(), mcp: mcp.NewManager(func(int64, string) *mcp.WorkspaceServer { return &mcp.WorkspaceServer{} })}
	n, err := newClusterNode(block, testClients(t), held, newClusterMetrics(prometheus.NewRegistry()), nil, bus, store)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		n.notify.Stop()
		_ = n.listener.Close()
	})
	return n
}

func waitUntil(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); !ok(); {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// The add-on host's gates: off, only pages open here count; in cluster
// mode an account owned elsewhere counts as listening, and so does the
// cluster as a whole.
func TestAddOnGatesInClusterMode(t *testing.T) {
	offBus := eventbus.New()
	off := &addOnServices{bus: offBus}
	if off.listening(testEventAccount) || off.anyListening() {
		t.Error("off: listening with no page open")
	}
	user := monoflake.ID(testEventAccount).String()
	ch := offBus.Subscribe(0, user, user)
	defer offBus.Unsubscribe(0, user, ch)
	if !off.listening(testEventAccount) || !off.anyListening() {
		t.Error("off: a page open here is not listening")
	}

	onBus := eventbus.New()
	n := newNotifyNode(t, "agentrq-0", onBus, unreachableStore)
	on := &addOnServices{bus: onBus}
	if !on.listening(testEventAccount) || !on.anyListening() {
		t.Error("on: an account owned elsewhere is not listening")
	}
	n.owned.Record(testEventAccount)
	if on.listening(testEventAccount) {
		t.Error("on: an owned account with no page open is listening")
	}
	if n.notify.Elsewhere("!") {
		t.Error("a user that is no account id is elsewhere")
	}
}
