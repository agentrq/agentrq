// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"

	"github.com/agentrq/agentrq/backend/internal/service/mcp"
	"github.com/google/jsonschema-go/jsonschema"
)

// An action tool takes two inputs, like a command line: the action, and its
// payload, an object whose fields depend on the action. The schema lists
// only those two; each action's payload is its own struct, which decodes the
// payload and is what the help action prints, so the two cannot disagree.

// ToolAction is one action of an action tool.
type ToolAction struct {
	Name    string
	Summary string
	// Details is what help adds below the summary of this one action.
	Details string
	// Example is a payload for it, as JSON, which help prints as a call.
	Example string
	// Reads is true for an action that changes nothing, the only kind a
	// read-only connection may run.
	Reads bool
	// payload is the type the payload decodes into, nil when it takes none.
	payload reflect.Type
	// alias is the one other name the payload takes for a field; see WithAlias.
	alias, aliasOf string
	run            func(ctx context.Context, req *mcp.CallToolRequest, a ToolAction, payload map[string]any) (*mcp.CallToolResult, any, error)
}

// NewToolAction is an action whose payload decodes into T, the parameter type of
// the handler that runs it.
func NewToolAction[T any](name, summary string, handler func(context.Context, *mcp.CallToolRequest, T) (*mcp.CallToolResult, any, error)) ToolAction {
	return NewTypedToolAction(name, summary, reflect.TypeFor[T](), func(ctx context.Context, req *mcp.CallToolRequest, p any) (*mcp.CallToolResult, any, error) {
		return handler(ctx, req, p.(T))
	})
}

// NewTypedToolAction is NewToolAction for a payload type known only at run
// time, as an add-on's: handler gets a value of payload, a struct type.
func NewTypedToolAction(name, summary string, payload reflect.Type, handler func(context.Context, *mcp.CallToolRequest, any) (*mcp.CallToolResult, any, error)) ToolAction {
	return ToolAction{Name: name, Summary: summary, payload: payload, run: func(ctx context.Context, req *mcp.CallToolRequest, a ToolAction, raw map[string]any) (*mcp.CallToolResult, any, error) {
		p := reflect.New(payload)
		raw, err := a.unalias(raw)
		if err != nil {
			return toolError("%s: %v; %s", name, err, a.usage()), nil, nil
		}
		if err := decodePayload(raw, p.Interface()); err != nil {
			return toolError("%s: %v; %s", name, err, a.usage()), nil, nil
		}
		return handler(ctx, req, p.Elem().Interface())
	}}
}

// usage is what a refused payload's message ends with, so that one retry
// gets it right: the fields the action takes, optional ones marked with a ?,
// and its example.
func (a ToolAction) usage() string {
	var names []string
	for _, f := range payloadFields(a.payload) {
		if f.required {
			names = append(names, f.name)
		} else {
			names = append(names, f.name+"?")
		}
	}
	u := fmt.Sprintf("%s takes {%s}", a.Name, strings.Join(names, ", "))
	if a.Example != "" {
		u += ", like " + a.Example
	}
	return u
}

// WithAlias is the action taking alias as another name for field, used only
// when field is absent; both sent is refused. Payloads are strict: an alias
// needs a human decision, and there is one, skills.search's query.
func (a ToolAction) WithAlias(alias, field string) ToolAction {
	a.alias, a.aliasOf = alias, field
	return a
}

// unalias is payload with the action's alias renamed to its field, on a copy.
func (a ToolAction) unalias(payload map[string]any) (map[string]any, error) {
	v, ok := payload[a.alias]
	if a.alias == "" || !ok {
		return payload, nil
	}
	if _, both := payload[a.aliasOf]; both {
		return nil, fmt.Errorf("send %s only: %s is another name for it", a.aliasOf, a.alias)
	}
	payload = maps.Clone(payload)
	delete(payload, a.alias)
	payload[a.aliasOf] = v
	return payload, nil
}

// WithExample is the action with an example payload, as JSON.
func (a ToolAction) WithExample(payload string) ToolAction {
	a.Example = payload
	return a
}

// WithDetails is the action with more to say in its own help.
func (a ToolAction) WithDetails(details string) ToolAction {
	a.Details = details
	return a
}

