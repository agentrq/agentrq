// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: Apache-2.0

// Command jira is the built-in hook for Jira Cloud. It takes a Jira admin
// webhook, signed in X-Hub-Signature, and a Jira Automation "Send web
// request", which cannot sign and sends the secret as a bearer token. It
// writes events an agent can act on, not Jira's payloads as they come.
package main

import (
	"cmp"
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
	Name:        "jira",
	Version:     "1.5.0",
	Icon:        sdk.SVGIcon(icon),
	Description: "Jira Cloud issues and comments, from an admin webhook (checks X-Hub-Signature) or an Automation rule's Send web request (checks a bearer token).",
	Inputs: []sdk.Input{
		{Name: "webhookSecret", Label: "Secret (the webhook's secret, or the rule's Authorization: Bearer token)", Type: "string", Secret: true, Required: true},
		{Name: "assignees", Label: "Assignees: Jira account ids; the issue must be assigned to one", Placeholder: "5b10ac8d82e05b22cc7d4ef5", Type: "array", Items: "string", Required: true},
		{Name: "actors", Label: "Actors: Jira account ids; one must have run the rule, changed the issue or commented", Placeholder: "5b10ac8d82e05b22cc7d4ef5", Type: "array", Items: "string", Required: true},
		{Name: "projects", Label: "Project keys, such as ABC (empty is every project)", Placeholder: "ABC, OPS", Type: "array", Items: "string"},
		{Name: "labels", Label: "Labels; the issue must have one (empty is any issue)", Placeholder: "bug, backend", Type: "array", Items: "string"},
		{Name: "ignore", Label: "Ignore: Jira account ids whose own changes and comments never fire, such as the agent's", Placeholder: "712020:5c8f3d2a-9b1e-4c6d-8f7a-2e4b6d8a0c1f", Type: "array", Items: "string"},
		{Name: "fields", Label: "Changed fields; an update must change one (empty is any change)", Placeholder: "status, assignee", Type: "array", Items: "string"},
		{Name: "commentKeywords", Label: "Comment keywords; a comment must contain one (empty is any comment)", Placeholder: "/agent", Type: "array", Items: "string"},
		{Name: "site", Label: "Jira site, for the issue's link; an Automation rule's request does not name it", Placeholder: "https://acme.atlassian.net", Type: "string"},
	},
	Events: []sdk.Event{
		{Name: "jira.issue.sent", Description: "An Automation rule sent an issue, such as from a manual \"Send to AgentRQ\" action"},
		{Name: "jira.issue.created", Description: "An issue was created"},
		{Name: "jira.issue.updated", Description: "An issue was updated; the payload says what changed"},
		{Name: "jira.issue.deleted", Description: "An issue was deleted"},
		{Name: "jira.comment.created", Description: "A comment was added to an issue"},
		{Name: "jira.comment.updated", Description: "A comment on an issue was edited"},
	},
}

// Most bytes of an issue's description and of a comment an event carries.
// The server's payload limit is 64 KiB unless its operator lowers it.
const (
	maxDescription = 8 << 10
	maxComment     = 4 << 10
	maxValue       = 200
	maxChanges     = 20
	// sendWindow is how close, in milliseconds, two sends of one issue must
	// be for the second to count as a double click.
	sendWindow = 10_000
)

func main() { sdk.Main(manifest, handle) }

type person struct {
	AccountID   string `json:"accountId"`
	DisplayName string `json:"displayName"`
}

type named struct {
	Key  string `json:"key"`
	Name string `json:"name"`
}

type issue struct {
	ID     string `json:"id"`
	Self   string `json:"self"`
	Key    string `json:"key"`
	Fields struct {
		Summary     string          `json:"summary"`
		Description json.RawMessage `json:"description"`
		IssueType   *named          `json:"issuetype"`
		Priority    *named          `json:"priority"`
		Status      *named          `json:"status"`
		Project     *named          `json:"project"`
		Reporter    *person         `json:"reporter"`
		Assignee    *person         `json:"assignee"`
		Labels      []string        `json:"labels"`
		Parent      *struct {
			Key    string `json:"key"`
			Fields struct {
				Summary string `json:"summary"`
			} `json:"fields"`
		} `json:"parent"`
		Attachment []json.RawMessage `json:"attachment"`
	} `json:"fields"`
}

