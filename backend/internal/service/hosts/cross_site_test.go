// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package hosts

import "testing"

func TestFromAnotherSite(t *testing.T) {
	const https, lan, name, v6, local = "https://app.example.com", "http://192.168.1.10:3000", "http://myserver:3000", "http://[2001:db8::1]:3000", "http://localhost:3000"
	for _, tc := range []struct {
		name, base, fetchSite, origin, host string
		want                                bool
	}{
		{"the server's page", https, "same-origin", "https://app.example.com", "app.example.com", false},
		{"typed by the person", https, "none", "", "app.example.com", false},
		{"a script", https, "", "", "app.example.com", false},
		{"another site", https, "cross-site", "https://evil.test", "app.example.com", true},
		{"another site, no origin", https, "cross-site", "", "app.example.com", true},
		{"another subdomain", https, "same-site", "https://blog.example.com", "app.example.com", true},
		{"the server's page, at a host a proxy rewrote", https, "", "https://App.example.com", "10.0.0.5:3000", false},

		// Over plain HTTP there is no Sec-Fetch-Site.
		{"the page, at an address", lan, "", "http://192.168.1.10:3000", "192.168.1.10:3000", false},
		{"the page, by a proxy that drops the port", lan, "", "http://192.168.1.10:8080", "192.168.1.10", false},
		{"the page, by a proxy that names an upstream", lan, "", "http://agentrq.lan", "10.0.0.5:3000", false},
		{"the page, by a proxy that names localhost", local, "", "http://192.168.1.10", "localhost:3000", false},
		{"the page, at an IPv6 address", v6, "", "http://[2001:DB8::1]:8080", "[2001:db8::1]:3000", false},
		{"another site, of an address", lan, "", "http://evil.test", "192.168.1.10:3000", true},
		{"another site, of a name with no dot", name, "", "http://evil.test", "MyServer:3000", true},
		{"another site, of an IPv6 address", v6, "", "http://[2001:db8::2]:3000", "[2001:db8::1]:3000", true},
		{"a sandboxed page", lan, "", "null", "192.168.1.10:3000", true},
	} {
		if got := (Deployment{BaseURL: tc.base}).FromAnotherSite(tc.fetchSite, tc.origin, tc.host); got != tc.want {
			t.Errorf("%s: %v, want %v", tc.name, got, tc.want)
		}
	}
}
