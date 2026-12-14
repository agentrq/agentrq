// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Package clusterconnections counts the agent streams open on every
// instance, in cluster mode, through the cluster proxy's fan-out.
package clusterconnections

import (
	"context"
	"errors"
	"time"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	mapper "github.com/agentrq/agentrq/backend/internal/mapper/api"
	"github.com/agentrq/agentrq/backend/internal/service/clusterclient"
	zlog "github.com/rs/zerolog/log"
)

// FanoutPath is the proxy's route that asks every instance for its counts.
const FanoutPath = "/internal/v1/fanout/connections"

// The results a fan-out is counted under.
const (
	ResultOK        = "ok"        // every instance answered
	ResultPartial   = "partial"   // the proxy answered, naming missing instances
	ResultRefused   = "refused"   // the proxy answered outside 2xx
	ResultInvalid   = "invalid"   // the proxy's answer could not be read
	ResultTransport = "transport" // no answer from the proxy
)

// Controller counts across the cluster.
type Controller interface {
	Count(ctx context.Context) entity.ClusterConnections
}

// Params sets up a Controller.
type Params struct {
	InstanceID string
	Proxy      clusterclient.Service
	// Local is this instance's own count, given when the proxy fails.
	Local func() map[string]int
	// Observe, if set, is told of every fan-out: its result and how long it
	// took.
	Observe func(result string, took time.Duration)
}

type controller struct {
	p Params
}

// New returns the Controller of p.
func New(p Params) Controller {
	if p.Observe == nil {
		p.Observe = func(string, time.Duration) {}
	}
	return &controller{p: p}
}

// Count never fails: if the proxy does not answer, or answers what cannot be
// read, it is this instance's own count, marked partial.
func (c *controller) Count(ctx context.Context) entity.ClusterConnections {
	start := time.Now()
	res, err := c.p.Proxy.Get(ctx, FanoutPath)
	var counts *entity.ClusterConnections
	result := ResultTransport
	switch {
	case errors.As(err, new(*clusterclient.StatusError)):
		result = ResultRefused
	case err != nil:
	default:
		if counts = mapper.FromClusterFanoutHTTPResponseToClusterConnectionsEntity(res.Body); counts == nil {
			result = ResultInvalid
		} else if counts.Partial {
			result = ResultPartial
		} else {
			result = ResultOK
		}
	}
	c.p.Observe(result, time.Since(start))
	if counts == nil {
		zlog.Warn().Err(err).Str("result", result).Msg("[cluster] the connection fan-out failed: counting this instance only")
		return entity.ClusterConnections{ByUser: c.p.Local(), Instances: []string{c.p.InstanceID}, Missing: []string{}, Partial: true}
	}
	return *counts
}
