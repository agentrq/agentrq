// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: Apache-2.0

// Command linear is the built-in hook for Linear. It takes a Linear webhook,
// signed in Linear-Signature, and writes events an agent can act on, not
// Linear's payloads as they come.
package main

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/agentrq/agentrq/wasm-hooks/sdk"
)

//go:embed icon.svg
var icon string

var manifest = sdk.Manifest{
	Name:        "linear",
	Version:     "1.1.0",
	Icon:        sdk.SVGIcon(icon),
	Description: "Linear issues and comments, from a Linear webhook. Checks Linear-Signature.",
	Inputs: []sdk.Input{
		{Name: "webhookSecret", Label: "Signing secret, from the Linear webhook's page", Type: "string", Secret: true, FromProvider: true, Required: true},
		{Name: "assignees", Label: "Assignees: Linear user ids; the issue must be assigned to one", Placeholder: "2f6e8a1c-4b3d-4e5f-9a7b-1c2d3e4f5a6b", Type: "array", Items: "string", Required: true},
		{Name: "actors", Label: "Actors: Linear user ids; one must have changed the issue or commented", Placeholder: "2f6e8a1c-4b3d-4e5f-9a7b-1c2d3e4f5a6b", Type: "array", Items: "string", Required: true},
		{Name: "teams", Label: "Team keys, such as ENG (empty is every team)", Placeholder: "ENG, OPS", Type: "array", Items: "string"},
		{Name: "labels", Label: "Labels; the issue must have one, and a change to its labels must add one (empty is any issue)", Placeholder: "agent, bug", Type: "array", Items: "string"},
		{Name: "ignore", Label: "Ignore: Linear user or app ids whose own changes and comments never fire, such as the agent's", Placeholder: "9c1d7e3a-6f2b-4a8c-b5d4-3e7f1a9c2b6d", Type: "array", Items: "string"},
		{Name: "fields", Label: "Changed fields; an update must change one (empty is any change)", Placeholder: "status, assignee", Type: "array", Items: "string"},
		{Name: "commentKeywords", Label: "Comment keywords; a comment must contain one (empty is any comment)", Placeholder: "/agent", Type: "array", Items: "string"},
	},
	Events: []sdk.Event{
		{Name: "linear.issue.created", Description: "An issue was created"},
		{Name: "linear.issue.updated", Description: "An issue was updated; the payload says what changed"},
		{Name: "linear.issue.deleted", Description: "An issue was deleted"},
		{Name: "linear.comment.created", Description: "A comment was added to an issue"},
		{Name: "linear.comment.updated", Description: "A comment on an issue was edited"},
	},
}

// Most bytes of an issue's description and of a comment an event carries.
// The server's payload limit is 64 KiB unless its operator lowers it.
const (
	maxDescription = 8 << 10
	maxComment     = 4 << 10
	maxValue       = 200
	maxChanges     = 20
)

func main() { sdk.Main(manifest, handle) }

type person struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type named struct {
	ID   string `json:"id"`
	Key  string `json:"key"`
	Name string `json:"name"`
}

type issue struct {
	Identifier    string  `json:"identifier"`
	Title         string  `json:"title"`
	Description   string  `json:"description"`
	URL           string  `json:"url"`
	PriorityLabel string  `json:"priorityLabel"`
	AssigneeID    string  `json:"assigneeId"`
	Assignee      *person `json:"assignee"`
	Team          *named  `json:"team"`
	State         *named  `json:"state"`
	Project       *named  `json:"project"`
	Labels        []named `json:"labels"`
	Parent        *struct {
		Identifier string `json:"identifier"`
		Title      string `json:"title"`
	} `json:"parent"`
}

// data is an Issue's or a Comment's data: an issue's fields, or a comment's,
// which names its issue.
type data struct {
	issue
	// ID and UpdatedAt name the issue or comment and the change.
	ID        string  `json:"id"`
	UpdatedAt string  `json:"updatedAt"`
	Body      string  `json:"body"`
	UserID    string  `json:"userId"`
	User      *person `json:"user"`
	Issue     *issue  `json:"issue"`
}

