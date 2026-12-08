// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"context"
	"encoding/json"
	"io/fs"
	"net/url"
	"path"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/agentrq/agentrq/backend/internal/service/eventbus"
	"github.com/agentrq/agentrq/backend/internal/service/mcp"
	"github.com/agentrq/agentrq/backend/internal/service/mcpskill"
	mock_pubsub "github.com/agentrq/agentrq/backend/internal/service/mocks/pubsub"
	"github.com/agentrq/agentrq/backend/internal/service/pubsub"
	"github.com/golang/mock/gomock"
)

const workspaceSkillURI = "skill://agentrq/SKILL.md"

// An agent connected to a workspace gets the workspace skill over the Skills
// extension, with no plugin installed, and each read is counted against the
// workspace.
func TestWorkspaceServer_ServesTheWorkspaceSkill(t *testing.T) {
	ctrl := gomock.NewController(t)
	pub := mock_pubsub.NewMockService(ctrl)
	var counted []MCPEvent
	pub.EXPECT().Publish(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, req pubsub.PublishRequest) (*pubsub.PublishResponse, error) {
		if ev, ok := req.Event.(MCPEvent); ok && ev.Action == ActionMCPMethodCall {
			counted = append(counted, ev)
		}
		return nil, nil
	}).AnyTimes()
	ps := NewWorkspaceServer(
		100, 0, "user", "http://localhost",
		nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil,
		eventbus.New(), nil, nil, "icon", "name", "desc", nil, nil, nil, nil,
	)
	ps.pubsub = pub
	cs := connectTestServer(t, ps.MCPServer())
	ctx := context.Background()

	caps := cs.InitializeResult().Capabilities
	if want := (map[string]any{mcpskill.Extension: map[string]any{"directoryRead": true}}); !reflect.DeepEqual(caps.Extensions, want) {
		t.Errorf("extensions = %v, want %v", caps.Extensions, want)
	}
	if caps.Experimental["claude/channel"] == nil || caps.Experimental["claude/channel/permission"] == nil {
		t.Errorf("the channel capabilities are no longer advertised: %v", caps.Experimental)
	}

	list, err := cs.ListResources(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	var listed *mcp.Resource
	for _, r := range list.Resources {
		if r.URI == workspaceSkillURI {
			listed = r
		}
	}
	if listed == nil || listed.MIMEType != "text/markdown" || listed.Description == "" {
		t.Fatalf("resources = %v, want %s with its description", list.Resources, workspaceSkillURI)
	}

	// No extension, as in the open-source edition: the skill without the
	// project and issue tools.
	want := ps.builtinSkills().Files()[workspaceSkillURI]
	rs, err := cs.ReadResource(ctx, &mcp.ReadResourceParams{URI: workspaceSkillURI})
	if err != nil {
		t.Fatal(err)
	}
	if len(rs.Contents) != 1 || want == nil || rs.Contents[0].Text != string(want) {
		t.Errorf("read %s = %+v, want the skill's SKILL.md", workspaceSkillURI, rs.Contents)
	}

	if len(counted) != 1 || counted[0].ToolName != "resource:agentrq" || counted[0].WorkspaceID != 100 {
		t.Errorf("counted %+v, want one read of the agentrq skill in workspace 100", counted)
	}
}

// projectTerms are the words only the project and issue tools bring to a
// skill; an issue or a project in general ("search issues") is not one.
var projectTerms = regexp.MustCompile("(?i)`(project|issue)`|project_?id|issue_?id|issue key|team projects?|milestone_?id|addMilestone|their milestones|sub-issue|commercial edition")