type payload struct {
	WebhookEvent string `json:"webhookEvent"`
	// IssueEventType is Jira's own name for what happened, such as
	// issue_commented on the jira:issue_updated a comment also sends.
	IssueEventType string  `json:"issue_event_type_name"`
	Timestamp      int64   `json:"timestamp"`
	User           *person `json:"user"`
	Issue          *issue  `json:"issue"`
	Comment        *struct {
		ID           string          `json:"id"`
		Body         json.RawMessage `json:"body"`
		Author       *person         `json:"author"`
		UpdateAuthor *person         `json:"updateAuthor"`
	} `json:"comment"`
	Changelog *struct {
		Items []change `json:"items"`
	} `json:"changelog"`
}

type change struct {
	Field      string `json:"field"`
	FromString string `json:"fromString"`
	ToString   string `json:"toString"`
}

func handle(in sdk.In) sdk.Result {
	if reason := authentic(in); reason != "" {
		return sdk.Reject(reason)
	}
	// The server takes an empty list as set; without them every issue Jira
	// sends would pass.
	for _, input := range []string{"assignees", "actors"} {
		if len(slices.DeleteFunc(in.Strings(input), func(id string) bool { return id == "" })) == 0 {
			return sdk.Reject("the registration's " + input + " is empty: give at least one Jira account id")
		}
	}
	var p payload
	if err := json.Unmarshal(in.Request.Body, &p); err != nil {
		return sdk.Reject("the body is not JSON")
	}
	name := eventName(p)
	if name == "" {
		return sdk.Accept()
	}
	if !wanted(in, p, name) {
		return sdk.Accept()
	}
	ev := event(name, p, in.String("site"))
	ev.DedupKey = cmp.Or(dedupKey(name, p), sdk.DedupKey(in.Request.Header("X-Atlassian-Webhook-Identifier")))
	return sdk.Accept(ev)
}

// dedupKey names what an event is about from the signed body: the
// identifier header is not signed, so a body sent again under a new one would
// otherwise fire again. A webhook's is its event, issue, comment and Jira's
// timestamp of it, which a retry repeats. "" when the body has no timestamp.
func dedupKey(name string, p payload) string {
	if p.Timestamp <= 0 {
		return ""
	}
	if name == "jira.issue.sent" {
		// A rule's request is not signed, but a double click would make two
		// tasks; the issue and the window of Jira's timestamp make one key.
		return sdk.DedupKey("sent", p.Issue.Key, strconv.FormatInt(p.Timestamp/sendWindow, 10))
	}
	comment := "-"
	if p.Comment != nil && p.Comment.ID != "" {
		comment = p.Comment.ID
	}
	return sdk.DedupKey(p.WebhookEvent, cmp.Or(p.Issue.ID, p.Issue.Key), comment, strconv.FormatInt(p.Timestamp, 10))
}

// authentic says why a request is not genuine, or "". A Jira webhook signs
// its body; an Automation rule cannot, so it sends the secret itself.
func authentic(in sdk.In) string {
	secret := in.String("webhookSecret")
	if secret == "" {
		return "the registration has no secret"
	}
	if sig := in.Request.Header("X-Hub-Signature"); sig != "" {
		hex, ok := strings.CutPrefix(sig, "sha256=")
		if !ok || !sdk.ValidHMACSHA256(secret, in.Request.Body, hex) {
			return "X-Hub-Signature does not match the webhook secret"
		}
		return ""
	}
	if !sdk.Equal("Bearer "+secret, in.Request.Header("Authorization")) {
		return "neither an X-Hub-Signature nor an Authorization: Bearer header with the secret"
	}
	return ""
}

// webhookEvents maps the webhook events the hook takes to its own.
// Issue links are not taken: their body names no issue to filter on.
var webhookEvents = map[string]string{
	"jira:issue_created": "jira.issue.created",
	"jira:issue_updated": "jira.issue.updated",
	"jira:issue_deleted": "jira.issue.deleted",
	"comment_created":    "jira.comment.created",
	"comment_updated":    "jira.comment.updated",
}

// eventName is the event a body stands for, or "" for one of no interest.
func eventName(p payload) string {
	hasIssue := p.Issue != nil && p.Issue.Key != ""
	switch p.WebhookEvent {
	case "jira:issue_updated":
		// A comment added, edited or deleted is also sent as an update that
		// changes nothing; the comment's own event stands for it, so taking
		// both would start two tasks.
		if hasIssue && !strings.HasPrefix(p.IssueEventType, "issue_comment") {
			return webhookEvents[p.WebhookEvent]
		}
	case "jira:issue_created", "jira:issue_deleted", "comment_created", "comment_updated":
		if hasIssue {
			return webhookEvents[p.WebhookEvent]
		}
	case "":
		// An Automation rule's "Work item data (Jira format)". Not its
		// "(Automation format)", the bare issue: it names nobody who acted.
		if hasIssue {
			return "jira.issue.sent"
		}
	}
	return ""
}