// ReadOnly is the action marked as one that changes nothing.
func (a ToolAction) ReadOnly() ToolAction {
	a.Reads = true
	return a
}

type readOnlyKey struct{}

// WithReadOnly marks a call as made on a read-only connection: RunAction
// refuses any action not marked ReadOnly.
func WithReadOnly(ctx context.Context) context.Context {
	return context.WithValue(ctx, readOnlyKey{}, true)
}

// IsReadOnly reports whether ctx is a read-only connection's.
func IsReadOnly(ctx context.Context) bool {
	ro, _ := ctx.Value(readOnlyKey{}).(bool)
	return ro
}

// ActionTool is a tool of actions, as the server-wide help tool lists it.
type ActionTool struct {
	Name    string
	Summary string
	Actions []ToolAction
}

// ActionInputSchema is the input schema of an action tool that takes P: P's
// own, with action offered as an enum of actions and help, which a struct tag
// cannot say. Built from the actions the tool runs, the two cannot drift.
func ActionInputSchema[P any](actions []ToolAction) *jsonschema.Schema {
	s, err := jsonschema.For[P](nil)
	if err != nil {
		panic(fmt.Sprintf("the input schema of %v: %v", reflect.TypeFor[P](), err))
	}
	enum := make([]any, 0, len(actions)+1)
	for _, a := range actions {
		enum = append(enum, a.Name)
	}
	s.Properties["action"].Enum = append(enum, "help")
	return s
}

// ActionResult is every tool's structured result, one generic shape for all
// of them: the action that ran, what it answered as text, and the value it
// answered with when that is data rather than a sentence.
type ActionResult struct {
	Action string `json:"action"`
	Text   string `json:"text"`
	Data   any    `json:"data,omitempty"`
}

// ActionOutputSchema is every tool's output schema, ActionResult's, with data
// left as any JSON value. A new schema at each call: AddTool resolves it.
func ActionOutputSchema() *jsonschema.Schema {
	return &jsonschema.Schema{
		Type: "object",
		Properties: map[string]*jsonschema.Schema{
			"action": {Type: "string", Description: "The action that ran."},
			"text":   {Type: "string", Description: "The result as text, as the content carries it."},
			"data":   {Description: "The result as data, for an action that answers with any."},
		},
		Required: []string{"action", "text"},
	}
}

// ActionOutput is res as action's structured result: its text, and as data
// the JSON value a result helper put in its structured content. A failure has
// none, as the protocol allows.
func ActionOutput(action string, res *mcp.CallToolResult) (*mcp.CallToolResult, any, error) {
	if res == nil {
		res = &mcp.CallToolResult{Content: []mcp.Content{}}
	}
	if res.IsError {
		return res, nil, nil
	}
	var text strings.Builder
	for _, c := range res.Content {
		if t, ok := c.(*mcp.TextContent); ok {
			text.WriteString(t.Text)
		}
	}
	out := ActionResult{Action: action, Text: text.String(), Data: res.StructuredContent}
	res.StructuredContent = nil
	return res, out, nil
}

// DataResult is a result whose text is v as JSON, and whose data is v.
func DataResult(v any) *mcp.CallToolResult {
	b, _ := json.Marshal(v)
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: string(b)}}, StructuredContent: json.RawMessage(b)}
}

// ToolsHelp is the help tool: with no topic every tool and its actions, with
// "tool" that tool's actions, and with "tool.action" that action's payload.
func ToolsHelp(tools []ActionTool, topic string) *mcp.CallToolResult {
	if topic == "" {
		var b strings.Builder
		b.WriteString("Every tool takes {\"action\": \"<action>\", \"payload\": {...}}.\n\nTools:\n")
		for _, t := range tools {
			names := make([]string, len(t.Actions))
			for i, a := range t.Actions {
				names[i] = a.Name
			}
			fmt.Fprintf(&b, "  %-12s %s\n  %-12s actions: %s\n", t.Name, t.Summary, "", strings.Join(names, ", "))
		}
		b.WriteString("\nRun help {\"action\": \"<tool>\"} for a tool's actions, or {\"action\": \"<tool>.<action>\"} for one action's payload and an example.")
		return textResult("%s", b.String())
	}
	name, action, _ := strings.Cut(topic, ".")
	for _, t := range tools {
		if t.Name == name {
			return ActionHelp(t.Name, t.Actions, action)
		}
	}
	names := make([]string, len(tools))
	for i, t := range tools {
		names[i] = t.Name
	}
	return toolError("there is no tool %q: the tools are %s", name, strings.Join(names, ", "))
}

