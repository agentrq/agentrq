// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package toolinput

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

// cases.json is the web app's test too (frontend/test/toolInput.test.js): both
// show a request the same way.
func readCases(t *testing.T) (v struct {
	Cases []struct {
		Name, Tool, Description, Preview string
		Want                             Input
	}
	Cuts []struct {
		Name       string
		Rows       int
		Text, Want [][2]any
		Whole      bool
	}
}) {
	t.Helper()
	b, err := os.ReadFile("testdata/cases.json")
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, &v); err != nil {
		t.Fatal(err)
	}
	return v
}

func TestRead(t *testing.T) {
	for _, tt := range readCases(t).Cases {
		t.Run(tt.Name, func(t *testing.T) {
			if got := Read(tt.Tool, tt.Description, tt.Preview); got != tt.Want {
				t.Errorf("got  %+v\nwant %+v", got, tt.Want)
			}
		})
	}
}

func TestCut(t *testing.T) {
	join := func(parts [][2]any) string {
		var b strings.Builder
		for _, p := range parts {
			b.WriteString(strings.Repeat(p[0].(string), int(p[1].(float64))))
		}
		return b.String()
	}
	for _, tt := range readCases(t).Cuts {
		t.Run(tt.Name, func(t *testing.T) {
			got, whole := Cut(join(tt.Text), tt.Rows)
			if want := join(tt.Want); got != want || whole != tt.Whole {
				t.Errorf("got  %q, %v\nwant %q, %v", got, whole, want, tt.Whole)
			}
		})
	}
}

// A card keeps its request under the names of its time.
func TestOfCard(t *testing.T) {
	want := Input{Tool: "Bash", Label: "Command", Main: "ls", Agent: "List", Whole: true}
	type typed struct {
		ToolName string `json:"toolName"`
		Desc     string `json:"description"`
		Input    string `json:"inputPreview"`
	}
	for name, card := range map[string]any{
		"now":        map[string]any{"toolName": "Bash", "description": "List", "inputPreview": `{"command":"ls"}`},
		"snake case": map[string]any{"tool_name": "Bash", "description": "List", "input_preview": `{"command":"ls"}`},
		"oldest":     map[string]any{"tool": "Bash", "description": "List", "args": `{"command":"ls"}`},
		"typed":      typed{"Bash", "List", `{"command":"ls"}`},
		"stored":     json.RawMessage(`{"toolName":"Bash","description":"List","inputPreview":"{\"command\":\"ls\"}"}`),
	} {
		if got := OfCard(card); got != want {
			t.Errorf("%s: %+v", name, got)
		}
	}
	for name, card := range map[string]any{"none": nil, "not an object": "x", "not JSON": func() {}} {
		if got := OfCard(card); got.Whole || got.Main != "" {
			t.Errorf("%s: %+v", name, got)
		}
	}
}

func TestGlance(t *testing.T) {
	for name, tc := range map[string]struct {
		in   Input
		want string
	}{
		"nothing":                 {Input{}, ""},
		"only blank lines":        {Input{Main: "\n \n"}, ""},
		"one line":                {Input{Main: "ls -la"}, "ls -la"},
		"two lines":               {Input{Main: "# list\nls"}, "# list (and 1 more line)"},
		"a blank Windows line":    {Input{Main: Visible("\r\nls\r\npwd\r\n")}, "ls⟨U+000D⟩ (and 1 more line)"},
		"blank lines at the ends": {Input{Main: "\n\n  # list\n\nls\n\n"}, "# list (and 2 more lines)"},
		"two hundred":             {Input{Main: strings.Repeat("x\n", 200)}, "x (and 199 more lines)"},
		"one long line":           {Input{Main: strings.Repeat("é", 11)}, "éééééééééé…"},
		"a tail far to the right": {Input{Main: "ls" + strings.Repeat(" ", 20) + "; rm x"}, "ls        …"},
		"arguments alone":         {Input{Args: "a: 1\nb: 2"}, "a: 1 (and 1 more line)"},
		"right to left words":     {Input{Main: "cp \u05d0 \u05d1"}, "cp \u2068\u05d0\u2069 \u2068\u05d1\u2069"},
	} {
		tc.in.Whole = true
		if got := Glance(tc.in, 10); got != tc.want {
			t.Errorf("%s: got %q, want %q", name, got, tc.want)
		}
	}
	if got, want := Glance(Input{Main: "ls\npwd"}, 10), "ls (and 1 more line) (not all of it)"; got != want {
		t.Errorf("a part: got %q, want %q", got, want)
	}
}
