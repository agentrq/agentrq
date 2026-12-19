// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strconv"
	"strings"
	"testing"

	"github.com/agentrq/agentrq/wasm-hooks/sdk"
)

const secret = "It's a Secret to Everybody"

// webhook is a Jira admin webhook's delivery, signed.
func webhook(body string) sdk.In {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(body))
	return sdk.In{
		Inputs: inputs(),
		Request: sdk.Request{Body: []byte(body), Headers: map[string][]string{
			"x-hub-signature":                {"sha256=" + hex.EncodeToString(mac.Sum(nil))},
			"x-atlassian-webhook-identifier": {"w-1"},
		}},
	}
}

// automation is an Automation rule's Send web request, with the bearer token.
func automation(body string) sdk.In {
	return sdk.In{
		Inputs:  inputs(),
		Request: sdk.Request{Body: []byte(body), Headers: map[string][]string{"authorization": {"Bearer " + secret}}},
	}
}

// inputs are a registration's: the secret, the assignee and who may act.
func inputs() map[string]json.RawMessage {
	return map[string]json.RawMessage{
		"webhookSecret": json.RawMessage(`"It's a Secret to Everybody"`),
		"assignees":     json.RawMessage(`["a-1"]`),
		"actors":        json.RawMessage(`["u-1","c-1"]`),
	}
}

// mine is the registration's assignee, for a body's fields.
const mine = `"assignee":{"accountId":"a-1"}`

func with(in sdk.In, input string, values ...string) sdk.In {
	in.Inputs[input], _ = json.Marshal(values)
	return in
}

const issueJSON = `{"self":"https://acme.atlassian.net/rest/api/2/issue/10001","key":"ABC-7","fields":{"summary":"Login fails","description":"Steps:\n1. open","issuetype":{"name":"Bug"},"priority":{"name":"High"},"status":{"name":"To Do"},"project":{"key":"ABC","name":"Alpha"},"reporter":{"accountId":"r-1","displayName":"Rae"},"assignee":{"accountId":"a-1","displayName":"Ada"},"labels":["agentrq","web"]}}`

const actor = `"user":{"accountId":"u-1","displayName":"Uma"}`

func one(t *testing.T, res sdk.Result) sdk.Out {
	t.Helper()
	if !res.Accept || len(res.Events) != 1 {
		t.Fatalf("result = %+v, want one event", res)
	}
	declared := false
	for _, e := range manifest.Events {
		declared = declared || e.Name == res.Events[0].Name
	}
	if !declared {
		t.Errorf("%q is not in the manifest", res.Events[0].Name)
	}
	return res.Events[0]
}

func none(t *testing.T, res sdk.Result) {
	t.Helper()
	if !res.Accept || len(res.Events) != 0 {
		t.Errorf("result = %+v, want accepted with no event", res)
	}
}

func rejected(t *testing.T, res sdk.Result, why string) {
	t.Helper()
	if res.Accept || res.Reason == "" {
		t.Errorf("%s was accepted: %+v", why, res)
	}
}

// Atlassian's own example: this secret and body sign to this value.
func TestAtlassiansSignatureExample(t *testing.T) {
	if !sdk.ValidHMACSHA256(secret, []byte("Hello World!"), "a4771c39fbe90f317c7824e83ddef3caae9cb3d976c214ace1f2937e133263c9") {
		t.Fatal("the documented signature does not verify")
	}
}

