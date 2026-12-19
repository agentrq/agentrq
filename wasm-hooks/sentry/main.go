// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: Apache-2.0

// Command sentry is the built-in hook for a Sentry integration's webhooks. It
// checks Sentry-Hook-Signature and writes events an agent can act on, not
// Sentry's payloads as they come.
package main

import (
	"cmp"
	_ "embed"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/agentrq/agentrq/wasm-hooks/sdk"
)

//go:embed icon.svg
var icon string

var manifest = sdk.Manifest{
	Name:        "sentry",
	Version:     "1.2.0",
	Icon:        sdk.SVGIcon(icon),
	Description: "Issues, errors, issue and metric alerts, and comments. Checks Sentry-Hook-Signature.",
	Inputs: []sdk.Input{
		{Name: "clientSecret", Label: "Client secret of the Sentry integration", Type: "string", Secret: true, FromProvider: true, Required: true},
		{Name: "projects", Label: "Project slugs (empty is every project)", Placeholder: "backend, web", Type: "array", Items: "string"},
	},
	Events: []sdk.Event{
		{Name: "issue.created", Description: "A new issue was created"},
		{Name: "issue.unresolved", Description: "A resolved or archived issue came back"},
		{Name: "issue.assigned", Description: "An issue was assigned"},
		{Name: "issue.resolved", Description: "An issue was resolved"},
		{Name: "issue.archived", Description: "An issue was archived"},
		{Name: "error.created", Description: "An error event was received"},
		{Name: "alert.triggered", Description: "An issue alert rule fired"},
		{Name: "metric_alert.critical", Description: "A metric alert went critical"},
		{Name: "metric_alert.warning", Description: "A metric alert went to warning"},
		{Name: "metric_alert.resolved", Description: "A metric alert was resolved"},
		{Name: "comment.created", Description: "A comment was added to an issue"},
	},
}

func main() { sdk.Main(manifest, handle) }

// id is an id Sentry sends as a string in some payloads and a number in
// others.
type id string

func (i *id) UnmarshalJSON(b []byte) error {
	var s string
	var n json.Number
	if json.Unmarshal(b, &s) == nil {
		*i = id(s)
	} else if json.Unmarshal(b, &n) == nil {
		*i = id(n)
	}
	return nil
}

// event is an error event, as an error or an issue alert carries it.
type event struct {
	EventID string `json:"event_id"`
	IssueID id     `json:"issue_id"`
	Title   string `json:"title"`
	Culprit string `json:"culprit"`
	Level   string `json:"level"`
	URL     string `json:"url"`
	WebURL  string `json:"web_url"`
}

// project is the event's project slug, which its API URL names:
// /api/0/projects/<org>/<project>/events/<id>/.
func (e event) project() string {
	_, rest, ok := strings.Cut(e.URL, "/projects/")
	if !ok {
		return ""
	}
	parts := strings.Split(rest, "/")
	if len(parts) < 2 {
		return ""
	}
	return parts[1]
}

type payload struct {
	Action string `json:"action"`
	Actor  struct {
		Name string `json:"name"`
	} `json:"actor"`
	Data struct {
		Issue *struct {
			ID         id              `json:"id"`
			ShortID    string          `json:"shortId"`
			Title      string          `json:"title"`
			Culprit    string          `json:"culprit"`
			Level      string          `json:"level"`
			Count      id              `json:"count"`
			UserCount  id              `json:"userCount"`
			WebURL     string          `json:"web_url"`
			AssignedTo json.RawMessage `json:"assignedTo"`
			Project    struct {
				Slug string `json:"slug"`
			} `json:"project"`
		} `json:"issue"`
		Error         *event `json:"error"`
		Event         *event `json:"event"`
		TriggeredRule string `json:"triggered_rule"`
		// A metric alert's.
		DescriptionTitle string `json:"description_title"`
		DescriptionText  string `json:"description_text"`
		WebURL           string `json:"web_url"`
		MetricAlert      *struct {
			AlertRule struct {
				Name     string   `json:"name"`
				Projects []string `json:"projects"`
			} `json:"alert_rule"`
		} `json:"metric_alert"`
		// A comment's.
		Comment     *string `json:"comment"`
		CommentID   id      `json:"comment_id"`
		IssueID     id      `json:"issue_id"`
		ProjectSlug string  `json:"project_slug"`
	} `json:"data"`
}

func handle(in sdk.In) sdk.Result {
	if !sdk.ValidHMACSHA256(in.String("clientSecret"), in.Request.Body, in.Request.Header("Sentry-Hook-Signature")) {
		return sdk.Reject("Sentry-Hook-Signature does not match the client secret")
	}
	var p payload
	if err := json.Unmarshal(in.Request.Body, &p); err != nil {
		return sdk.Reject("the body is not JSON")
	}
	ev := toEvent(in.Request.Header("Sentry-Hook-Resource"), p, in.Strings("projects"))
	if ev == nil {
		// installation, an action of no interest, or a project not watched.
		return sdk.Accept()
	}
	ev.DedupKey = cmp.Or(dedupKey(ev.Name, p), sdk.DedupKey(in.Request.Header("Request-ID")))
	return sdk.Accept(*ev)
}

// dedupKey names what an event is about from the signed body: Request-ID is
// not signed, so a body sent again under a new one would otherwise fire
// again. Only what happens once has a key here: an issue made, an error, an
// alert fired by an error, a comment. An issue's later changes and a metric
// alert's carry no mark of which change they are, so they keep Request-ID.
func dedupKey(name string, p payload) string {
	d := p.Data
	switch name {
	case "issue.created":
		return sdk.DedupKey("issue", string(d.Issue.ID), "created")
	case "error.created":
		return sdk.DedupKey("error", d.Error.EventID)
	case "alert.triggered":
		return sdk.DedupKey("alert", d.Event.EventID, d.TriggeredRule)
	case "comment.created":
		return sdk.DedupKey("comment", string(d.CommentID))
	}
	return ""
}