// The workspace skill names the project and issue tools only on a server
// that has them: without them (the open-source edition) its table, its
// references and the lines about them are gone; an extension adding them
// brings back the plugins' skill word for word.
func TestWorkspaceServer_SkillNamesOnlyItsTools(t *testing.T) {
	ps := NewWorkspaceServer(
		100, 0, "user", "http://localhost",
		nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil,
		eventbus.New(), nil, nil, "icon", "name", "desc", nil, nil, nil, nil,
	)
	ctx := context.Background()
	read := func(cs *mcp.ClientSession, uri string) (string, error) {
		rs, err := cs.ReadResource(ctx, &mcp.ReadResourceParams{URI: uri})
		if err != nil {
			return "", err
		}
		return rs.Contents[0].Text, nil
	}

	cs := connectTestServer(t, ps.MCPServer())
	for _, uri := range []string{workspaceSkillURI, "skill://agentrq/references/workspace.md"} {
		text, err := read(cs, uri)
		if err != nil {
			t.Fatal(err)
		}
		for _, word := range []string{"project", "issue"} {
			if strings.Contains(text, word) {
				t.Errorf("without the tools, %s names %s:\n%s", uri, word, text)
			}
		}
	}
	for _, name := range []string{"project", "issue"} {
		if _, err := read(cs, "skill://agentrq/references/"+name+".md"); err == nil {
			t.Errorf("without the tools, the %s reference is served", name)
		}
	}
	// Nor does any other file it serves, wherever a line about them might
	// be added: the words that only those tools bring.
	served, err := cs.ListResources(ctx, nil)
	if err != nil || len(served.Resources) < 2 {
		t.Fatalf("resources = %v, %v", served, err)
	}
	for _, r := range served.Resources {
		text, err := read(cs, r.URI)
		if err != nil {
			t.Fatal(err)
		}
		if m := projectTerms.FindString(text); m != "" {
			t.Errorf("without the tools, %s names %q", r.URI, m)
		}
	}
	if ps.builtinSkills() != ps.builtinSkills() {
		t.Error("the trimmed skills are loaded again on each call")
	}

	tool := func(name string) ExtraTool {
		return ExtraTool{Name: name, Summary: name, Description: name, Actions: []ToolAction{NewToolAction("get", "Get one.", func(context.Context, *mcp.CallToolRequest, struct{}) (*mcp.CallToolResult, any, error) {
			return textResult("ok"), nil, nil
		})}}
	}
	ps.Extend(Extension{Tools: []ExtraTool{tool("project"), tool("issue")}})
	if ps.builtinSkills() != builtinSkills {
		t.Error("with every tool, the server does not serve the skill as built")
	}
	cs = connectTestServer(t, ps.MCPServer())
	for name, file := range builtinSkills.Files() {
		if text, err := read(cs, name); err != nil || text != string(file) {
			t.Errorf("with the tools, %s = %v, want the plugins' file", name, err)
		}
	}
}

// Every file of the workspace skill stays small enough to read whole, so an
// agent loads only the parts it needs.
func TestBuiltinSkills_EveryFileFitsIn2000Characters(t *testing.T) {
	if len(builtinSkills.Files()) < 2 {
		t.Fatalf("the workspace skill has %d files; it is meant to be split into a short SKILL.md and references", len(builtinSkills.Files()))
	}
	for uri, body := range builtinSkills.Files() {
		if n := utf8.RuneCount(body); n > 2000 {
			t.Errorf("%s is %d characters; keep each skill file within 2000 and split it", uri, n)
		}
	}
}

// Every reference file the SKILL.md sends an agent to is served: the ones it
// names or links, and references/<tool>.md for each tool in its table but
// help.
func TestBuiltinSkills_SKILLmdNamesOnlyServedFiles(t *testing.T) {
	body, err := builtinSkillFiles.ReadFile("skills/agentrq/SKILL.md")
	if err != nil {
		t.Fatal(err)
	}
	var named []string
	for _, m := range regexp.MustCompile("[`(]references/([a-zA-Z-]+\\.md)[`)]").FindAllSubmatch(body, -1) {
		named = append(named, string(m[1]))
	}
	for _, m := range regexp.MustCompile("(?m)^\\| `([a-zA-Z]+)`").FindAllSubmatch(body, -1) {
		if tool := string(m[1]); tool != "help" {
			named = append(named, tool+".md")
		}
	}
	if len(named) < 2 {
		t.Fatalf("the SKILL.md names %v; want its table's tools and its examples", named)
	}
	for _, name := range named {
		if _, ok := builtinSkills.Files()["skill://agentrq/references/"+name]; !ok {
			t.Errorf("the SKILL.md sends an agent to references/%s, which is not served", name)
		}
	}
}