func TestTheSecretIsChecked(t *testing.T) {
	body := `{"webhookEvent":"jira:issue_created",` + actor + `,"issue":` + issueJSON + `}`

	in := webhook(body)
	in.Request.Body = []byte(strings.Replace(body, "Login", "Logout", 1))
	rejected(t, handle(in), "a body that does not match its signature")

	in = webhook(body)
	in.Request.Headers["x-hub-signature"] = []string{"sha1=abc"}
	rejected(t, handle(in), "a signature without sha256=")

	// A signature is checked even when a token comes with it.
	in = webhook(body)
	in.Request.Headers["x-hub-signature"] = []string{"sha256=00"}
	in.Request.Headers["authorization"] = []string{"Bearer " + secret}
	rejected(t, handle(in), "a wrong signature with the right token")

	in = webhook(body)
	in.Inputs["webhookSecret"] = json.RawMessage(`"other"`)
	rejected(t, handle(in), "another secret")

	in = automation(body)
	in.Request.Headers["authorization"] = []string{"Bearer nope"}
	rejected(t, handle(in), "a wrong token")

	in = automation(body)
	in.Request.Headers["authorization"] = []string{secret}
	rejected(t, handle(in), "a token without Bearer")

	in = automation(body)
	delete(in.Request.Headers, "authorization")
	rejected(t, handle(in), "a request with neither")

	in = automation(body)
	in.Inputs["webhookSecret"] = json.RawMessage(`""`)
	in.Request.Headers["authorization"] = []string{"Bearer "}
	rejected(t, handle(in), "an empty secret")

	rejected(t, handle(webhook(`not json`)), "a body that is not JSON")
	one(t, handle(webhook(body)))
	one(t, handle(automation(body)))
}

func TestIssueCreated(t *testing.T) {
	e := one(t, handle(webhook(`{"webhookEvent":"jira:issue_created",`+actor+`,"issue":`+issueJSON+`}`)))
	want := "Jira issue ABC-7 created by Uma: Login fails\n" +
		"https://acme.atlassian.net/browse/ABC-7\n" +
		"Type: Bug · Priority: High · Status: To Do · Reporter: Rae · Assignee: Ada · Labels: agentrq, web\n\n" +
		"Description:\nSteps:\n1. open"
	if e.Name != "jira.issue.created" || e.Payload != want || e.DedupKey != "w-1" {
		t.Errorf("event = %+v\nwant payload %q", e, want)
	}
	if want := "Jira issue ABC-7: Login fails"; e.Subject != want {
		t.Errorf("the hook gave the subject %q, want %q", e.Subject, want)
	}
	wantFAQ := []sdk.FAQ{
		{Q: "Which Jira issue?", A: "ABC-7"},
		{Q: "Where is it?", A: "https://acme.atlassian.net/browse/ABC-7"},
		{Q: "Which Jira project?", A: "ABC"},
		{Q: "What type of issue?", A: "Bug"},
		{Q: "What is its status?", A: "To Do"},
	}
	if len(e.FAQ) != len(wantFAQ) {
		t.Fatalf("faq = %+v", e.FAQ)
	}
	for i := range wantFAQ {
		if e.FAQ[i] != wantFAQ[i] {
			t.Errorf("faq[%d] = %+v, want %+v", i, e.FAQ[i], wantFAQ[i])
		}
	}
}

func TestIssueUpdatedSaysWhatChanged(t *testing.T) {
	e := one(t, handle(webhook(`{"webhookEvent":"jira:issue_updated",`+actor+`,"issue":`+issueJSON+
		`,"changelog":{"items":[{"field":"status","fromString":"To Do","toString":"In Progress"},{"field":"labels","fromString":"","toString":"agentrq"}]}}`)))
	if e.Name != "jira.issue.updated" ||
		!strings.HasPrefix(e.Payload.(string), "Jira issue ABC-7 updated by Uma: Login fails\n") ||
		!strings.Contains(e.Payload.(string), "\n\nChanged:\n- status: To Do → In Progress\n- labels: (none) → agentrq\n\nDescription:") {
		t.Errorf("event = %+v", e)
	}

	var items []string
	for range maxChanges + 3 {
		items = append(items, `{"field":"x","fromString":"a","toString":"b"}`)
	}
	e = one(t, handle(webhook(`{"webhookEvent":"jira:issue_updated","user":{"accountId":"u-1"},"issue":`+issueJSON+`,"changelog":{"items":[`+strings.Join(items, ",")+`]}}`)))
	if p := e.Payload.(string); strings.Count(p, "\n- x: a → b") != maxChanges || !strings.Contains(p, "\n- and 3 more") ||
		!strings.HasPrefix(p, "Jira issue ABC-7 updated: ") {
		t.Errorf("long changelog = %q", p)
	}
}

