// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Package mcppage serves the page a person sees on opening an MCP server's
// URL in a browser. Both MCP servers use it, so they decide alike who gets the
// page and show it alike.
package mcppage

import (
	"encoding/json"
	"html/template"
	"net/http"
	"strings"
)

type (
	// Tool is a tool as a page lists it.
	Tool struct {
		Name    string
		Summary string
	}

	// Page is what a page shows.
	Page struct {
		// Name is the server's name in every client's config.
		Name string
		// Endpoint is the MCP URL the browser opened, on the host it opened.
		Endpoint string
		// AppURL is the app's origin; empty on a server that has none.
		AppURL string
		// Logo is the app's logo, set by Serve.
		Logo  string
		Tools []Tool
	}

	mcpConfig struct {
		MCPServers map[string]mcpServer `json:"mcpServers"`
	}

	mcpServer struct {
		Type string `json:"type"`
		URL  string `json:"url"`
	}
)

// MCPJSON is an .mcp.json that adds the server, pretty-printed as a client
// writes it, ending with a newline.
func (p Page) MCPJSON() string {
	// Plain strings only, so it cannot fail.
	b, _ := json.MarshalIndent(mcpConfig{MCPServers: map[string]mcpServer{p.Name: {Type: "http", URL: p.Endpoint}}}, "", "  ")
	return string(b) + "\n"
}

// Wants reports whether r is a person or a plain HTTP client opening the
// endpoint, rather than an MCP client: a GET without a token that asks for
// neither JSON nor an event stream. MCP clients always send both in Accept,
// so they still get the 401 that starts their sign-in. The `at` cookie does
// not count as a token, since a signed-in browser sends it.
func Wants(r *http.Request) bool {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		return false
	}
	if r.Header.Get("Authorization") != "" || r.URL.Query().Get("token") != "" {
		return false
	}
	accept := strings.ToLower(strings.Join(r.Header.Values("Accept"), ","))
	return !strings.Contains(accept, "text/event-stream") && !strings.Contains(accept, "application/json")
}

// CSP locks a page down: no scripts, frames or requests, inline styles only,
// and images from imgSrc.
func CSP(imgSrc string) string {
	return "default-src 'none'; style-src 'unsafe-inline'; img-src " + imgSrc + "; base-uri 'none'; form-action 'none'; frame-ancestors 'none'"
}

// New is a page whose body defines "title", "description" and "main", in the
// frame every page shares. "main" may show "clients": how to add .Endpoint,
// as .Name, to each MCP client.
func New(name, body string) *template.Template {
	return template.Must(template.Must(layout.Clone()).New(name).Parse(body))
}

// Serve writes t as the answer to r. The logo is the app's, so the page loads
// nothing from this host.
func Serve(w http.ResponseWriter, t *template.Template, p Page) {
	imgSrc := "'none'"
	if p.AppURL != "" {
		p.Logo, imgSrc = p.AppURL+"/agentrq.png", p.AppURL
	}
	hdr := w.Header()
	hdr.Set("Content-Type", "text/html; charset=utf-8")
	hdr.Set("Content-Security-Policy", CSP(imgSrc))
	hdr.Set("X-Frame-Options", "DENY")
	hdr.Set("X-Content-Type-Options", "nosniff")
	hdr.Set("Referrer-Policy", "no-referrer")
	hdr.Set("Cache-Control", "no-cache")
	// Added: the caller may vary the answer on more, as CORS does on Origin.
	hdr.Add("Vary", "Accept, Authorization")
	// The templates are fixed and the data plain strings, so it cannot fail.
	_ = t.ExecuteTemplate(w, "page", p)
}

var layout = template.Must(template.New("page").Parse(`<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>{{template "title" .}}</title>
<meta name="description" content="{{template "description" .}}">
<style>
:root {
  --page: #fafafa; --card: #ffffff; --border: #e5e7eb; --row: #fafafa; --text: #111827; --muted: #6b7280; --label: #9ca3af;
  color-scheme: light;
}
@media (prefers-color-scheme: dark) {
  :root { --page: #09090b; --card: #18181b; --border: #27272a; --row: #111113; --text: #fafafa; --muted: #a1a1aa; --label: #71717a; color-scheme: dark; }
}
* { box-sizing: border-box; }
html, body { margin: 0; }
body {
  background: var(--page); color: var(--text); padding: 40px 16px;
  font-family: ui-sans-serif, system-ui, -apple-system, "Segoe UI", Roboto, sans-serif; -webkit-font-smoothing: antialiased;
}
main { max-width: 42rem; margin: 0 auto; padding: 32px; background: var(--card); border: 1px solid var(--border); border-radius: 12px; box-shadow: 0 1px 2px rgba(0,0,0,.05); }
header { display: flex; align-items: center; gap: 14px; margin: 0 0 20px; }
header img { width: 44px; height: 44px; border-radius: 8px; }
h1 { margin: 0; font-size: 22px; line-height: 1.3; font-weight: 900; letter-spacing: -0.02em; }
h2 { margin: 28px 0 8px; font-size: 10px; font-weight: 900; letter-spacing: 0.1em; text-transform: uppercase; color: var(--label); }
p, li { font-size: 14px; line-height: 1.6; }
p { margin: 0 0 12px; }
.lead { color: var(--muted); }
pre, .url { margin: 0 0 12px; padding: 10px 14px; border: 1px solid var(--border); border-radius: 8px; background: var(--row); white-space: pre-wrap; overflow-wrap: anywhere; }
code, pre { font-family: ui-monospace, SFMono-Regular, Menlo, monospace; font-size: 13px; }
.url { font-size: 15px; font-weight: 700; }
.mcp-json { white-space: pre; overflow-wrap: normal; overflow-x: auto; }
ul, ol { margin: 0 0 12px; padding-left: 20px; }
a { color: inherit; }
@media (max-width: 480px) { body { padding: 12px; } main { padding: 16px; } pre, .url { padding: 10px 12px; } .url { font-size: 13px; } }
</style>
</head>
<body>
<main>
  <header>
    {{- if .Logo}}
    <img src="{{.Logo}}" alt="">
    {{- end}}
    <h1>{{template "title" .}}</h1>
  </header>
{{template "main" .}}
</main>
</body>
</html>
{{- define "clients"}}
  <h2>Claude Code</h2>
  <pre>claude mcp add --transport http {{.Name}} {{.Endpoint}}</pre>

  <h2>Claude.ai and Claude Desktop</h2>
  <p>Settings &rarr; Connectors &rarr; Add custom connector, then paste the URL above.</p>

  <h2>Codex</h2>
  <pre>codex mcp add {{.Name}} --url {{.Endpoint}}</pre>

  <h2>Gemini CLI</h2>
  <pre>gemini mcp add --transport http {{.Name}} {{.Endpoint}}</pre>

  <h2>Other clients</h2>
  <p>Add an HTTP server to the client&#39;s MCP config, such as a project&#39;s <code>.mcp.json</code>:</p>
  <pre class="mcp-json">{{.MCPJSON}}</pre>
  <p>VS Code takes the same entry under <code>"servers"</code> in <code>.vscode/mcp.json</code>.</p>
{{- end}}
`))
