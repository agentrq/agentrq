// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/agentrq/agentrq/wasm-hooks/sdk"
)

const secret = "s3cret"

func delivery(resource, body string, projects ...string) sdk.In {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(body))
	in := sdk.In{
		Inputs: map[string]json.RawMessage{"clientSecret": json.RawMessage(`"` + secret + `"`)},
		Request: sdk.Request{Body: []byte(body), Headers: map[string][]string{
			"sentry-hook-resource":  {resource},
			"request-id":            {"r-1"},
			"sentry-hook-signature": {hex.EncodeToString(mac.Sum(nil))},
		}},
	}
	if projects != nil {
		in.Inputs["projects"], _ = json.Marshal(projects)
	}
	return in
}

// one is the single event of an accepted request, which the manifest must
// declare.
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

func TestTheSignatureIsChecked(t *testing.T) {
	in := delivery("installation", `{}`)
	in.Request.Body = []byte(`{"changed":true}`)
	if res := handle(in); res.Accept {
		t.Error("a body that does not match its signature was accepted")
	}
	in = delivery("installation", `{}`)
	in.Request.Headers["sentry-hook-signature"] = []string{"not hex"}
	if res := handle(in); res.Accept {
		t.Error("a signature that is not hex was accepted")
	}
	in = delivery("installation", `{}`)
	delete(in.Request.Headers, "sentry-hook-signature")
	if res := handle(in); res.Accept {
		t.Error("a request with no signature was accepted")
	}
	in = delivery("installation", `{}`)
	in.Inputs["clientSecret"] = json.RawMessage(`"other"`)
	if res := handle(in); res.Accept {
		t.Error("another secret was accepted")
	}
	if res := handle(delivery("issue", `not json`)); res.Accept {
		t.Error("a body that is not JSON was accepted")
	}
	none(t, handle(delivery("installation", `{"action":"created","data":{"installation":{"uuid":"u"}}}`)))
}

const issue = `{"action":"%s","actor":{"type":"application","id":"sentry","name":"Sentry"},"data":{"issue":{"id":"1234567890","shortId":"PYTHON-Y","title":"ZeroDivisionError: division by zero","culprit":"app.views in index","level":"fatal","count":"3","userCount":2,"web_url":"https://acme.sentry.io/issues/1234567890/","project":{"id":"1","slug":"python"},"assignedTo":%s}}}`

func TestIssues(t *testing.T) {
	e := one(t, handle(delivery("issue", fmt.Sprintf(issue, "created", "null"))))
	want := "Sentry issue PYTHON-Y created in python: ZeroDivisionError: division by zero\nCulprit: app.views in index\nLevel: fatal, 3 event(s), 2 user(s)\nhttps://acme.sentry.io/issues/1234567890/"
	if e.Name != "issue.created" || e.Payload != want || e.DedupKey != "issue:1234567890:created" || len(e.FAQ) != 3 || e.FAQ[2].A != "1234567890" {
		t.Errorf("event = %+v", e)
	}
	if want := "Sentry PYTHON-Y: ZeroDivisionError: division by zero"; e.Subject != want {
		t.Errorf("an issue has the subject %q, want %q", e.Subject, want)
	}
	for action, verb := range map[string]string{"resolved": "resolved", "archived": "archived", "unresolved": "unresolved again"} {
		e := one(t, handle(delivery("issue", fmt.Sprintf(issue, action, "null"))))
		if e.Name != "issue."+action || !strings.HasPrefix(e.Payload.(string), "Sentry issue PYTHON-Y "+verb+" in python") {
			t.Errorf("%s = %+v", action, e)
		}
	}
	for to, want := range map[string]string{
		`{"type":"user","id":"7","name":"Ada Lovelace","email":"ada@example.com"}`: "assigned to Ada Lovelace",
		`{"type":"user","id":"7","email":"ada@example.com"}`:                       "assigned to ada@example.com",
		`{"type":"team","id":"3","name":"backend"}`:                                "assigned to backend",
		`"7"`:  "assigned in",
		`null`: "assigned in",
	} {
		e := one(t, handle(delivery("issue", fmt.Sprintf(issue, "assigned", to))))
		if e.Name != "issue.assigned" || !strings.Contains(e.Payload.(string), "PYTHON-Y "+want) {
			t.Errorf("assigned to %s = %q", to, e.Payload)
		}
	}
	long := strings.Replace(fmt.Sprintf(issue, "created", "null"), "ZeroDivisionError: division by zero", strings.Repeat("x", 100), 1)
	if s := one(t, handle(delivery("issue", long))).Subject; !strings.HasPrefix(s, "Sentry PYTHON-Y: xxx") || !strings.HasSuffix(s, "…") || utf8.RuneCountInString(s) != sdk.MaxSubjectLength {
		t.Errorf("a long title is cropped to %q", s)
	}
	if e := one(t, handle(delivery("issue", fmt.Sprintf(issue, "ignored", "null")))); e.Name != "issue.archived" || !strings.HasPrefix(e.Payload.(string), "Sentry issue PYTHON-Y archived in python") {
		t.Errorf("an older Sentry's ignored = %+v", e)
	}
	none(t, handle(delivery("issue", fmt.Sprintf(issue, "deleted", "null"))))
	none(t, handle(delivery("issue", `{"action":"created","data":{}}`)))
	none(t, handle(delivery("issue", fmt.Sprintf(issue, "created", "null"), "web")))
	one(t, handle(delivery("issue", fmt.Sprintf(issue, "created", "null"), "web", "python")))
}