func TestCommentCreated(t *testing.T) {
	body := `{"webhookEvent":"comment_created","comment":{"body":{"type":"doc","version":1,"content":[{"type":"paragraph","content":[{"type":"text","text":"Can an agent take this?"}]}]},"author":{"accountId":"c-1","displayName":"Cy"}},"issue":` + issueJSON + `}`
	e := one(t, handle(webhook(body)))
	want := "Comment on Jira issue ABC-7 by Cy: Login fails\nhttps://acme.atlassian.net/browse/ABC-7\n" +
		"Type: Bug · Priority: High · Status: To Do · Reporter: Rae · Assignee: Ada · Labels: agentrq, web\n\n" +
		"Comment:\nCan an agent take this?"
	if e.Name != "jira.comment.created" || e.Payload != want {
		t.Errorf("event = %+v\nwant payload %q", e, want)
	}
	e = one(t, handle(webhook(`{"webhookEvent":"comment_created","comment":{"body":"","author":{"accountId":"c-1"}},"issue":{"key":"ABC-8","fields":{"summary":"S",`+mine+`}}}`)))
	if e.Payload != "Comment on Jira issue ABC-8: S" {
		t.Errorf("an empty comment = %q", e.Payload)
	}
	if want := "Jira issue ABC-8: S"; e.Subject != want {
		t.Errorf("a comment's event has the subject %q, want the issue's %q", e.Subject, want)
	}
}

func TestAnIssueWithoutAKeyHasNoSubject(t *testing.T) {
	if got := subject(&issue{}); got != "" {
		t.Errorf("an issue without a key has the subject %q, want none", got)
	}
}

func TestTheSubjectNamesTheIssueWithoutAnEmptySummary(t *testing.T) {
	e := one(t, handle(webhook(`{"webhookEvent":"comment_created","comment":{"body":"","author":{"accountId":"c-1"}},"issue":{"key":"ABC-9","fields":{"summary":"  ",`+mine+`}}}`)))
	if want := "Jira issue ABC-9"; e.Subject != want {
		t.Errorf("an issue with a blank summary has the subject %q, want %q", e.Subject, want)
	}
}

func TestEventsOfNoInterest(t *testing.T) {
	none(t, handle(webhook(`{"webhookEvent":"comment_deleted",`+actor+`,"issue":`+issueJSON+`}`)))
	none(t, handle(webhook(`{"webhookEvent":"issuelink_created",`+actor+`,"issueLink":{"id":1}}`)))
	none(t, handle(webhook(`{"webhookEvent":"jira:issue_created"}`)))
	none(t, handle(webhook(`{"webhookEvent":"jira:issue_created","issue":{"fields":{}}}`)))
	none(t, handle(automation(`{}`)))
	none(t, handle(automation(`{"key":"ABC-7"}`)))
	none(t, handle(automation(`{"issue":{"fields":{"summary":"no key"}}}`)))
	// "Work item data (Automation format)" is the bare issue, naming nobody
	// who acted.
	none(t, handle(automation(issueJSON)))
}

func TestAutomationSendsAnIssue(t *testing.T) {
	// "Work item data (Jira format)" wraps the issue, with who ran the rule.
	e := one(t, handle(automation(`{"timestamp":1,`+actor+`,"issue":`+issueJSON+`}`)))
	if e.Name != "jira.issue.sent" || !strings.HasPrefix(e.Payload.(string), "Jira issue ABC-7 sent by Uma: Login fails\nhttps://acme.atlassian.net/browse/ABC-7\n") ||
		e.DedupKey != "sent:ABC-7:0" {
		t.Errorf("Jira format = %+v", e)
	}
	if !strings.HasSuffix(e.Payload.(string), "Description:\nSteps:\n1. open") {
		t.Errorf("Jira format = %+v", e)
	}
}

// sent is an Automation rule's request for an issue of these fields, run by
// the registration's actor.
func sent(fields string) sdk.In {
	return automation(`{` + actor + `,"issue":{"key":"ABC-1","fields":{` + fields + `}}}`)
}

