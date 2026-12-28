// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"fmt"
	"net/url"
	"slices"
	"strings"

	"github.com/agentrq/agentrq/backend/internal/service/hosts"
	"gopkg.in/yaml.v3"
)

// RedirectDomains is the auth.allowedRedirectDomains setting: the other hosts
// a sign-in may return to through redirect_url. The yaml takes a list; the
// env var, which can only be a string, takes the same names comma separated.
type RedirectDomains []string

func (d *RedirectDomains) UnmarshalYAML(n *yaml.Node) error {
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
	*d = (*d)[:0]
	for _, name := range names {
		if name = strings.TrimSpace(name); name != "" {
			*d = append(*d, name)
		}
	}
	return nil
}

// withOwnHosts adds the server's own hosts to domains: an MCP client's
// sign-in returns to the MCP host it started on.
func withOwnHosts(domains []string, d hosts.Deployment) []string {
	out := slices.Clone(domains)
	for _, h := range d.OwnHosts() {
		if !slices.Contains(out, h) {
			out = append(out, h)
		}
	}
	return out
}

// CheckRedirectDomains refuses what New would: a name in domains, or a host of
// d's own, that is not a bare host. A bad app.domain shows as one of those.
func CheckRedirectDomains(domains []string, d hosts.Deployment) error {
	_, err := redirectHosts(withOwnHosts(domains, d))
	return err
}

// redirectHosts checks each name is a bare host, optionally with a port, and
// returns them lowercased as a set. A scheme or path is refused rather than
// stripped, so a typo stops startup instead of allowing something unintended.
func redirectHosts(domains []string) (map[string]struct{}, error) {
	set := make(map[string]struct{}, len(domains))
	for _, d := range domains {
		host := strings.ToLower(d)
		u, err := url.Parse("https://" + host)
		if err != nil || u.Host != host || u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" {
			return nil, fmt.Errorf("auth.allowedRedirectDomains: %q is not a domain name like app.example.com", d)
		}
		set[host] = struct{}{}
	}
	return set, nil
}