// RunAction runs one call of the action tool tool, help or one of actions,
// and gives its result in the generic structured shape, ActionResult.
func RunAction(ctx context.Context, req *mcp.CallToolRequest, tool string, actions []ToolAction, action string, payload map[string]any) (*mcp.CallToolResult, any, error) {
	res, _, err := runAction(ctx, req, tool, actions, action, payload)
	if err != nil {
		return nil, nil, err
	}
	return ActionOutput(action, res)
}

func runAction(ctx context.Context, req *mcp.CallToolRequest, tool string, actions []ToolAction, action string, payload map[string]any) (*mcp.CallToolResult, any, error) {
	if action == "help" {
		var p struct {
			Topic string `json:"topic,omitempty"`
		}
		if err := decodePayload(payload, &p); err != nil {
			return toolError("help: %v", err), nil, nil
		}
		return ActionHelp(tool, actions, p.Topic), nil, nil
	}
	names := make([]string, 0, len(actions)+1)
	for _, a := range actions {
		if a.Name == action {
			if !a.Reads && IsReadOnly(ctx) {
				return toolError("%s.%s changes something, and this connection is read-only: connect again and choose Read and write to run it", tool, action), nil, nil
			}
			return a.run(ctx, req, a, payload)
		}
		names = append(names, a.Name)
	}
	return toolError("unknown action %q: use %s or help", action, strings.Join(names, ", ")), nil, nil
}

// IsAction reports whether name is one of actions, which record themselves:
// a call that is not, help or a mistake, is the tool's to record.
func IsAction(actions []ToolAction, name string) bool {
	return slices.ContainsFunc(actions, func(a ToolAction) bool { return a.Name == name })
}

// decodePayload fills out, a struct, from a payload: an unknown field or a
// missing required one (a field without omitempty) is refused, as the
// schema refused them when each action was a tool of its own. An unlisted
// field is still taken.
func decodePayload(payload map[string]any, out any) error {
	raw, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(out); err != nil {
		return fmt.Errorf("bad payload: %s", strings.TrimPrefix(err.Error(), "json: "))
	}
	for _, f := range payloadFields(reflect.TypeOf(out).Elem()) {
		if _, ok := payload[f.name]; f.required && !ok {
			return fmt.Errorf("payload needs %s", f.name)
		}
	}
	return nil
}

type payloadField struct {
	name, kind, desc string
	required         bool
}

// payloadFields are the fields help and a refusal name. A field tagged
// mcp:"unlisted" is left out: one no longer advertised, still decoded so that
// older callers sending it are not refused.
func payloadFields(t reflect.Type) []payloadField {
	var out []payloadField
	for i := range t.NumField() {
		f := t.Field(i)
		name, opts, _ := strings.Cut(f.Tag.Get("json"), ",")
		if name == "" || name == "-" || f.Tag.Get("mcp") == "unlisted" {
			continue
		}
		desc := f.Tag.Get("jsonschema")
		if enum, ok := strings.CutPrefix(desc, "enum: "); ok {
			desc = "One of: " + enum + "."
		}
		out = append(out, payloadField{name: name, kind: jsonKind(f.Type), desc: desc, required: !strings.Contains(opts, "omitempty")})
	}
	return out
}