func TestFilters(t *testing.T) {
	created := func() sdk.In {
		return webhook(`{"webhookEvent":"jira:issue_created",` + actor + `,"issue":` + issueJSON + `}`)
	}
	one(t, handle(with(created(), "projects", "XYZ", "abc")))
	none(t, handle(with(created(), "projects", "XYZ")))
	// Without a project field, the key's prefix is the project.
	one(t, handle(with(sent(`"summary":"S",`+mine), "projects", "ABC")))
	none(t, handle(with(sent(`"summary":"S",`+mine), "projects", "AB")))

	one(t, handle(with(created(), "labels", "ops", "agentrq")))
	one(t, handle(with(created(), "labels", "AgentRQ"))) // like a project key, in any case
	none(t, handle(with(created(), "labels", "agent")))
	none(t, handle(with(sent(mine), "labels", "agentrq")))

	one(t, handle(with(created(), "assignees", "z-9", "a-1")))
	none(t, handle(with(created(), "assignees", "Ada"))) // never by name
	none(t, handle(with(created(), "assignees", "u-1"))) // who acted is not the assignee
	none(t, handle(with(sent(`"assignee":null`), "assignees", "a-1")))
	none(t, handle(with(sent(`"assignee":{"displayName":"Ada"}`), "assignees", "a-1")))

	one(t, handle(with(created(), "actors", "u-1")))
	none(t, handle(with(created(), "actors", "Uma"))) // never by name
	none(t, handle(with(created(), "actors", "a-1"))) // the assignee did not act
	comment := `{"webhookEvent":"comment_created","comment":{"body":"hi","author":{"accountId":"c-1","displayName":"Cy"}},"issue":{"key":"ABC-1","fields":{` + mine + `}}}`
	one(t, handle(with(webhook(comment), "actors", "c-1")))
	none(t, handle(with(webhook(`{"webhookEvent":"comment_created","comment":{"body":"hi"},"issue":{"key":"ABC-1","fields":{`+mine+`}}}`), "actors", "c-1")))
	none(t, handle(with(automation(`{"issue":{"key":"ABC-1","fields":{`+mine+`}}}`), "actors", "u-1")))

	in := with(with(with(created(), "projects", "ABC"), "labels", "web"), "assignees", "a-1")
	one(t, handle(with(in, "actors", "u-1")))
	none(t, handle(with(in, "actors", "z-9")))
}

// The server takes an empty list as set, so the hook refuses one: without
// assignees and actors, every issue Jira sends would pass.
func TestAssigneesAndActorsAreRequired(t *testing.T) {
	body := `{"webhookEvent":"jira:issue_created",` + actor + `,"issue":` + issueJSON + `}`
	for _, input := range []string{"assignees", "actors"} {
		for _, value := range []string{`[]`, `[""]`, `null`, ``} {
			in := webhook(body)
			in.Inputs[input] = json.RawMessage(value)
			if value == `` {
				delete(in.Inputs, input)
			}
			res := handle(in)
			if res.Accept || res.Reason != "the registration's "+input+" is empty: give at least one Jira account id" {
				t.Errorf("%s %s = %+v", input, value, res)
			}
		}
		required := false
		for _, in := range manifest.Inputs {
			required = required || (in.Name == input && in.Required)
		}
		if !required {
			t.Errorf("%s is not required", input)
		}
	}
}

func TestDedupKey(t *testing.T) {
	in := webhook(`{"webhookEvent":"jira:issue_created",` + actor + `,"issue":` + issueJSON + `}`)
	in.Request.Headers["x-atlassian-webhook-identifier"] = []string{strings.Repeat("x", 256)}
	if e := one(t, handle(in)); len(e.DedupKey) > sdk.MaxDedupKeyLength || !strings.HasPrefix(e.DedupKey, "sha256:") {
		t.Errorf("an over-long identifier gave the key %q", e.DedupKey)
	}
}