// wanted reports whether an issue passes the registration's filters.
func wanted(in sdk.In, p payload, name string) bool {
	is := p.Issue
	acting := []*person{p.User}
	if p.Comment != nil {
		if name == "jira.comment.updated" {
			acting = append(acting, p.Comment.UpdateAuthor)
		} else {
			acting = append(acting, p.Comment.Author)
		}
	}
	// Before actors: an agent working in Jira as one of them would otherwise
	// start a task with each of its own comments.
	if matches(in.Strings("ignore"), acting...) {
		return false
	}
	if projects := in.Strings("projects"); len(projects) > 0 {
		key := projectKey(is)
		if !containsFold(projects, key) {
			return false
		}
	}
	if labels := in.Strings("labels"); len(labels) > 0 &&
		!slices.ContainsFunc(is.Fields.Labels, func(l string) bool { return containsFold(labels, l) }) {
		return false
	}
	if fields := in.Strings("fields"); len(fields) > 0 && name == "jira.issue.updated" &&
		(p.Changelog == nil || !slices.ContainsFunc(p.Changelog.Items, func(c change) bool { return containsFold(fields, c.Field) })) {
		return false
	}
	if keywords := in.Strings("commentKeywords"); len(keywords) > 0 && strings.HasPrefix(name, "jira.comment.") {
		body := ""
		if p.Comment != nil {
			body = strings.ToLower(text(p.Comment.Body))
		}
		if !slices.ContainsFunc(keywords, func(k string) bool { return k != "" && strings.Contains(body, strings.ToLower(k)) }) {
			return false
		}
	}
	if !matches(in.Strings("assignees"), is.Fields.Assignee) {
		return false
	}
	return matches(in.Strings("actors"), acting...)
}

// containsFold reports whether list has s, in any case.
func containsFold(list []string, s string) bool {
	return slices.ContainsFunc(list, func(v string) bool { return strings.EqualFold(v, s) })
}

// matches reports whether one of the people's account ids is in want. Never
// a display name: two people can share one, and anybody can change theirs.
func matches(want []string, people ...*person) bool {
	for _, u := range people {
		if u != nil && u.AccountID != "" && slices.Contains(want, u.AccountID) {
			return true
		}
	}
	return false
}

// projectKey is the issue's project key, from its fields or else its key.
func projectKey(is *issue) string {
	if is.Fields.Project != nil && is.Fields.Project.Key != "" {
		return is.Fields.Project.Key
	}
	key, _, _ := strings.Cut(is.Key, "-")
	return key
}

func event(name string, p payload, site string) sdk.Out {
	is := p.Issue
	link := browseURL(is, site)
	var b strings.Builder
	switch name {
	case "jira.issue.sent":
		fmt.Fprintf(&b, "Jira issue %s sent", is.Key)
		if p.User != nil && p.User.DisplayName != "" {
			fmt.Fprintf(&b, " by %s", p.User.DisplayName)
		}
	case "jira.issue.created":
		fmt.Fprintf(&b, "Jira issue %s created", is.Key)
		if p.User != nil && p.User.DisplayName != "" {
			fmt.Fprintf(&b, " by %s", p.User.DisplayName)
		}
	case "jira.issue.updated":
		fmt.Fprintf(&b, "Jira issue %s updated", is.Key)
		if p.User != nil && p.User.DisplayName != "" {
			fmt.Fprintf(&b, " by %s", p.User.DisplayName)
		}
	case "jira.issue.deleted":
		fmt.Fprintf(&b, "Jira issue %s deleted", is.Key)
		if p.User != nil && p.User.DisplayName != "" {
			fmt.Fprintf(&b, " by %s", p.User.DisplayName)
		}
	case "jira.comment.created":
		fmt.Fprintf(&b, "Comment on Jira issue %s", is.Key)
		if p.Comment != nil && p.Comment.Author != nil && p.Comment.Author.DisplayName != "" {
			fmt.Fprintf(&b, " by %s", p.Comment.Author.DisplayName)
		}
	case "jira.comment.updated":
		fmt.Fprintf(&b, "Comment on Jira issue %s edited", is.Key)
		if p.Comment != nil && p.Comment.UpdateAuthor != nil && p.Comment.UpdateAuthor.DisplayName != "" {
			fmt.Fprintf(&b, " by %s", p.Comment.UpdateAuthor.DisplayName)
		}
	}
	fmt.Fprintf(&b, ": %s", cut(is.Fields.Summary, 512, ""))
	if link != "" {
		b.WriteString("\n" + link)
	}
	if facts := details(is); facts != "" {
		b.WriteString("\n" + facts)
	}
	if name == "jira.issue.updated" && p.Changelog != nil && len(p.Changelog.Items) > 0 {
		b.WriteString("\n\nChanged:")
		for i, c := range p.Changelog.Items {
			if i == maxChanges {
				fmt.Fprintf(&b, "\n- and %d more", len(p.Changelog.Items)-maxChanges)
				break
			}
			fmt.Fprintf(&b, "\n- %s: %s → %s", cut(c.Field, maxValue, "…"), orNone(cut(c.FromString, maxValue, "…")), orNone(cut(c.ToString, maxValue, "…")))
		}
	}
	if strings.HasPrefix(name, "jira.comment.") && p.Comment != nil {
		if body := text(p.Comment.Body); body != "" {
			b.WriteString("\n\nComment:\n" + cut(body, maxComment, "\n… (cut; the rest is in Jira)"))
		}
	} else if desc := text(is.Fields.Description); desc != "" {
		b.WriteString("\n\nDescription:\n" + cut(desc, maxDescription, "\n… (cut; the rest is in Jira)"))
	}

	faq := []sdk.FAQ{{Q: "Which Jira issue?", A: is.Key}}
	if link != "" {
		faq = append(faq, sdk.FAQ{Q: "Where is it?", A: link})
	}
	if key := projectKey(is); key != "" {
		faq = append(faq, sdk.FAQ{Q: "Which Jira project?", A: key})
	}
	f := is.Fields
	if f.Parent != nil && f.Parent.Key != "" {
		faq = append(faq, sdk.FAQ{Q: "Which parent issue?", A: cut(f.Parent.Key, maxValue, "…")})
	}
	if f.IssueType != nil && f.IssueType.Name != "" {
		faq = append(faq, sdk.FAQ{Q: "What type of issue?", A: cut(f.IssueType.Name, maxValue, "…")})
	}
	if f.Status != nil && f.Status.Name != "" {
		faq = append(faq, sdk.FAQ{Q: "What is its status?", A: cut(f.Status.Name, maxValue, "…")})
	}
	return sdk.Out{Name: name, Subject: subject(is), Payload: b.String(), FAQ: faq}
}