const errorEvent = `{"event_id":"bb78c1407cea4519aa397afc059c793d","issue_id":%s,"title":"ReferenceError: blooopy is not defined","culprit":"?(runner)","level":"error","url":"%s","web_url":"https://sentry.io/organizations/acme/issues/1170820242/events/bb78c1407cea4519aa397afc059c793d/"}`

const eventURL = "https://sentry.io/api/0/projects/acme/front-end/events/bb78c1407cea4519aa397afc059c793d/"

func TestErrors(t *testing.T) {
	body := `{"action":"created","data":{"error":` + fmt.Sprintf(errorEvent, `"1170820242"`, eventURL) + `}}`
	e := one(t, handle(delivery("error", body)))
	want := "Sentry error in front-end: ReferenceError: blooopy is not defined\nCulprit: ?(runner)\nLevel: error\nhttps://sentry.io/organizations/acme/issues/1170820242/events/bb78c1407cea4519aa397afc059c793d/"
	if e.Name != "error.created" || e.Payload != want || e.DedupKey != "error:bb78c1407cea4519aa397afc059c793d" || len(e.FAQ) != 4 || e.FAQ[2].A != "1170820242" || e.FAQ[3].A != "bb78c1407cea4519aa397afc059c793d" {
		t.Errorf("event = %+v", e)
	}
	if want := "Sentry error: ReferenceError: blooopy is not defined"; e.Subject != want {
		t.Errorf("an error has the subject %q, want %q", e.Subject, want)
	}
	for raw, want := range map[string]string{"1170820242": "1170820242", `"a\/b"`: "a/b", `{"a":1}`: "", "null": ""} {
		if e := one(t, handle(delivery("error", strings.Replace(body, `"1170820242"`, raw, 1)))); e.FAQ[2].A != want {
			t.Errorf("the issue id %s reads %q, want %q", raw, e.FAQ[2].A, want)
		}
	}
	one(t, handle(delivery("error", body, "front-end")))
	none(t, handle(delivery("error", body, "backend")))
	none(t, handle(delivery("error", strings.Replace(body, `"created"`, `"updated"`, 1))))
	for _, url := range []string{"", "https://sentry.io/api/0/projects/acme"} {
		body := `{"action":"created","data":{"error":` + fmt.Sprintf(errorEvent, `"1"`, url) + `}}`
		if e := one(t, handle(delivery("error", body))); e.FAQ[0].A != "" {
			t.Errorf("the project of %q is %q", url, e.FAQ[0].A)
		}
		none(t, handle(delivery("error", body, "front-end")))
	}
}

func TestIssueAlerts(t *testing.T) {
	body := `{"action":"triggered","data":{"event":` + fmt.Sprintf(errorEvent, `"1170820242"`, eventURL) + `,"triggered_rule":"Very Important Alert!"}}`
	e := one(t, handle(delivery("event_alert", body)))
	if e.Name != "alert.triggered" || !strings.HasPrefix(e.Payload.(string), `Sentry alert "Very Important Alert!" fired in front-end: ReferenceError`) || len(e.FAQ) != 5 || e.FAQ[4].A != "Very Important Alert!" {
		t.Errorf("event = %+v", e)
	}
	if want := "Sentry alert Very Important Alert!: ReferenceError: blooopy is not defined"; e.Subject != want {
		t.Errorf("an alert has the subject %q, want %q", e.Subject, want)
	}
	none(t, handle(delivery("event_alert", body, "backend")))
	none(t, handle(delivery("event_alert", `{"action":"triggered","data":{}}`)))
}

const metricAlert = `{"action":"%s","data":{"description_title":"Critical: Too many errors","description_text":"1000 events in the last 10 minutes\nFilter: level:error","web_url":"https://sentry.io/organizations/acme/alerts/1/","metric_alert":{"id":"4","title":"Sacred Marmot","status":2,"alert_rule":{"id":"7","name":"Too many errors","projects":["web","api"]}}}}`