func TestTheLinkComesFromSelf(t *testing.T) {
	for self, want := range map[string]string{
		"https://acme.atlassian.net/rest/api/3/issue/1": "https://acme.atlassian.net/browse/ABC-7",
		"http://jira.local:8080/rest/api/2/issue/1":     "http://jira.local:8080/browse/ABC-7",
		"javascript:alert(1)":                           "",
		"/rest/api/2/issue/1":                           "",
		"":                                              "",
		"https://%zz":                                   "",
		// Atlassian's internal host, which an Automation rule's self names.
		"https://jira-prod-eu-104-2.prod.atl-paas.net/rest/api/2/issue/1": "",
		"https://ATL-PAAS.NET/rest/api/2/issue/1":                         "",
		"https://not-atl-paas.net/rest/api/2/issue/1":                     "https://not-atl-paas.net/browse/ABC-7",
	} {
		if got := browseURL(&issue{Self: self, Key: "ABC-7"}, ""); got != want {
			t.Errorf("browseURL(%q) = %q, want %q", self, got, want)
		}
	}
	if got := browseURL(&issue{Self: "https://acme.atlassian.net/x"}, "https://acme.atlassian.net"); got != "" {
		t.Errorf("no key = %q", got)
	}
	e := one(t, handle(automation(`{"user":{"accountId":"u-1"},"issue":{"key":"ABC-1","fields":{"summary":"S",`+mine+`}}}`)))
	if e.Payload != "Jira issue ABC-1 sent: S" || len(e.FAQ) != 2 || e.DedupKey != "" {
		t.Errorf("an issue with no link or details = %+v", e)
	}
}

// The registration's site names the issue's page whatever self says, since an
// Automation rule's self names Atlassian's internal host (#1663).
func TestTheSiteNamesTheLink(t *testing.T) {
	internal := "https://jira-prod-eu-104-2.prod.atl-paas.net/rest/api/2/issue/1"
	for site, want := range map[string]string{
		"https://acme.atlassian.net":                    "https://acme.atlassian.net/browse/ABC-7",
		"  acme.atlassian.net  ":                        "https://acme.atlassian.net/browse/ABC-7",
		"https://acme.atlassian.net/jira/your-work?x=1": "https://acme.atlassian.net/browse/ABC-7",
		"http://jira.local:8080/":                       "http://jira.local:8080/browse/ABC-7",
		"javascript:alert(1)":                           "",
		"https://":                                      "",
		"":                                              "",
	} {
		if got := browseURL(&issue{Self: internal, Key: "ABC-7"}, site); got != want {
			t.Errorf("site %q gave %q, want %q", site, got, want)
		}
	}
	if got := browseURL(&issue{Self: "https://other.atlassian.net/rest/api/2/issue/1", Key: "ABC-7"}, "acme.atlassian.net"); got != "https://acme.atlassian.net/browse/ABC-7" {
		t.Errorf("self beat the registration's site: %q", got)
	}
	// A site that is no URL leaves the link to self.
	if got := browseURL(&issue{Self: "https://acme.atlassian.net/rest/api/2/issue/1", Key: "ABC-7"}, "javascript:alert(1)"); got != "https://acme.atlassian.net/browse/ABC-7" {
		t.Errorf("a site that is no URL gave %q", got)
	}

	body := `{"timestamp":1,` + actor + `,"issue":{"self":"` + internal + `","key":"ABC-7","fields":{"summary":"S",` + mine + `}}}`
	e := one(t, handle(automation(body)))
	if e.Payload != "Jira issue ABC-7 sent by Uma: S" || len(e.FAQ) != 2 {
		t.Errorf("an internal host's link was given: %+v", e)
	}
	in := automation(body)
	in.Inputs["site"] = json.RawMessage(`"https://acme.atlassian.net"`)
	e = one(t, handle(in))
	link := "https://acme.atlassian.net/browse/ABC-7"
	if e.Payload != "Jira issue ABC-7 sent by Uma: S\n"+link || len(e.FAQ) != 3 || e.FAQ[1] != (sdk.FAQ{Q: "Where is it?", A: link}) {
		t.Errorf("the site's link was not given: %+v", e)
	}
}

