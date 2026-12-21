// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"net/http"

	"github.com/agentrq/agentrq/backend/internal/handler/mcppage"
)

// staticServerName is the server's name in the setup the page shows, as
// agentrqd writes it into .mcp.json: "agentrq" is the account-wide server.
const staticServerName = "agentrq-workspace"

// serveStaticPage tells a person who opened staticPath in a browser what the
// URL is and how to connect a workspace to it.
func (h *handler) serveStaticPage(w http.ResponseWriter, r *http.Request) {
	mcppage.Serve(w, staticPageTemplate, mcppage.Page{Name: staticServerName, Endpoint: h.staticIdentity(r).resource, AppURL: h.baseURL})
}

var staticPageTemplate = mcppage.New("workspace", `{{define "title"}}AgentRQ workspace MCP server{{end}}
{{- define "description"}}The one MCP URL for every AgentRQ workspace: connect an agent to a workspace's tasks, memory and skills.{{end}}
{{- define "main"}}
  <p class="lead">One MCP URL for every AgentRQ workspace. The token or your sign-in says which workspace a connection works in, so its agent gets that workspace's tasks, memory and skills.</p>

  <h2>MCP server URL</h2>
  <p class="url"><code>{{.Endpoint}}</code></p>
  <p>It speaks streamable HTTP. This page is for people: MCP clients connect to the same URL with POST requests.</p>

  <h2>Connect a workspace</h2>
  <ol>
    <li>Copy the setup from the workspace's page in {{if .AppURL}}<a href="{{.AppURL}}">AgentRQ</a>{{else}}AgentRQ{{end}}: it carries that workspace's token.</li>
    <li>Or add the URL above to your MCP client and sign in. AgentRQ then asks which workspace to connect.</li>
  </ol>
{{template "clients" .}}

  <h2>More</h2>
  <p>{{if .AppURL}}<a href="{{.AppURL}}">Open AgentRQ</a> &middot; {{end}}<a href="https://agentrq.com/docs">Docs</a> &middot; <a href="https://github.com/agentrq/agentrq">Source and plugins</a></p>
{{end}}`)
