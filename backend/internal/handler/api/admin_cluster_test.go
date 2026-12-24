// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/internal/controller/clusterstatus"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/gofiber/fiber/v3"
)

const errClusterDown err = "the database is down"

func adminClusterApp(st clusterstatus.Controller) (*fiber.App, map[string]string) {
	app := fiber.New()
	h := &handler{rootToken: "s3cret", clusterStatus: st}
	h.registerAdminRoutes(app)
	return app, map[string]string{"Authorization": "Bearer " + h.adminToken(entity.AdminSession{ID: entity.SuperAdminID}, time.Now().Add(time.Minute))}
}

// Off, the route is absent: not found, even to an admin.
func TestAdminClusterIsNotFoundWhenOff(t *testing.T) {
	app, auth := adminClusterApp(nil)
	if status, body := hookRequest(t, app, http.MethodGet, "/admin/v1/cluster", nil, auth); status != http.StatusNotFound {
		t.Fatalf("off = %d %s", status, body)
	}
}

// On, it needs the admin session, and answers the status.
func TestAdminClusterAnswersTheStatus(t *testing.T) {
	at := time.Date(2026, 12, 15, 17, 0, 0, 0, time.UTC)
	read := func(context.Context) (entity.ClusterInstances, error) {
		return entity.ClusterInstances{Now: at, Instances: []entity.ClusterInstance{{ID: "x1", UpstreamAddr: "10.0.0.1:8080", StartedAt: at, LastSeen: at}}}, nil
	}
	app, auth := adminClusterApp(clusterstatus.New(clusterstatus.Params{
		Self:      entity.ClusterSelf{InstanceID: "x1", UpstreamAddr: "10.0.0.1:8080", InternalAddr: "10.0.0.1:9090", StartedAt: at},
		Instances: read, SecretSet: true, TrustedProxies: "10.0.0.9",
	}))
	if status, _ := hookRequest(t, app, http.MethodGet, "/admin/v1/cluster", nil, nil); status != http.StatusUnauthorized {
		t.Errorf("no session = %d", status)
	}
	status, body := hookRequest(t, app, http.MethodGet, "/admin/v1/cluster", nil, auth)
	want := `{"self":{"instanceId":"x1","upstreamAddr":"10.0.0.1:8080","internalAddr":"10.0.0.1:9090","startedAt":"2026-12-15T17:00:00Z","node":null},` +
		`"now":"2026-12-15T17:00:00Z","instances":[{"id":"x1","upstreamAddr":"10.0.0.1:8080","startedAt":"2026-12-15T17:00:00Z","lastSeen":"2026-12-15T17:00:00Z","draining":false,"self":true}],` +
		`"settings":{"secretSet":true,"secretPreviousSet":false,"trustedProxies":["10.0.0.9"],"stores":[]}}`
	if status != http.StatusOK || body != want {
		t.Fatalf("status = %d\n got %s\nwant %s", status, body, want)
	}
}

// A failed read is a 503 that says what failed.
func TestAdminClusterFailsWithTheRead(t *testing.T) {
	read := func(context.Context) (entity.ClusterInstances, error) {
		return entity.ClusterInstances{}, errClusterDown
	}
	app, auth := adminClusterApp(clusterstatus.New(clusterstatus.Params{Instances: read}))
	status, body := hookRequest(t, app, http.MethodGet, "/admin/v1/cluster", nil, auth)
	if want := `{"error":{"message":"` + _clusterUnread + `","code":503}}`; status != http.StatusServiceUnavailable || body != want {
		t.Fatalf("failed read = %d %s", status, body)
	}
}
