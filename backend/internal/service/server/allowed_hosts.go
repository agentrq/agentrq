// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package server

import (
	"fmt"
	"net/url"
	"strings"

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

// hostMatcher answers whether a host is one of the allowed hosts: exact
// names in a set, and each wildcard as the suffix it matches.
type hostMatcher struct {
	exact    map[string]struct{}
	suffixes []string
}

// newHostMatcher checks each name is a bare host or a *. wildcard of one
// with at least two labels.
// A port, scheme or path is refused rather than stripped, so a typo stops
// startup instead of allowing something unintended: the host check
// compares hosts with their port removed.
func newHostMatcher(hosts []string) (hostMatcher, error) {
	m := hostMatcher{exact: make(map[string]struct{}, len(hosts))}
	for _, h := range hosts {
		name := strings.ToLower(h)
		wildcard := strings.HasPrefix(name, "*.")
		bare := strings.TrimPrefix(name, "*.")
		u, err := url.Parse("https://" + bare)
		// A wildcard needs two labels after it: *.com would allow every
		// host under a public suffix.
		if err != nil || bare == "" || u.Host != bare || strings.ContainsAny(bare, "*:") || wildcard && !strings.Contains(bare, ".") {
			return hostMatcher{}, fmt.Errorf("app.allowedHosts: %q is not a host name like agentrq.example.com or *.example.com", h)
		}
		if wildcard {
			m.suffixes = append(m.suffixes, "."+bare)
		} else {
			m.exact[bare] = struct{}{}
		}
	}
	return m, nil
}

// CheckAllowedHosts refuses an app.allowedHosts New would refuse.
func CheckAllowedHosts(hosts []string) error {
	_, err := newHostMatcher(hosts)
	return err
}

// match reports whether host, lowercased and without its port, is allowed.
func (m hostMatcher) match(host string) bool {
	if _, ok := m.exact[host]; ok {
		return true
	}
	for _, s := range m.suffixes {
		if strings.HasSuffix(host, s) {
			return true
		}
	}
	return false
}