// subject names the issue by its key and summary, or is empty when the issue
// has no key, so the task is named after the event instead.
func subject(is *issue) string {
	if is.Key == "" {
		return ""
	}
	s := "Jira issue " + is.Key
	if summary := strings.TrimSpace(is.Fields.Summary); summary != "" {
		s += ": " + summary
	}
	return sdk.Subject(s)
}

// details is the issue's type, priority, status, parent, people, labels and
// attachments, as one line.
func details(is *issue) string {
	f := is.Fields
	var parts []string
	add := func(label, value string) {
		if value != "" {
			parts = append(parts, label+": "+cut(value, maxValue, "…"))
		}
	}
	if f.IssueType != nil {
		add("Type", f.IssueType.Name)
	}
	if f.Priority != nil {
		add("Priority", f.Priority.Name)
	}
	if f.Status != nil {
		add("Status", f.Status.Name)
	}
	if f.Parent != nil && f.Parent.Key != "" {
		parent := f.Parent.Key
		if s := strings.TrimSpace(f.Parent.Fields.Summary); s != "" {
			parent += " (" + s + ")"
		}
		add("Parent", parent)
	}
	if f.Reporter != nil {
		add("Reporter", f.Reporter.DisplayName)
	}
	if f.Assignee != nil {
		add("Assignee", f.Assignee.DisplayName)
	}
	add("Labels", strings.Join(f.Labels, ", "))
	if n := len(f.Attachment); n > 0 {
		add("Attachments", strconv.Itoa(n)+" (see Jira)")
	}
	return strings.Join(parts, " · ")
}

// browseURL is the issue's page, on the registration's site or else the one
// its REST self link names. An Automation rule's self link names Atlassian's
// internal host instead, which is no page to open: no link beats that one.
func browseURL(is *issue, site string) string {
	if is.Key == "" {
		return ""
	}
	if site = strings.TrimSpace(site); site != "" && !strings.Contains(site, "://") {
		site = "https://" + site
	}
	u := siteOf(site)
	if u == nil {
		u = siteOf(is.Self)
		if u == nil {
			return ""
		}
		if host := strings.ToLower(u.Hostname()); host == "atl-paas.net" || strings.HasSuffix(host, ".atl-paas.net") {
			return ""
		}
	}
	return (&url.URL{Scheme: u.Scheme, Host: u.Host, Path: "/browse/" + is.Key}).String()
}

// siteOf is raw parsed, or nil when it is no http(s) URL with a host. Only
// its scheme and host are used, so a page's address copied from Jira works.
func siteOf(raw string) *url.URL {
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