// ActionHelp prints an action tool's help like a command line's: with no
// topic every action and its summary, with one that action's payload.
func ActionHelp(tool string, actions []ToolAction, topic string) *mcp.CallToolResult {
	var b strings.Builder
	if topic == "" {
		fmt.Fprintf(&b, "Usage: %s {\"action\": \"<action>\", \"payload\": {...}}\n\nActions:\n", tool)
		for _, a := range actions {
			fmt.Fprintf(&b, "  %-20s %s\n", a.Name, a.Summary)
		}
		fmt.Fprintf(&b, "  %-20s %s\n", "help", "This list, or with payload {\"topic\": \"<action>\"} that action's payload.")
		return textResult("%s", strings.TrimRight(b.String(), "\n"))
	}
	for _, a := range actions {
		if a.Name != topic {
			continue
		}
		var fields []payloadField
		if a.payload != nil {
			fields = payloadFields(a.payload)
		}
		var usage []string
		for _, f := range fields {
			if f.required {
				usage = append(usage, fmt.Sprintf("%q: <%s>", f.name, f.kind))
			}
		}
		if len(usage) < len(fields) {
			usage = append(usage, "...")
		}
		if len(fields) == 0 {
			fmt.Fprintf(&b, "Usage: %s {\"action\": %q}\n\n%s", tool, a.Name, a.Summary)
			if a.Details != "" {
				fmt.Fprintf(&b, "\n\n%s", a.Details)
			}
			return textResult("%s", b.String())
		}
		fmt.Fprintf(&b, "Usage: %s {\"action\": %q, \"payload\": {%s}}\n\n%s\n", tool, a.Name, strings.Join(usage, ", "), a.Summary)
		if a.Details != "" {
			fmt.Fprintf(&b, "\n%s\n", a.Details)
		}
		for _, required := range []bool{true, false} {
			title := map[bool]string{true: "Required", false: "Optional"}[required]
			wrote := false
			for _, f := range fields {
				if f.required != required {
					continue
				}
				if !wrote {
					fmt.Fprintf(&b, "\n%s:\n", title)
					wrote = true
				}
				fmt.Fprintf(&b, "  %-20s %-8s %s\n", f.name, f.kind, f.desc)
			}
		}
		if a.Example != "" {
			fmt.Fprintf(&b, "\nExample:\n  %s {\"action\": %q, \"payload\": %s}\n", tool, a.Name, a.Example)
		}
		return textResult("%s", strings.TrimRight(b.String(), "\n"))
	}
	return toolError("%s has no action %q: run help for the list", tool, topic)
}

func jsonKind(t reflect.Type) string {
	for t.Kind() == reflect.Pointer { // an optional field: its value's kind
		t = t.Elem()
	}
	switch t.Kind() {
	case reflect.String:
		return "string"
	case reflect.Bool:
		return "boolean"
	case reflect.Int, reflect.Int64:
		return "integer"
	case reflect.Float64:
		return "number"
	case reflect.Slice:
		return "array"
	}
	return "object"
}

// ActionToolsMiddleware keeps two kinds of older call working. A call to a
// retired tool name runs as the action it became, its arguments the payload.
// And a call to an action tool that puts the payload's fields beside action,
// as the pano tool once took them, has them moved into the payload.
// isActionTool is asked at each call, so a tool added before the server is
// served is one too.
func ActionToolsMiddleware(isActionTool func(name string) bool, legacy map[string]LegacyTool) mcp.Middleware {
	return func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			call, ok := req.(*mcp.CallToolRequest)
			if !ok || method != "tools/call" || call.Params == nil {
				return next(ctx, method, req)
			}
			l, retired := legacy[call.Params.Name]
			if !retired && !isActionTool(call.Params.Name) {
				return next(ctx, method, req)
			}
			var args map[string]any
			if len(call.Params.Arguments) > 0 {
				if err := json.Unmarshal(call.Params.Arguments, &args); err != nil {
					return next(ctx, method, req)
				}
			}
			if retired {
				for from, to := range l.Renamed {
					if v, ok := args[from]; ok {
						delete(args, from)
						args[to] = v
					}
				}
				payload := args
				args = map[string]any{"action": l.Action}
				if len(payload) > 0 {
					args["payload"] = payload
				}
				call.Params.Name = l.Tool
			} else {
				payload, _ := args["payload"].(map[string]any)
				moved := false
				for k, v := range args {
					if k == "action" || k == "payload" {
						continue
					}
					if payload == nil {
						payload = map[string]any{}
					}
					payload[k] = v
					delete(args, k)
					moved = true
				}
				if !moved {
					return next(ctx, method, req)
				}
				args["payload"] = payload
			}
			// Decoded from JSON a moment ago, so it encodes again.
			call.Params.Arguments, _ = json.Marshal(args)
			return next(ctx, method, req)
		}
	}
}

// LegacyTool is a retired tool name that a tools/call may still use: the tool
// and action it became, and the arguments it renamed (old name → new).
type LegacyTool struct {
	Tool    string
	Action  string
	Renamed map[string]string
}
