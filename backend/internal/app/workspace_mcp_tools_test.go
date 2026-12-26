// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var updatePins = flag.Bool("update-pins", false, "rewrite testdata/workspace_mcp_tools.json from what the workspace MCP server answers")

// The handshake, the tool list and every help text are how an agent learns to
// call the workspace's server, and agents already running rely on them: a
// change here reaches every one of them. A change that is meant rewrites the
// file with -update-pins, and its pull request says why.
func TestWorkspaceMCP_ToolsAsPinned(t *testing.T) {
	golden, err := filepath.Abs(filepath.Join("testdata", "workspace_mcp_tools.json")) // before the app moves the working directory
	if err != nil {
		t.Fatal(err)
	}
	initialize, toolsList, help := agentTexts(t, newPinEnv(t, "claude-code").agent)

	// Written as read: help texts are full of <placeholders>.
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(map[string]any{"initialize": initialize, "toolsList": toolsList, "help": help}); err != nil {
		t.Fatal(err)
	}
	got := buf.Bytes()
	if *updatePins {
		if err := os.WriteFile(golden, got, 0o644); err != nil {
			t.Fatal(err)
		}
		t.Logf("wrote %s", golden)
		return
	}
	want, err := os.ReadFile(golden)
	if err != nil {
		t.Fatalf("%v; write it with go test ./internal/app -run TestWorkspaceMCP_ToolsAsPinned -update-pins", err)
	}
	if !bytes.Equal(got, want) {
		t.Errorf("what the workspace MCP server tells agents changed, which every agent sees. If that is meant, rewrite %s with -update-pins and say why in the pull request.\n%s",
			golden, firstDifference(string(want), string(got)))
	}
}

// agentTexts is what the workspace MCP server tells the agent: its
// handshake, with the release's own version left out, its tool list, and
// every help text by topic, each checked to say what the tool's own help
// action says.
func agentTexts(t *testing.T, ag *pinAgent) (map[string]any, json.RawMessage, map[string]string) {
	t.Helper()
	var initialize map[string]any
	if err := json.Unmarshal(ag.initialized, &initialize); err != nil {
		t.Fatal(err)
	}
	// The release's own version, which every release bumps.
	initialize["serverInfo"].(map[string]any)["version"] = "<release>"

	toolsList := ag.call("tools/list", map[string]any{})
	var listed struct {
		Tools []struct {
			Name        string `json:"name"`
			InputSchema struct {
				Properties struct {
					Action struct {
						Enum []string `json:"enum"`
					} `json:"action"`
				} `json:"properties"`
			} `json:"inputSchema"`
		} `json:"tools"`
	}
	if err := json.Unmarshal(toolsList, &listed); err != nil {
		t.Fatal(err)
	}
	// Every help text, from the help tool; each tool's own help action says
	// the same.
	help := map[string]string{}
	help[""], _ = ag.tool("help", "", nil)
	for _, tool := range listed.Tools {
		if tool.Name == "help" {
			continue
		}
		help[tool.Name], _ = ag.tool("help", tool.Name, nil)
		if own, _ := ag.tool(tool.Name, "help", nil); own != help[tool.Name] {
			t.Errorf("%s's own help says\n%s\nthe help tool says\n%s", tool.Name, own, help[tool.Name])
		}
		for _, action := range tool.InputSchema.Properties.Action.Enum {
			if action == "help" {
				continue
			}
			topic := tool.Name + "." + action
			help[topic], _ = ag.tool("help", topic, nil)
			if own, _ := ag.tool(tool.Name, "help", map[string]any{"topic": action}); own != help[topic] {
				t.Errorf("%s's own help on %s says\n%s\nthe help tool says\n%s", tool.Name, action, own, help[topic])
			}
		}
	}

	return initialize, toolsList, help
}

// With no add-on on, nothing the workspace MCP server tells an agent speaks
// of teams: its handshake, its tools' schemas and every help text are
// core's own words.
func TestWorkspaceMCP_NoTeamWordsWithTeamsOff(t *testing.T) {
	initialize, toolsList, help := agentTexts(t, newPinEnvOn(t, newTestApp(t, keepingAccounts(t)), "claude-code").agent)
	texts := map[string]string{"tools/list": string(toolsList)}
	if b, err := json.Marshal(initialize); err != nil {
		t.Fatal(err)
	} else {
		texts["initialize"] = string(b)
	}
	for topic, text := range help {
		texts["help "+topic] = text
	}
	for where, text := range texts {
		if i := strings.Index(strings.ToLower(text), "team"); i >= 0 {
			t.Errorf("%s speaks of teams: …%s…", where, text[max(0, i-80):min(len(text), i+80)])
		}
	}
	if !strings.Contains(help["skills.save"], "The version skills load showed for this file, if it showed one, so nobody's change is lost; leave it out to add a new file.") {
		t.Errorf("skills save's version field reads\n%s", help["skills.save"])
	}
}

// firstDifference shows the first line where got leaves want, with the lines
// before it.
func firstDifference(want, got string) string {
	w, g := strings.Split(want, "\n"), strings.Split(got, "\n")
	for i := 0; i < len(w) || i < len(g); i++ {
		var wl, gl string
		if i < len(w) {
			wl = w[i]
		}
		if i < len(g) {
			gl = g[i]
		}
		if wl != gl {
			end := min(i, len(w))
			from := max(0, end-3)
			return fmt.Sprintf("from line %d:\n%s\n- %s\n+ %s", from+1, strings.Join(w[from:end], "\n"), wl, gl)
		}
	}
	return "only in line endings"
}