// exampleCall is one call in a skill file's examples.
type exampleCall struct {
	Action  string         `json:"action"`
	Payload map[string]any `json:"payload"`
}

// exampleCalls are the calls in a skill file's json blocks, one per line.
func exampleCalls(t *testing.T, name string, body []byte) []exampleCall {
	t.Helper()
	var calls []exampleCall
	// The block closes on a fence at a line's start: a reply's text may hold a
	// ```math block inside its JSON string.
	for _, block := range regexp.MustCompile("(?s)```json\\n(.*?)\\n```").FindAllSubmatch(body, -1) {
		for _, line := range strings.Split(strings.TrimSpace(string(block[1])), "\n") {
			var c exampleCall
			if err := json.Unmarshal([]byte(line), &c); err != nil {
				t.Fatalf("%s: %q is not a call: %v", name, line, err)
			}
			calls = append(calls, c)
		}
	}
	return calls
}

// referenceTopics are the reference files named after a topic rather than a
// tool, each with the tool its examples call.
var referenceTopics = map[string]string{"a2ui": "task", "a2ui-buttons": "task", "a2ui-charts": "task", "pano-a2ui": "pano"}

// editionReferences are the reference files of tools the commercial edition
// adds; their examples are checked where the tools are.
var editionReferences = []string{"issue", "project"}

// Every example in the workspace skill is a call the server accepts: in
// references/<tool>.md, one of that tool's actions with its real payload
// fields, every action having one; in a topic's file, calls of its tool.
func TestBuiltinSkills_ExamplesAreRealCalls(t *testing.T) {
	tools := map[string][]ToolAction{}
	for _, tool := range (&WorkspaceServer{}).tools() {
		tools[tool.Name] = tool.Actions
	}
	files, err := fs.Glob(builtinSkillFiles, "skills/agentrq/references/*.md")
	if err != nil || len(files) == 0 {
		t.Fatalf("no reference files: %v", err)
	}
	for _, file := range files {
		body, err := builtinSkillFiles.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		calls := exampleCalls(t, file, body)
		if len(calls) == 0 {
			t.Errorf("%s has no examples", file)
		}
		name := strings.TrimSuffix(path.Base(file), ".md")
		if slices.Contains(editionReferences, name) {
			continue
		}
		candidates := tools[name]
		if tool, ok := referenceTopics[name]; ok {
			candidates = tools[tool]
		}
		for _, a := range tools[name] {
			if !slices.ContainsFunc(calls, func(c exampleCall) bool { return c.Action == a.Name }) {
				t.Errorf("%s has no example of %s", file, a.Name)
			}
		}
		if candidates == nil {
			t.Errorf("%s is named after no tool", file)
		}
		for _, c := range calls {
			var errs []string
			for _, a := range candidates {
				if a.Name == c.Action {
					if err := a.Accepts(c.Payload); err != nil {
						errs = append(errs, err.Error())
					} else {
						errs = nil
						break
					}
				}
			}
			if errs != nil || !slices.ContainsFunc(candidates, func(a ToolAction) bool { return a.Name == c.Action }) {
				t.Errorf("%s: %s %v is not a call the server accepts: %v", file, c.Action, c.Payload, errs)
			}
		}
	}
}

// SKILL.md links its references relatively, so the one link works from the
// plugin's files on disk and from the server's skill:// resources: resolved
// against the SKILL.md's URI, as a client resolves a relative link, each is
// a file the server serves.
func TestBuiltinSkills_LinksResolveToServedFiles(t *testing.T) {
	base, err := url.Parse(workspaceSkillURI)
	if err != nil {
		t.Fatal(err)
	}
	body := builtinSkills.Files()[workspaceSkillURI]
	links := regexp.MustCompile(`\]\(([^)]+)\)`).FindAllSubmatch(body, -1)
	if len(links) == 0 {
		t.Fatal("the SKILL.md links no files")
	}
	for _, m := range links {
		ref, err := url.Parse(string(m[1]))
		if err != nil {
			t.Fatalf("link %q: %v", m[1], err)
		}
		uri := base.ResolveReference(ref).String()
		if _, ok := builtinSkills.Files()[uri]; !ok {
			t.Errorf("the link %s resolves to %s, which the server does not serve", m[1], uri)
		}
	}
}
