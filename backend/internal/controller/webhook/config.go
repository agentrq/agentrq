// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Package webhook sends a workspace's events to the endpoints it registers,
// signed as Standard Webhooks signs them. See docs/agents/webhooks.md.
package webhook

import (
	"fmt"
	"time"

	"github.com/agentrq/agentrq/backend/internal/service/cleanup"
)

const (
	defaultDeliveryRetention = 14 * 24 * time.Hour
	// A delivery is retried for about 18 hours; a shorter retention would
	// delete one still being retried.
	minDeliveryRetention = 24 * time.Hour
)

// Config is the server's webhooks block. Zero values take the defaults.
type Config struct {
	// AllowPrivateNetworks lets a webhook reach private addresses, and plain
	// http: for a server whose receivers are on its own network. Off, a URL
	// must be https to a public address. Loopback is refused either way.
	AllowPrivateNetworks bool `yaml:"allowPrivateNetworks"`
	// DeliveryRetention is how long a delivery stays in a webhook's log.
	DeliveryRetention string `yaml:"deliveryRetention"`
}

// Settings is a Config checked and parsed.
type Settings struct {
	AllowPrivateNetworks bool
	DeliveryRetention    time.Duration
}

// Settings checks the config, refusing a value the server could not honour
// rather than quietly using another.
func (c Config) Settings() (Settings, error) {
	s := Settings{AllowPrivateNetworks: c.AllowPrivateNetworks, DeliveryRetention: defaultDeliveryRetention}
	if c.DeliveryRetention != "" {
		d, err := cleanup.ParseDuration(c.DeliveryRetention)
		if err != nil {
			return Settings{}, fmt.Errorf("webhooks.deliveryRetention: %w", err)
		}
		if d < minDeliveryRetention {
			return Settings{}, fmt.Errorf("webhooks.deliveryRetention: %q must be at least 1d", c.DeliveryRetention)
		}
		s.DeliveryRetention = d
	}
	return s, nil
}
