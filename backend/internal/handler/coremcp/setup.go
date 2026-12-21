// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package coremcp

import (
	"encoding/json"
	"net/http"

	"github.com/agentrq/agentrq/backend/internal/handler/mcppage"
	"github.com/agentrq/agentrq/backend/internal/service/config"
)

// manifestPath is where MCP discovery looks for the server's manifest.
const manifestPath = "/.well-known/mcp.json"

type (
	// manifest is the MCP Registry server.json, as at the repository root,
	// with this release and the remote this server answers on.
	manifest struct {
		Schema      string           `json:"$schema"`
		Name        string           `json:"name"`
		Title       string           `json:"title"`
		Description string           `json:"description"`
		WebsiteURL  string           `json:"websiteUrl"`
		Repository  manifestRepo     `json:"repository"`
		Icons       []manifestIcon   `json:"icons"`
		Version     string           `json:"version"`
		Remotes     []manifestRemote `json:"remotes"`
	}

	manifestRepo struct {
		URL    string `json:"url"`
		Source string `json:"source"`
	}

	manifestIcon struct {
		Src      string   `json:"src"`
		MIMEType string   `json:"mimeType"`
		Sizes    []string `json:"sizes"`
	}

	manifestRemote struct {
		Type string `json:"type"`
		URL  string `json:"url"`
	}

	// toolSummary is a tool as the setup page lists it.
	toolSummary struct {
		Name    string
		Summary string
	}
)

// setupTools are the tools the setup page lists, in registration order.
var setupTools = []toolSummary{
	{"workspace", "List, create, update and fork the account's workspaces."},
	{"task", "Read, create and manage the tasks of every workspace."},
	{"memory", "Read a workspace's memory."},
	{"skills", "Search and read the account's skills."},
	{"events", "Define events and the triggers that create tasks when they fire."},
	{"workflows", "Build workflows out of events and the workspaces they hand off to."},
	{"machines", "Enrol machines running agentrqd and launch or stop their agents."},
	{"pano", "Read and write the account's shared markdown docs."},
	{"help", "How to call the tools above."},
}

// serverManifest is the server's MCP Registry manifest (server.json) naming
// endpoint as its streamable HTTP remote.
func serverManifest(endpoint string) []byte {
	b, _ := json.MarshalIndent(manifest{
		Schema:      "https://static.modelcontextprotocol.io/schemas/2025-12-11/server.schema.json",
		Name:        "io.github.agentrq/agentrq",
		Title:       serverTitle,
		Description: serverDescription,
		WebsiteURL:  serverWebsiteURL,
		Repository:  manifestRepo{URL: "https://github.com/agentrq/agentrq", Source: "github"},
		Icons:       []manifestIcon{{Src: "https://agentrq.com/agentrq.png", MIMEType: "image/png", Sizes: []string{"512x512"}}},
		Version:     config.Release(),
		Remotes:     []manifestRemote{{Type: "streamable-http", URL: endpoint}},
	}, "", "  ")
	// Plain strings only, so it cannot fail.
	return append(b, '\n')
}

// openAIChallengePath is where OpenAI checks that a plugin's submitter
// controls the MCP server's domain.
const openAIChallengePath = "/.well-known/openai-apps-challenge"

// openAIChallengeHandler answers with the token OpenAI issued for the
// submission, exactly as given, or 404 when none is set.
func openAIChallengeHandler(token string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if token == "" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = w.Write([]byte(token))
	})
}

// manifestHandler answers with the manifest, which names endpoint on every
// host, so clients and directories find the server from any of them.
func manifestHandler(endpoint string) http.Handler {
	body := serverManifest(endpoint)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Cache-Control", "public, max-age=3600")
		_, _ = w.Write(body)
	})
}

// wantsSetupPage reports whether r is a person opening the endpoint, at
// /mcp or the host's root, rather than an MCP client.
func wantsSetupPage(r *http.Request) bool {
	return (r.URL.Path == "/mcp" || r.URL.Path == "/") && mcppage.Wants(r)
}

// serveSetupPage tells a person how to add this server, at the URL they
// opened, to their MCP client.
func (h *handler) serveSetupPage(w http.ResponseWriter, r *http.Request) {
	var tools []mcppage.Tool
	for _, t := range setupToolsFor(h.addOns) {
		tools = append(tools, mcppage.Tool(t))
	}
	mcppage.Serve(w, setupTemplate, mcppage.Page{
		Name:     "agentrq",
		Endpoint: h.oauthIdentityFor(r).resource,
		AppURL:   h.baseURL,
		Tools:    tools,
	})
}

var setupTemplate = mcppage.New("setup", `{{define "title"}}AgentRQ MCP server{{end}}
{{- define "description"}}Connect an MCP client to AgentRQ to manage every workspace, task and agent on your account.{{end}}
{{- define "main"}}
  <p class="lead">The account-wide AgentRQ server: one connection lets your AI agent manage every workspace, task, machine and workflow on your account.</p>

  <h2>MCP server URL</h2>
  <p class="url"><code>{{.Endpoint}}</code></p>
  <p>It speaks streamable HTTP. This page is for people: MCP clients connect to the same URL with POST requests.</p>

  <h2>Sign in</h2>
  <p>The server uses OAuth 2.1 with dynamic client registration, so there is no token to copy. Your client opens a browser to sign in to AgentRQ the first time it connects.</p>

{{template "clients" .}}
  <h2>Tools</h2>
  <ul>
  {{- range .Tools}}
    <li><code>{{.Name}}</code>: {{.Summary}}</li>
  {{- end}}
  </ul>

  <h2>More</h2>
  <p><a href="https://agentrq.com">agentrq.com</a> &middot; <a href="https://github.com/agentrq/agentrq">Source and plugins</a></p>
{{end}}`)