func TestLongTextIsCut(t *testing.T) {
	long := strings.Repeat("é", maxDescription) // two bytes each
	body, _ := json.Marshal(map[string]any{"user": map[string]any{"accountId": "u-1"}, "issue": map[string]any{"key": "ABC-1",
		"fields": map[string]any{"summary": strings.Repeat("s", 600), "description": long, "assignee": map[string]any{"accountId": "a-1"}}}})
	p := one(t, handle(automation(string(body)))).Payload.(string)
	desc := p[strings.Index(p, "Description:\n")+len("Description:\n"):]
	if !strings.HasSuffix(desc, "\n… (cut; the rest is in Jira)") || len(desc) > maxDescription+64 || !strings.Contains(p, strings.Repeat("s", 512)+"\n") ||
		strings.Contains(p, strings.Repeat("s", 513)) {
		t.Errorf("cut payload is %d bytes, description %d", len(p), len(desc))
	}
	if got := cut("aé", 2, "…"); got != "a…" {
		t.Errorf("cut on a rune = %q", got)
	}
	if got := cut("abc", 3, "…"); got != "abc" {
		t.Errorf("cut that fits = %q", got)
	}
	v := strings.Repeat("v", maxValue+1)
	e := one(t, handle(webhook(`{"webhookEvent":"jira:issue_updated",`+actor+`,"issue":{"key":"ABC-1","fields":{`+mine+`,"status":{"name":"`+v+`"}}},"changelog":{"items":[{"field":"f","fromString":"`+v+`","toString":""}]}}`)))
	if p := e.Payload.(string); !strings.Contains(p, "Status: "+v[:maxValue]+"…") || !strings.Contains(p, "- f: "+v[:maxValue]+"… → (none)") {
		t.Errorf("long values = %q", p)
	}
}

// Jira sends a comment twice: as comment_created and as a jira:issue_updated
// of type issue_commented, changing nothing. Only the first starts a task.
func TestACommentIsOneEvent(t *testing.T) {
	comment := `"comment":{"body":"hi","author":{"accountId":"c-1"}}`
	for _, typ := range []string{"issue_commented", "issue_comment_edited", "issue_comment_deleted"} {
		none(t, handle(webhook(`{"webhookEvent":"jira:issue_updated","issue_event_type_name":"`+typ+`",`+actor+`,`+comment+`,"issue":`+issueJSON+`}`)))
	}
	one(t, handle(webhook(`{"webhookEvent":"jira:issue_updated","issue_event_type_name":"issue_generic",`+actor+`,"issue":`+issueJSON+`}`)))
	one(t, handle(webhook(`{"webhookEvent":"comment_created",`+comment+`,"issue":`+issueJSON+`}`)))
}

func TestIssueDeleted(t *testing.T) {
	e := one(t, handle(webhook(`{"webhookEvent":"jira:issue_deleted",`+actor+`,"issue":`+issueJSON+`}`)))
	if e.Name != "jira.issue.deleted" || !strings.HasPrefix(e.Payload.(string), "Jira issue ABC-7 deleted by Uma: Login fails\n") {
		t.Errorf("event = %+v", e)
	}
	e = one(t, handle(webhook(`{"webhookEvent":"jira:issue_deleted","user":{"accountId":"u-1"},"issue":{"key":"ABC-1","fields":{"summary":"S",`+mine+`}}}`)))
	if e.Payload != "Jira issue ABC-1 deleted: S" {
		t.Errorf("no name = %q", e.Payload)
	}
}

// An edited comment's actor is who edited it, not who wrote it.
func TestCommentUpdated(t *testing.T) {
	body := func(editor string) string {
		return `{"webhookEvent":"comment_updated","comment":{"body":"now with steps","author":{"accountId":"z-9","displayName":"Zed"},"updateAuthor":` + editor + `},"issue":{"key":"ABC-1","fields":{"summary":"S",` + mine + `}}}`
	}
	e := one(t, handle(webhook(body(`{"accountId":"c-1","displayName":"Cy"}`))))
	if want := "Comment on Jira issue ABC-1 edited by Cy: S\n\nComment:\nnow with steps"; e.Name != "jira.comment.updated" || e.Payload != want {
		t.Errorf("event = %+v\nwant payload %q", e, want)
	}
	if e := one(t, handle(webhook(body(`{"accountId":"c-1"}`)))); !strings.HasPrefix(e.Payload.(string), "Comment on Jira issue ABC-1 edited: S") {
		t.Errorf("no name = %q", e.Payload)
	}
	none(t, handle(with(webhook(body(`{"accountId":"c-1"}`)), "actors", "z-9"))) // the author did not edit it
	none(t, handle(webhook(body(`null`))))
}

