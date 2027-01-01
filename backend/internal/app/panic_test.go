// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gofiber/fiber/v3"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/handler/api/middleware/clientip"
	"github.com/agentrq/agentrq/backend/internal/service/clusterauth"
	"github.com/agentrq/agentrq/backend/internal/service/eventbus"

	"github.com/agentrq/agentrq/backend/internal/service/recovery/recoverytest"
)

// Each of these panics, having nothing to work with: without its recover the
// test binary ends.
func TestAPanicInASweepOrAnEventIsRecovered(t *testing.T) {
	ctx := context.Background()
	recoverytest.Want(t, "sweeping machine sessions", func() { sweepMachines(ctx, nil) })
	recoverytest.Want(t, "pano: deleting expired docs", func() { sweepPano(ctx, nil) })
	recoverytest.Want(t, "[addon] reading an event", func() {
		if _, ok := (&addOnServices{}).readEvent(ctx, entity.CRUDEvent{ResourceType: entity.ResourcePano}); ok {
			t.Error("an event half read was passed on")
		}
	})
}

// The internal listener is fasthttp, which recovers nothing of its own.
func TestAPanicInAnInternalCallFailsThatCall(t *testing.T) {
	clients, _ := clientip.New("", "")
	n, err := newClusterNode(clusterBlock("127.0.0.1:0"), clients, clusterHeld{}, newClusterMetrics(nil), nil, eventbus.New(), unreachableStore)
	if err != nil {
		t.Fatal(err)
	}
	defer n.listener.Close()
	n.internal.Get("/boom", func(fiber.Ctx) error { panic("boom") })
	recoverytest.Want(t, "cluster: an internal request", func() {
		req := httptest.NewRequest(http.MethodGet, "/boom", nil)
		signer := clusterauth.New(clusterauth.Params{Secret: testClusterSecret, From: "proxy:rp-0"})
		req.Header = signer.Sign(context.Background(), http.MethodGet, "/boom", "", nil)
		res, err := n.internal.Test(req)
		if err != nil || res.StatusCode != http.StatusInternalServerError {
			t.Errorf("answer = %v, %v", res, err)
		}
	})
}
