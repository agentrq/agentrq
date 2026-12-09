// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Package webhook sends a workspace's events to the endpoints it registers,
// signed as Standard Webhooks signs them. See docs/agents/webhooks.md.
package webhook

// Config is the server's webhooks block. Zero values take the defaults.
type Config struct {
	// AllowPrivateNetworks lets a webhook reach private addresses, and plain
	// http: for a server whose receivers are on its own network. Off, a URL
	// must be https to a public address. Loopback is refused either way.
	AllowPrivateNetworks bool `yaml:"allowPrivateNetworks"`
}

// Settings is a Config checked and parsed.
type Settings struct {
	AllowPrivateNetworks bool
}

// Settings is the config as the controller takes it.
func (c Config) Settings() Settings {
	return Settings{AllowPrivateNetworks: c.AllowPrivateNetworks}
}
