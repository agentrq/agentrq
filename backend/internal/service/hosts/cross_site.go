// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package hosts

import (
	"net/url"
	"slices"
	"strings"
)

// FromAnotherSite reports whether a post to host came from another site's
// page, by its Sec-Fetch-Site and Origin headers. Browsers send the first to
// HTTPS and localhost only. Without it the Origin is compared with host, but
// not where host may be a proxy's name for the server (loopback, or one with
// no dot): refusing there would refuse the server's own page.
func (d Deployment) FromAnotherSite(fetchSite, origin, host string) bool {
	switch {
	case fetchSite == "same-origin", fetchSite == "none", origin == "" && fetchSite == "":
		return false
	case slices.Contains(d.AppOrigins(), strings.ToLower(origin)):
		return false
	case fetchSite != "":
		return true
	}
	at := Name(host)
	if isLoopback(at) || !strings.Contains(at, ".") {
		return false
	}
	// A proxy may drop the port from host, so only the names are compared.
	u, err := url.Parse(origin)
	return err != nil || Name(u.Host) != at
}