func TestMetricAlerts(t *testing.T) {
	e := one(t, handle(delivery("metric_alert", fmt.Sprintf(metricAlert, "critical"))))
	want := "Critical: Too many errors\n1000 events in the last 10 minutes\nFilter: level:error\nProjects: web, api\nhttps://sentry.io/organizations/acme/alerts/1/"
	if e.Name != "metric_alert.critical" || e.Payload != want || len(e.FAQ) != 3 {
		t.Errorf("event = %+v", e)
	}
	if want := "Sentry metric alert critical: Too many errors"; e.Subject != want {
		t.Errorf("a metric alert has the subject %q, want %q", e.Subject, want)
	}
	for _, action := range []string{"warning", "resolved"} {
		if e := one(t, handle(delivery("metric_alert", fmt.Sprintf(metricAlert, action)))); e.Name != "metric_alert."+action {
			t.Errorf("%s = %+v", action, e)
		}
	}
	one(t, handle(delivery("metric_alert", fmt.Sprintf(metricAlert, "critical"), "api")))
	none(t, handle(delivery("metric_alert", fmt.Sprintf(metricAlert, "critical"), "backend")))
	none(t, handle(delivery("metric_alert", fmt.Sprintf(metricAlert, "triggered"))))
	none(t, handle(delivery("metric_alert", `{"action":"critical","data":{}}`)))
}

func TestComments(t *testing.T) {
	const comment = `{"action":"%s","actor":{"type":"user","id":1,"name":"colleen"},"data":{"comment":"can an agent look at this?","project_slug":"sentry","comment_id":1234,"issue_id":100,"timestamp":"2022-03-02T21:51:44.118160Z"}}`
	e := one(t, handle(delivery("comment", fmt.Sprintf(comment, "created"))))
	if e.Name != "comment.created" || e.Payload != "colleen commented on Sentry issue 100 in sentry:\ncan an agent look at this?" || len(e.FAQ) != 2 || e.FAQ[1].A != "100" {
		t.Errorf("event = %+v", e)
	}
	if want := "Sentry comment on sentry issue 100"; e.Subject != want {
		t.Errorf("a comment has the subject %q, want %q", e.Subject, want)
	}
	nameless := strings.Replace(fmt.Sprintf(comment, "created"), `"name":"colleen"`, `"name":""`, 1)
	if e := one(t, handle(delivery("comment", nameless))); !strings.HasPrefix(e.Payload.(string), "Someone commented on") {
		t.Errorf("a comment with no actor name = %q", e.Payload)
	}
	none(t, handle(delivery("comment", fmt.Sprintf(comment, "updated"))))
	none(t, handle(delivery("comment", fmt.Sprintf(comment, "created"), "web")))
	none(t, handle(delivery("comment", `{"action":"created","data":{"issue_id":100}}`)))
}

// The dedup key comes from the signed body for what happens once, so a body
// sent again under another Request-ID is a duplicate; an issue's later
// changes and metric alerts carry no such mark and keep Request-ID.
func TestTheDedupKeyComesFromTheSignedBody(t *testing.T) {
	issue := `{"id":42,"shortId":"WEB-1","title":"T","project":{"slug":"web"}}`
	for _, c := range []struct{ resource, body, want string }{
		{"issue", `{"action":"created","data":{"issue":` + issue + `}}`, "issue:42:created"},
		{"error", `{"action":"created","data":{"error":{"event_id":"e1","url":"https://sentry.io/api/0/projects/acme/web/events/e1/"}}}`, "error:e1"},
		{"event_alert", `{"action":"triggered","data":{"triggered_rule":"Errors","event":{"event_id":"e2","url":"https://sentry.io/api/0/projects/acme/web/events/e2/"}}}`, "alert:e2:Errors"},
		{"comment", `{"action":"created","data":{"comment":"hi","comment_id":77,"issue_id":42,"project_slug":"web"}}`, "comment:77"},
		{"issue", `{"action":"resolved","data":{"issue":` + issue + `}}`, "r-1"},
		{"metric_alert", `{"action":"critical","data":{"metric_alert":{"alert_rule":{"name":"p95","projects":["web"]}}}}`, "r-1"},
		{"comment", `{"action":"created","data":{"comment":"hi","project_slug":"web"}}`, "r-1"},
	} {
		if e := one(t, handle(delivery(c.resource, c.body))); e.DedupKey != c.want {
			t.Errorf("%s %s: key %q, want %q", c.resource, c.body[:20], e.DedupKey, c.want)
		}
		if c.want == "r-1" {
			continue
		}
		in := delivery(c.resource, c.body)
		in.Request.Headers["request-id"] = []string{"replayed"}
		if e := one(t, handle(in)); e.DedupKey != c.want {
			t.Errorf("%s sent again under another Request-ID: key %q, want %q", c.resource, e.DedupKey, c.want)
		}
	}
}