type payload struct {
	Action string          `json:"action"`
	Type   string          `json:"type"`
	Actor  *person         `json:"actor"`
	URL    string          `json:"url"`
	Data   json.RawMessage `json:"data"`
	// UpdatedFrom holds an update's changed fields, with their old values.
	UpdatedFrom map[string]json.RawMessage `json:"updatedFrom"`
}

func handle(in sdk.In) sdk.Result {
	// Linear also sends webhookTimestamp, to refuse an old request. The hook
	// cannot use it: it runs when the server takes the request from its queue,
	// which a retry or a replay puts hours later. The dedup key, made from
	// the signed body, stands in for it.
	if !sdk.ValidHMACSHA256(in.String("webhookSecret"), in.Request.Body, in.Request.Header("Linear-Signature")) {
		return sdk.Reject("Linear-Signature does not match the signing secret")
	}
	// The server takes an empty list as set; without them every issue of the
	// team would pass.
	for _, input := range []string{"assignees", "actors"} {
		if len(slices.DeleteFunc(in.Strings(input), func(id string) bool { return id == "" })) == 0 {
			return sdk.Reject("the registration's " + input + " is empty: give at least one Linear user id")
		}
	}
	var p payload
	if err := json.Unmarshal(in.Request.Body, &p); err != nil {
		return sdk.Reject("the body is not JSON")
	}
	var d data
	// Data that is no object leaves no issue, so nothing fires.
	_ = json.Unmarshal(p.Data, &d)
	is := subjectIssue(p, &d)
	name := eventName(p, is)
	if name == "" || !wanted(in, p, &d, is, name) {
		return sdk.Accept()
	}
	ev := event(name, p, &d, is)
	ev.DedupKey = dedupKey(in, p, &d)
	return sdk.Accept(ev)
}

// dedupKey names the change a request is about, from its signed body: the
// issue or comment, the action and when it was made. A Linear retry carries
// the same, and so does a signed body sent again with a Linear-Delivery
// header of its own, which the signature does not cover: either is a
// duplicate. Only a body naming no change falls back to that header.
func dedupKey(in sdk.In, p payload, d *data) string {
	key := in.Request.Header("Linear-Delivery")
	if d.ID != "" && d.UpdatedAt != "" {
		key = cut(p.Type+":"+p.Action+":"+d.ID+":"+d.UpdatedAt, 255, "")
	}
	if len(key) > 255 {
		return ""
	}
	return key
}

// subjectIssue is the issue an event is about: the data itself, or the
// comment's issue. A comment's issue lacking an identifier takes it from the
// comment's link, https://linear.app/<org>/issue/ENG-1/<slug>#comment-<id>.
func subjectIssue(p payload, d *data) *issue {
	if p.Type != "Comment" {
		return &d.issue
	}
	is := d.Issue
	if is == nil {
		is = &issue{}
	}
	if is.Identifier == "" {
		if u := webURL(p.URL); u != nil {
			parts := strings.Split(u.Path, "/")
			if i := slices.Index(parts, "issue"); i >= 0 && i+1 < len(parts) {
				is.Identifier = parts[i+1]
			}
		}
	}
	return is
}

// bookkeeping are fields Linear changes with no change anybody made to the
// issue, such as its place on a board after a drag.
var bookkeeping = []string{"updatedAt", "sortOrder", "boardOrder", "subIssueSortOrder", "prioritySortOrder"}

// eventName is the event a body stands for, or "" for one of no interest.
func eventName(p payload, is *issue) string {
	if is.Identifier == "" {
		return ""
	}
	switch p.Type + "." + p.Action {
	case "Issue.create":
		return "linear.issue.created"
	case "Issue.update":
		// An update with nothing in updatedFrom but bookkeeping is a move on
		// a board, not a change.
		if p.UpdatedFrom == nil || slices.ContainsFunc(changedKeys(p), func(k string) bool { return !slices.Contains(bookkeeping, k) }) {
			return "linear.issue.updated"
		}
	case "Issue.remove":
		return "linear.issue.deleted"
	case "Comment.create":
		return "linear.comment.created"
	case "Comment.update":
		// A thread resolved, or a reaction's count, updates a comment too:
		// only a new body is an edit.
		if _, ok := p.UpdatedFrom["body"]; ok || p.UpdatedFrom == nil {
			return "linear.comment.updated"
		}
	}
	return ""
}

