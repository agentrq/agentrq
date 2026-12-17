// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package server

import (
	"strings"

	"github.com/agentrq/agentrq/backend/internal/service/hosts"
	"gopkg.in/yaml.v3"
)

// AllowedHosts is the app.allowedHosts setting: other hosts the web app is
// served at, like the domain. A name starting with *. allows every subdomain
// of the rest. The yaml takes a list; the env var, which can only be a
// string, takes the same names comma separated.
type AllowedHosts []string

func (h *AllowedHosts) UnmarshalYAML(n *yaml.Node) error {
	var names []string
	if n.Kind == yaml.SequenceNode {
		if err := n.Decode(&names); err != nil {
			return err
		}
	} else {
		var s string
		if err := n.Decode(&s); err != nil {
			return err
		}
		names = strings.Split(s, ",")
	}
	*h = (*h)[:0]
	for _, name := range names {
		if name = strings.TrimSpace(name); name != "" {
			*h = append(*h, name)
		}
	}
	return nil
}

// CheckAllowedHosts refuses an app.allowedHosts New would refuse.
func CheckAllowedHosts(names []string) error {
	_, err := hosts.New(hosts.Config{AllowedHosts: names})
	return err
}