// An agent working in Jira as one of the actors must not start a task with
// its own comment or change.
func TestIgnoredAccountsNeverFire(t *testing.T) {
	comment := webhook(`{"webhookEvent":"comment_created","comment":{"body":"done","author":{"accountId":"c-1"}},"issue":` + issueJSON + `}`)
	none(t, handle(with(comment, "ignore", "c-1")))
	updated := webhook(`{"webhookEvent":"jira:issue_updated",` + actor + `,"issue":` + issueJSON + `}`)
	none(t, handle(with(updated, "ignore", "u-1")))
	edited := webhook(`{"webhookEvent":"comment_updated","comment":{"body":"x","author":{"accountId":"c-1"},"updateAuthor":{"accountId":"g-1"}},"user":{"accountId":"u-1"},"issue":` + issueJSON + `}`)
	none(t, handle(with(edited, "ignore", "g-1")))
	one(t, handle(with(webhook(`{"webhookEvent":"jira:issue_updated",`+actor+`,"issue":`+issueJSON+`}`), "ignore", "a-1", "c-1")))
}

func TestChangedFields(t *testing.T) {
	updated := func(fields ...string) sdk.In {
		var items []string
		for _, f := range fields {
			items = append(items, `{"field":"`+f+`","fromString":"a","toString":"b"}`)
		}
		return webhook(`{"webhookEvent":"jira:issue_updated",` + actor + `,"issue":` + issueJSON + `,"changelog":{"items":[` + strings.Join(items, ",") + `]}}`)
	}
	one(t, handle(with(updated("Rank", "status"), "fields", "assignee", "Status")))
	none(t, handle(with(updated("Rank", "Sprint"), "fields", "status")))
	none(t, handle(with(updated(), "fields", "status")))
	none(t, handle(with(webhook(`{"webhookEvent":"jira:issue_updated",`+actor+`,"issue":`+issueJSON+`}`), "fields", "status")))
	// Only updates have a changelog to filter.
	one(t, handle(with(webhook(`{"webhookEvent":"jira:issue_created",`+actor+`,"issue":`+issueJSON+`}`), "fields", "status")))
}

func TestCommentKeywords(t *testing.T) {
	comment := func(event, body string) sdk.In {
		return webhook(`{"webhookEvent":"` + event + `","comment":{"body":` + body + `,"author":{"accountId":"c-1"},"updateAuthor":{"accountId":"c-1"}},"issue":` + issueJSON + `}`)
	}
	one(t, handle(with(comment("comment_created", `"/Agent please look"`), "commentKeywords", "", "/agent")))
	one(t, handle(with(comment("comment_updated", `"ping @agent"`), "commentKeywords", "/agent", "@AGENT")))
	adf := `{"type":"doc","version":1,"content":[{"type":"paragraph","content":[{"type":"text","text":"/agent fix it"}]}]}`
	one(t, handle(with(comment("comment_created", adf), "commentKeywords", "/agent")))
	none(t, handle(with(comment("comment_created", `"just a note"`), "commentKeywords", "/agent")))
	none(t, handle(with(comment("comment_created", `"anything"`), "commentKeywords", "")))
	none(t, handle(with(webhook(`{"webhookEvent":"comment_created",`+actor+`,"issue":`+issueJSON+`}`), "commentKeywords", "/agent")))
	// Only comments have words to look for.
	one(t, handle(with(webhook(`{"webhookEvent":"jira:issue_created",`+actor+`,"issue":`+issueJSON+`}`), "commentKeywords", "/agent")))
}

// A rule sends no identifier: a double click must still make one task.
func TestADoubleClickIsOneSend(t *testing.T) {
	key := func(ts int64, issueKey string) string {
		return one(t, handle(automation(`{"timestamp":`+strconv.FormatInt(ts, 10)+`,`+actor+`,"issue":{"key":"`+issueKey+`","fields":{`+mine+`}}}`))).DedupKey
	}
	if a, b := key(1_700_000_000_100, "ABC-1"), key(1_700_000_004_900, "ABC-1"); a != b || a != "sent:ABC-1:170000000" {
		t.Errorf("two clicks 5 s apart have the keys %q and %q", a, b)
	}
	if a, b := key(1_700_000_000_100, "ABC-1"), key(1_700_000_000_100, "ABC-2"); a == b {
		t.Errorf("two issues share the key %q", a)
	}
	if a, b := key(1_700_000_000_100, "ABC-1"), key(1_700_000_010_100, "ABC-1"); a == b {
		t.Errorf("two sends 10 s apart share the key %q", a)
	}
	if k := key(1, strings.Repeat("K", 300)); len(k) > 255 {
		t.Errorf("a long issue key makes a %d-byte key", len(k))
	}
	// A webhook's key is its event, issue, comment and timestamp, whatever
	// its identifier: the header is not signed.
	for _, id := range []string{"w-1", "replayed", ""} {
		in := webhook(`{"webhookEvent":"jira:issue_created","timestamp":1,` + actor + `,"issue":` + issueJSON + `}`)
		in.Request.Headers["x-atlassian-webhook-identifier"] = []string{id}
		if e := one(t, handle(in)); e.DedupKey != "jira:issue_created:ABC-7:-:1" {
			t.Errorf("identifier %q gave the key %q", id, e.DedupKey)
		}
	}
}