// changedKeys are the fields an update changed, sorted.
func changedKeys(p payload) []string {
	keys := make([]string, 0, len(p.UpdatedFrom))
	for k := range p.UpdatedFrom {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

// wanted reports whether an event passes the registration's filters.
func wanted(in sdk.In, p payload, d *data, is *issue, name string) bool {
	comment := strings.HasPrefix(name, "linear.comment.")
	acting := []string{}
	if p.Actor != nil {
		acting = append(acting, p.Actor.ID)
	}
	if name == "linear.comment.created" {
		acting = append(acting, author(d).ID)
	}
	// Before actors: an agent working in Linear as one of them would otherwise
	// start a task with each of its own comments.
	if matches(in.Strings("ignore"), acting...) {
		return false
	}
	if teams := in.Strings("teams"); len(teams) > 0 && !containsFold(teams, teamKey(is)) {
		return false
	}
	// A comment's request names its issue's id, title and team, not its labels.
	if labels := in.Strings("labels"); len(labels) > 0 && !comment &&
		!slices.ContainsFunc(is.Labels, func(l named) bool { return containsFold(labels, l.Name) && added(p, name, l) }) {
		return false
	}
	if fields := in.Strings("fields"); len(fields) > 0 && name == "linear.issue.updated" &&
		!slices.ContainsFunc(changedKeys(p), func(k string) bool { return fieldMatches(fields, k) }) {
		return false
	}
	if keywords := in.Strings("commentKeywords"); len(keywords) > 0 && comment {
		body := strings.ToLower(d.Body)
		if !slices.ContainsFunc(keywords, func(k string) bool { return k != "" && strings.Contains(body, strings.ToLower(k)) }) {
			return false
		}
	}
	// A comment's request does not always say who the issue is assigned to;
	// then Actors alone decides, so only the registration's own people fire.
	if assignee := assigneeID(is); (!comment || assignee != "") && !matches(in.Strings("assignees"), assignee) {
		return false
	}
	return matches(in.Strings("actors"), acting...)
}

// added reports whether an update that changed only the issue's labels added
// this one, so that adding another label to an issue already labelled for the
// agent starts no second task. Any other event, an update that changed more
// than labels (the label then only picks the issue), or labels it cannot tell
// apart, counts as added.
func added(p payload, name string, l named) bool {
	raw, ok := p.UpdatedFrom["labelIds"]
	var before []string
	if name != "linear.issue.updated" || !ok || json.Unmarshal(raw, &before) != nil || l.ID == "" {
		return true
	}
	if slices.ContainsFunc(changedKeys(p), func(k string) bool { return k != "labelIds" && !slices.Contains(bookkeeping, k) }) {
		return true
	}
	return !slices.Contains(before, l.ID)
}

// author is who wrote a comment.
func author(d *data) person {
	if d.User != nil && d.User.ID != "" {
		return *d.User
	}
	return person{ID: d.UserID}
}

func assigneeID(is *issue) string {
	if is.AssigneeID != "" {
		return is.AssigneeID
	}
	if is.Assignee != nil {
		return is.Assignee.ID
	}
	return ""
}

// containsFold reports whether list has s, in any case.
func containsFold(list []string, s string) bool {
	return slices.ContainsFunc(list, func(v string) bool { return strings.EqualFold(v, s) })
}

// matches reports whether one of the ids is in want. Never a name: two people
// can share one, and anybody can change theirs.
func matches(want []string, ids ...string) bool {
	return slices.ContainsFunc(ids, func(id string) bool { return id != "" && slices.Contains(want, id) })
}

// teamKey is the issue's team key, from its team or else its identifier.
func teamKey(is *issue) string {
	if is.Team != nil && is.Team.Key != "" {
		return is.Team.Key
	}
	key, _, _ := strings.Cut(is.Identifier, "-")
	return key
}

// fieldName is how a person calls a changed field: stateId is the status,
// assigneeId the assignee, labelIds the labels.
func fieldName(k string) string {
	if k == "stateId" {
		return "status"
	}
	if s, ok := strings.CutSuffix(k, "Ids"); ok {
		return s + "s"
	}
	s, _ := strings.CutSuffix(k, "Id")
	return s
}

// fieldMatches reports whether a changed field is one of fields, by its own
// name or a person's.
func fieldMatches(fields []string, k string) bool {
	return containsFold(fields, k) || containsFold(fields, fieldName(k)) || (k == "stateId" && containsFold(fields, "state"))
}

func event(name string, p payload, d *data, is *issue) sdk.Out {
	link := issueLink(p, is, strings.HasPrefix(name, "linear.comment."))
	who := ""
	if p.Actor != nil {
		who = p.Actor.Name
	}
	var b strings.Builder
	switch name {
	case "linear.issue.created":
		fmt.Fprintf(&b, "Linear issue %s created", is.Identifier)
	case "linear.issue.updated":
		fmt.Fprintf(&b, "Linear issue %s updated", is.Identifier)
	case "linear.issue.deleted":
		fmt.Fprintf(&b, "Linear issue %s deleted", is.Identifier)
	case "linear.comment.created":
		fmt.Fprintf(&b, "Comment on Linear issue %s", is.Identifier)
		if a := author(d); a.Name != "" {
			who = a.Name
		}
	case "linear.comment.updated":
		fmt.Fprintf(&b, "Comment on Linear issue %s edited", is.Identifier)
	}
	if who != "" {
		fmt.Fprintf(&b, " by %s", who)
	}
	if title := strings.TrimSpace(is.Title); title != "" {
		b.WriteString(": " + cut(title, 512, ""))
	}
	if link != "" {
		b.WriteString("\n" + link)
	}
	if facts := details(is); facts != "" {
		b.WriteString("\n" + facts)
	}
	if name == "linear.issue.updated" {
		if lines := changes(p, is); len(lines) > 0 {
			b.WriteString("\n\nChanged:" + strings.Join(lines, ""))
		}
	}
	if strings.HasPrefix(name, "linear.comment.") {
		if body := strings.TrimSpace(d.Body); body != "" {
			b.WriteString("\n\nComment:\n" + cut(body, maxComment, "\n… (cut; the rest is in Linear)"))
		}
	} else if desc := strings.TrimSpace(is.Description); desc != "" {
		b.WriteString("\n\nDescription:\n" + cut(desc, maxDescription, "\n… (cut; the rest is in Linear)"))
	}

	faq := []sdk.FAQ{{Q: "Which Linear issue?", A: is.Identifier}}
	if link != "" {
		faq = append(faq, sdk.FAQ{Q: "Where is it?", A: link})
	}
	if key := teamKey(is); key != "" {
		faq = append(faq, sdk.FAQ{Q: "Which Linear team?", A: cut(key, maxValue, "…")})
	}
	if is.Parent != nil && is.Parent.Identifier != "" {
		faq = append(faq, sdk.FAQ{Q: "Which parent issue?", A: cut(is.Parent.Identifier, maxValue, "…")})
	}
	if is.State != nil && is.State.Name != "" {
		faq = append(faq, sdk.FAQ{Q: "What is its status?", A: cut(is.State.Name, maxValue, "…")})
	}
	return sdk.Out{Name: name, Subject: subject(is), Payload: b.String(), FAQ: faq}
}

// subject names the issue by its identifier and title.
func subject(is *issue) string {
	s := "Linear issue " + is.Identifier
	if title := strings.TrimSpace(is.Title); title != "" {
		s += ": " + title
	}
	return sdk.Subject(s)
}

// details is the issue's team, status, priority, project, parent, assignee
// and labels, as one line.
func details(is *issue) string {
	var parts []string
	add := func(label, value string) {
		if value != "" {
			parts = append(parts, label+": "+cut(value, maxValue, "…"))
		}
	}
	if is.Team != nil {
		add("Team", is.Team.Name)
	}
	if is.State != nil {
		add("Status", is.State.Name)
	}
	add("Priority", is.PriorityLabel)
	if is.Project != nil {
		add("Project", is.Project.Name)
	}
	if is.Parent != nil && is.Parent.Identifier != "" {
		parent := is.Parent.Identifier
		if t := strings.TrimSpace(is.Parent.Title); t != "" {
			parent += " (" + t + ")"
		}
		add("Parent", parent)
	}
	if is.Assignee != nil {
		add("Assignee", is.Assignee.Name)
	}
	add("Labels", labelNames(is))
	return strings.Join(parts, " · ")
}

func labelNames(is *issue) string {
	names := make([]string, 0, len(is.Labels))
	for _, l := range is.Labels {
		names = append(names, l.Name)
	}
	return strings.Join(names, ", ")
}

// priorities are Linear's names for its priority numbers.
var priorities = []string{"No priority", "Urgent", "High", "Medium", "Low"}

// priorityName is a priority number's name, or n as it is.
func priorityName(n string) string {
	if i, err := strconv.Atoi(n); err == nil && i >= 0 && i < len(priorities) {
		return priorities[i]
	}
	return n
}

// readable are the id fields whose new value the issue names, by what it
// names. An id's old value is no name, so only the new one is shown.
var readable = map[string]func(*issue) string{
	"stateId": func(is *issue) string {
		if is.State == nil {
			return ""
		}
		return is.State.Name
	},
	"assigneeId": func(is *issue) string {
		if is.Assignee == nil {
			return ""
		}
		return is.Assignee.Name
	},
	"projectId": func(is *issue) string {
		if is.Project == nil {
			return ""
		}
		return is.Project.Name
	},
	"parentId": func(is *issue) string {
		if is.Parent == nil {
			return ""
		}
		return is.Parent.Identifier
	},
	"labelIds": labelNames,
}

// changes are the lines that say what an update changed: from the old value
// in updatedFrom to the new one in the issue, where either is readable.
func changes(p payload, is *issue) []string {
	var now map[string]json.RawMessage
	_ = json.Unmarshal(p.Data, &now)
	var lines []string
	keys := slices.DeleteFunc(changedKeys(p), func(k string) bool { return slices.Contains(bookkeeping, k) })
	for i, k := range keys {
		if i == maxChanges {
			lines = append(lines, fmt.Sprintf("\n- and %d more", len(keys)-maxChanges))
			break
		}
		field := cut(fieldName(k), maxValue, "…")
		switch {
		case k == "description":
			// Too long to show twice: the new one is below.
			lines = append(lines, "\n- description")
		case readable[k] != nil:
			lines = append(lines, fmt.Sprintf("\n- %s → %s", field, orNone(cut(readable[k](is), maxValue, "…"))))
		case field != k:
			// Another id: neither value is a name.
			lines = append(lines, "\n- "+field)
		default:
			from, to := scalar(p.UpdatedFrom[k]), scalar(now[k])
			if k == "priority" {
				from, to = priorityName(from), priorityName(to)
			}
			lines = append(lines, fmt.Sprintf("\n- %s: %s → %s", field, orNone(cut(from, maxValue, "…")), orNone(cut(to, maxValue, "…"))))
		}
	}
	return lines
}

// scalar is a JSON string, number or boolean as text, or "".
func scalar(raw json.RawMessage) string {
	var v any
	if json.Unmarshal(raw, &v) != nil {
		return ""
	}
	switch v := v.(type) {
	case string:
		return v
	case float64, bool:
		return strings.TrimSpace(string(raw))
	}
	return ""
}

// issueLink is the page of the event: a comment's own link, else the issue's.
func issueLink(p payload, is *issue, comment bool) string {
	order := []string{is.URL, p.URL}
	if comment {
		order = []string{p.URL, is.URL}
	}
	for _, raw := range order {
		if u := webURL(raw); u != nil {
			return u.String()
		}
	}
	return ""
}

// webURL is raw parsed, or nil when it is no http(s) URL with a host.
func webURL(raw string) *url.URL {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		return nil
	}
	return u
}

func orNone(s string) string {
	if s == "" {
		return "(none)"
	}
	return s
}

// cut shortens s to at most n bytes, on a rune boundary, adding more when
// it does.
func cut(s string, n int, more string) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n] + more
}
