// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package hosts

// ErrBaseURLRegion is an app.baseUrl at another region's host: sign-ins
// would come back to that server.
const ErrBaseURLRegion err = "is another region's address: set this region's own, or leave it empty"

// ErrMCPHostName is an mcp.host that is not a bare host name.
const ErrMCPHostName err = "is not a host name like agentrq.example.com: give it with no scheme, port or path"

// ErrMCPHostRegion is an mcp.host set in a region: the MCP host of every
// region is under the domain, which one name can't be.
const ErrMCPHostRegion err = "can't be set in a region: unset AGENTRQ_REGION, or leave mcp.host empty"

// ErrMCPHostBasePath is an mcp.host sharing the web app's host under a base
// path: OAuth clients look for the MCP servers' metadata at the host's root,
// which the proxy in front doesn't hand this server.
const ErrMCPHostBasePath err = "is the web app's host, served under a base path, where MCP clients can't find the sign-in: give MCP a host of its own, or serve the web app with no base path"

// ErrMCPHostNoCookieDomain is an MCP host of its own on a domain a cookie
// can't name, such as localhost or an address: the sign-in on the web app
// would never reach the MCP host's consent page.
const ErrMCPHostNoCookieDomain err = "needs a domain a sign-in cookie can name, not localhost or an address: set app.domain, or give mcp.host the web app's host"

// ErrMCPHostOutsideDomain is an MCP host of its own while it or the web app's
// host is outside the domain: the sign-in cookie, set for the domain, would
// never reach the MCP host's consent page.
const ErrMCPHostOutsideDomain err = "must both be under app.domain, for a sign-in on the web app to reach the MCP host: the domain is"

type err string

func (e err) Error() string { return string(e) }