func TestParentAndAttachments(t *testing.T) {
	e := one(t, handle(automation(`{`+actor+`,"issue":{"key":"ABC-2","fields":{"summary":"S",`+mine+
		`,"parent":{"key":"ABC-1","fields":{"summary":"Epic one"}},"attachment":[{"filename":"a.png"},{"filename":"b.log"}]}}}`)))
	if p := e.Payload.(string); !strings.Contains(p, "Parent: ABC-1 (Epic one)") || !strings.Contains(p, "Attachments: 2 (see Jira)") {
		t.Errorf("payload = %q", p)
	}
	if last := e.FAQ[len(e.FAQ)-1]; last != (sdk.FAQ{Q: "Which parent issue?", A: "ABC-1"}) {
		t.Errorf("faq = %+v", e.FAQ)
	}
	e = one(t, handle(automation(`{`+actor+`,"issue":{"key":"ABC-2","fields":{`+mine+`,"parent":{"key":"ABC-1"}}}}`)))
	if p := e.Payload.(string); !strings.Contains(p, "Parent: ABC-1") || strings.Contains(p, "ABC-1 (") || strings.Contains(p, "Attachments") {
		t.Errorf("payload = %q", p)
	}
	e = one(t, handle(automation(`{`+actor+`,"issue":{"key":"ABC-2","fields":{`+mine+`,"parent":{"key":""}}}}`)))
	if strings.Contains(e.Payload.(string), "Parent") || len(e.FAQ) != 2 {
		t.Errorf("an empty parent = %+v", e)
	}
}

// The dedup key comes from the signed body: a body sent again under another
// identifier is a duplicate, and another change or comment is not.
func TestTheDedupKeyComesFromTheSignedBody(t *testing.T) {
	issue := `{"id":"10001","key":"ABC-7","fields":{` + mine + `}}`
	key := func(body, identifier string) string {
		in := webhook(body)
		in.Request.Headers["x-atlassian-webhook-identifier"] = []string{identifier}
		return one(t, handle(in)).DedupKey
	}
	updated := `{"webhookEvent":"jira:issue_updated","timestamp":1700000000000,` + actor + `,"issue":` + issue + `}`
	if a, b := key(updated, "w-1"), key(updated, "w-2"); a != b || a != "jira:issue_updated:10001:-:1700000000000" {
		t.Errorf("one update sent twice has the keys %q and %q", a, b)
	}
	if a, b := key(updated, "w-1"), key(strings.Replace(updated, "1700000000000", "1700000000001", 1), "w-1"); a == b {
		t.Errorf("two updates share the key %q", a)
	}
	comment := func(id string) string {
		return `{"webhookEvent":"comment_created","timestamp":5,"comment":{"id":"` + id + `","body":"hi","author":{"accountId":"c-1"}},"issue":` + issue + `}`
	}
	if a, b := key(comment("200"), "w-1"), key(comment("201"), "w-1"); a == b || a != "comment_created:10001:200:5" {
		t.Errorf("two comments have the keys %q and %q", a, b)
	}
	// Without a timestamp, the identifier is all there is.
	if k := key(`{"webhookEvent":"jira:issue_updated",`+actor+`,"issue":`+issue+`}`, "w-9"); k != "w-9" {
		t.Errorf("no timestamp gave the key %q", k)
	}
}
