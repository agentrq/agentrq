// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"context"
	"time"

	"github.com/agentrq/agentrq/backend/internal/controller/telemetry"
	"github.com/agentrq/agentrq/backend/internal/repository/dbconn"
	"github.com/agentrq/agentrq/backend/internal/service/pubsub"
	"github.com/prometheus/client_golang/prometheus"
	zlog "github.com/rs/zerolog/log"
)

// TelemetryConfig turns each place recorded actions go on or off.
type TelemetryConfig struct {
	// Database stores them, for the stats pages.
	Database bool `yaml:"database"`
	// Prometheus counts them on /metrics, when prometheus is enabled.
	Prometheus bool `yaml:"prometheus"`
}

// telemetryParams is the telemetry controller cfg asks for. registerer is nil
// when prometheus is off; addOnTools are the labels of the add-ons' tools.
func telemetryParams(cfg TelemetryConfig, db dbconn.DBConn, ps pubsub.Service, registerer prometheus.Registerer, addOnTools map[string]string) telemetry.Params {
	p := telemetry.Params{
		DB:          db,
		PubSub:      ps,
		BatchSize:   1000,
		Interval:    5 * time.Second,
		SkipStorage: !cfg.Database,
		// Each add-on linked, on or not: its series are primed at 0.
		AddOnActions: addOnTelemetry(),
		AddOnTools:   addOnTools,
	}
	if cfg.Prometheus {
		p.Registerer = registerer
	}
	return p
}

// startTelemetry starts the telemetry controller; the server runs without it
// when it fails to.
func startTelemetry(ctx context.Context, c telemetry.Controller) {
	if err := c.Start(ctx); err != nil {
		zlog.Error().Err(err).Msg("failed to start telemetry controller")
	}
}