func toEvent(resource string, p payload, projects []string) *sdk.Out {
	d := p.Data
	switch {
	case resource == "issue" && d.Issue != nil:
		is := d.Issue
		if !watched(projects, is.Project.Slug) {
			return nil
		}
		action := p.Action
		if action == "ignored" {
			// What an older Sentry calls archiving an issue.
			action = "archived"
		}
		verb := action
		switch action {
		case "created", "resolved", "archived":
		case "unresolved":
			verb = "unresolved again"
		case "assigned":
			verb = "assigned"
			if to := assignee(is.AssignedTo); to != "" {
				verb += " to " + to
			}
		default:
			return nil
		}
		return &sdk.Out{
			Name:    "issue." + action,
			Subject: sdk.Subject(fmt.Sprintf("Sentry %s: %s", is.ShortID, is.Title)),
			Payload: fmt.Sprintf("Sentry issue %s %s in %s: %s\nCulprit: %s\nLevel: %s, %s event(s), %s user(s)\n%s",
				is.ShortID, verb, is.Project.Slug, is.Title, is.Culprit, is.Level, is.Count, is.UserCount, is.WebURL),
			FAQ: []sdk.FAQ{
				{Q: "Which project?", A: is.Project.Slug},
				{Q: "Which issue?", A: is.WebURL},
				{Q: "What is the issue id?", A: string(is.ID)},
			},
		}
	case resource == "error" && p.Action == "created" && d.Error != nil:
		e := d.Error
		if !watched(projects, e.project()) {
			return nil
		}
		return &sdk.Out{
			Name:    "error.created",
			Subject: sdk.Subject("Sentry error: " + e.Title),
			Payload: describe(e, "Sentry error in "+e.project()),
			FAQ:     eventFAQ(e),
		}
	case resource == "event_alert" && p.Action == "triggered" && d.Event != nil:
		e := d.Event
		if !watched(projects, e.project()) {
			return nil
		}
		return &sdk.Out{
			Name:    "alert.triggered",
			Subject: sdk.Subject(fmt.Sprintf("Sentry alert %s: %s", d.TriggeredRule, e.Title)),
			Payload: describe(e, fmt.Sprintf("Sentry alert %q fired in %s", d.TriggeredRule, e.project())),
			FAQ:     append(eventFAQ(e), sdk.FAQ{Q: "Which alert rule?", A: d.TriggeredRule}),
		}
	case resource == "metric_alert" && d.MetricAlert != nil && slices.Contains([]string{"critical", "warning", "resolved"}, p.Action):
		rule := d.MetricAlert.AlertRule
		if !watched(projects, rule.Projects...) {
			return nil
		}
		return &sdk.Out{
			Name:    "metric_alert." + p.Action,
			Subject: sdk.Subject(fmt.Sprintf("Sentry metric alert %s: %s", p.Action, rule.Name)),
			Payload: fmt.Sprintf("%s\n%s\nProjects: %s\n%s",
				d.DescriptionTitle, d.DescriptionText, strings.Join(rule.Projects, ", "), d.WebURL),
			FAQ: []sdk.FAQ{
				{Q: "Which alert rule?", A: rule.Name},
				{Q: "Which projects?", A: strings.Join(rule.Projects, ", ")},
				{Q: "Where is the alert?", A: d.WebURL},
			},
		}
	case resource == "comment" && p.Action == "created" && d.Comment != nil:
		if !watched(projects, d.ProjectSlug) {
			return nil
		}
		who := cmp.Or(p.Actor.Name, "Someone")
		return &sdk.Out{
			Name:    "comment.created",
			Subject: sdk.Subject(fmt.Sprintf("Sentry comment on %s issue %s", d.ProjectSlug, d.IssueID)),
			Payload: fmt.Sprintf("%s commented on Sentry issue %s in %s:\n%s", who, d.IssueID, d.ProjectSlug, *d.Comment),
			FAQ: []sdk.FAQ{
				{Q: "Which project?", A: d.ProjectSlug},
				{Q: "What is the issue id?", A: string(d.IssueID)},
			},
		}
	}
	return nil
}

func describe(e *event, head string) string {
	return fmt.Sprintf("%s: %s\nCulprit: %s\nLevel: %s\n%s", head, e.Title, e.Culprit, e.Level, e.WebURL)
}

func eventFAQ(e *event) []sdk.FAQ {
	return []sdk.FAQ{
		{Q: "Which project?", A: e.project()},
		{Q: "Which event?", A: e.WebURL},
		{Q: "What is the issue id?", A: string(e.IssueID)},
		{Q: "What is the event id?", A: e.EventID},
	}
}

// assignee is who an issue is assigned to: a user, or a team, by name.
func assignee(raw json.RawMessage) string {
	var to struct {
		Name  string `json:"name"`
		Email string `json:"email"`
	}
	_ = json.Unmarshal(raw, &to)
	if to.Name == "" {
		return to.Email
	}
	return to.Name
}

// watched reports whether one of the projects is watched; no list watches
// every project.
func watched(list []string, projects ...string) bool {
	if len(list) == 0 {
		return true
	}
	for _, p := range projects {
		if slices.Contains(list, p) {
			return true
		}
	}
	return false
}
