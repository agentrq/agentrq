// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mailhtml

import (
	"strings"
	"testing"
)

const app = "https://app.example.com"

func TestOfText(t *testing.T) {
	html := OfText("[AgentRQ] New Task: Tidy up [Garden]",
		"Workspace: Garden\r\n\r\nTitle: Tidy up\nDetails: see https://example.com/plan, then\n  - rake\n\tdig\n\n\nView Task: "+app+"/workspaces/1/tasks/2", app+"/")
	for _, want := range []string{
		">New Task: Tidy up [Garden]</h1>", ">Workspace: Garden</p>", `href="https://example.com/plan" `,
		"then<br>\u00a0\u00a0- rake<br>\u00a0\u00a0\u00a0\u00a0dig</p>",
		`class="button"`, `<a href="` + app + `/workspaces/1/tasks/2"`, ">View Task</a></td>",
	} {
		if !strings.Contains(html, want) {
			t.Errorf("no %q in\n%s", want, html)
		}
	}
	if strings.Contains(html, `class="line quiet"`) {
		t.Error("a footer that says nothing")
	}
}

// A task's words are an agent's or a person's: none of them is a mark.
func TestOfTextReadsNoMarks(t *testing.T) {
	html := OfText("S", "## Heading\n\n- **item**\n\n[label](https://example.com/x)\n\n[bad](javascript:alert(1))\n\n<b>raw</b><script>alert(1)</script>\n\n"+strings.Repeat("w", 5000), app)
	for _, want := range []string{">## Heading</p>", ">- **item**</p>", ">[label](<a ", "[bad](javascript:alert(1))</p>", "&lt;b&gt;raw&lt;/b&gt;&lt;script&gt;"} {
		if !strings.Contains(html, want) {
			t.Errorf("no %q", want)
		}
	}
	for _, bad := range []string{"<h2", "<ul", "<strong", "<script", `class="button"`, `href="javascript`} {
		if strings.Contains(html, bad) {
			t.Errorf("it has %q", bad)
		}
	}
}

// Only the server's own link is a button: the last, to the app.
func TestOfTextHasOneButtonToTheApp(t *testing.T) {
	const own = "View Task: " + app + "/tasks/1"
	for body, want := range map[string]string{
		own:                                  app + "/tasks/1",
		own + "\n\nBye":                      app + "/tasks/1",
		"Click: " + app + "/other\n\n" + own: app + "/tasks/1",
		"Open: https://example.com/tasks/1":  "",
		"Open: " + app + ".evil.example/x":   "",
		"Open: " + app + "@evil.example/x":   "",
		"Open: " + app + "/a now":            "",
		"Hi\n" + own:                         "",
		app + "/tasks/1":                     "",
		": " + app + "/tasks/1":              "",
		"Open " + app + "/tasks/1":           "",
		strings.Repeat("w", _maxLabel+1) + ": " + app + "/": "",
		"": "",
	} {
		html := OfText("S", body, app)
		_, after, found := strings.Cut(html, `class="button"`)
		if found != (want != "") || found && (!strings.Contains(after, `<a href="`+want+`"`) || strings.Contains(after, `class="button"`)) {
			t.Errorf("%q: a button %v, want one to %q", body, found, want)
		}
	}
	if strings.Contains(OfText("S", "Open: https://example.com/", ""), `class="button"`) {
		t.Error("a button on a server with no address")
	}
}

// Gmail would cut it off, and the link at its end with it.
func TestATextTooLongHasNoHTML(t *testing.T) {
	if html := OfText("S", strings.Repeat("word ", 20_000), app); html != "" {
		t.Errorf("%d bytes", len(html))
	}
}
