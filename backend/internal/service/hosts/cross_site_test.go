// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package hosts

import "testing"

func TestFromAnotherSite(t *testing.T) {
	d := Deployment{Domain: "example.com", BaseURL: "https://app.example.com"}
	for _, tc := range []struct {
		name, fetchSite, origin, host string
		want                          bool
	}{
		{"the server's page", "same-origin", "https://app.example.com", "app.example.com", false},
		{"typed by the person", "none", "", "app.example.com", false},
		{"a script", "", "", "app.example.com", false},
		{"another site", "cross-site", "https://evil.test", "app.example.com", true},
		{"another site, no origin", "cross-site", "", "app.example.com", true},
		{"another subdomain", "same-site", "https://blog.example.com", "app.example.com", true},
		{"the server's page, at a host a proxy rewrote", "", "https://App.example.com", "10.0.0.5:3000", false},

		// Over plain HTTP there is no Sec-Fetch-Site.
		{"plain HTTP, the server's page", "", "http://192.168.1.10:3000", "192.168.1.10:3000", false},
		{"plain HTTP, a proxy that drops the port", "", "http://192.168.1.10:3000", "192.168.1.10", false},
		{"plain HTTP, a proxy that names its upstream", "", "http://192.168.1.10", "127.0.0.1:3000", false},
		{"plain HTTP, a proxy that names its container", "", "http://192.168.1.10", "agentrq:3000", false},
		{"plain HTTP, another site", "", "http://evil.test", "192.168.1.10:3000", true},
		{"plain HTTP, a sandboxed page", "", "null", "192.168.1.10:3000", true},
		{"plain HTTP, no origin at all", "", "http://%zz", "192.168.1.10:3000", true},
	} {
		if got := d.FromAnotherSite(tc.fetchSite, tc.origin, tc.host); got != tc.want {
			t.Errorf("%s: %v, want %v", tc.name, got, tc.want)
		}
	}
}
