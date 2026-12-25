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
// HTTPS and localhost only. Without it the Origin is compared with host, where
// host is one the web app is browsed at: any other, and localhost, may be a
// proxy's name for the server, and refusing there would refuse its own page.
func (d Deployment) FromAnotherSite(fetchSite, origin, host string) bool {
	own := d.AppOrigins()
	switch {
	case fetchSite == "same-origin", fetchSite == "none", origin == "" && fetchSite == "":
		return false
	case slices.Contains(own, strings.ToLower(origin)):
		return false
	case fetchSite != "":
		return true
	}
	// A proxy may drop the port from host, so only the names are compared.
	at := nameIn("http://" + host)
	return !isLoopback(at) && nameIn(origin) != at &&
		slices.ContainsFunc(own, func(o string) bool { return nameIn(o) == at })
}

// nameIn is the host name in origin, in lower case; none in "null".
func nameIn(origin string) string {
	_, host, _ := strings.Cut(origin, "://")
	return strings.ToLower((&url.URL{Host: host}).Hostname())
}
