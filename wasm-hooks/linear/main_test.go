// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"
	"testing"

	"github.com/agentrq/agentrq/wasm-hooks/sdk"
)

const secret = "lin_wh_It's a Secret to Everybody"

// webhook is a Linear webhook's delivery, signed.
func webhook(body string) sdk.In {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(body))
	return sdk.In{
		Inputs: inputs(),
		Request: sdk.Request{Body: []byte(body), Headers: map[string][]string{
			"linear-signature": {hex.EncodeToString(mac.Sum(nil))},
			"linear-delivery":  {"d-1"},
			"linear-event":     {"Issue"},
		}},
	}
}

// inputs are a registration's: the secret, the assignee and who may act.
func inputs() map[string]json.RawMessage {
	return map[string]json.RawMessage{
		"webhookSecret": json.RawMessage(`"lin_wh_It's a Secret to Everybody"`),
		"assignees":     json.RawMessage(`["a-1"]`),
		"actors":        json.RawMessage(`["u-1","c-1"]`),
	}
}

func with(in sdk.In, input string, values ...string) sdk.In {
	in.Inputs[input], _ = json.Marshal(values)
	return in
}

// mine is the registration's assignee, for an issue's fields.
const mine = `"assigneeId":"a-1"`

const issueJSON = `{"id":"i-1","identifier":"ENG-7","title":"Login fails","description":"Steps:\n1. open","url":"https://linear.app/acme/issue/ENG-7/login-fails","priority":2,"priorityLabel":"High","assigneeId":"a-1","assignee":{"id":"a-1","name":"Ada"},"team":{"id":"t-1","key":"ENG","name":"Engineering"},"state":{"id":"s-2","name":"In Progress","type":"started"},"project":{"id":"p-1","name":"Auth"},"labels":[{"id":"l-1","name":"agent"},{"id":"l-2","name":"Bug"}],"parent":{"id":"i-0","identifier":"ENG-1","title":"Sign-in epic"}}`

const actor = `"actor":{"id":"u-1","type":"user","name":"Uma"}`

// issueEvent is an Issue webhook of this action, by the registration's actor.
func issueEvent(action, extra string) sdk.In {
	return webhook(`{"action":"` + action + `","type":"Issue",` + actor + `,"url":"https://linear.app/acme/issue/ENG-7/login-fails","data":` + issueJSON + extra + `,"webhookTimestamp":1}`)
}

// commentJSON is a comment by c-1 on ENG-7, as Linear sends it.
func commentJSON(body string) string {
	return `{"id":"cm-1","body":` + body + `,"issueId":"i-1","userId":"c-1","user":{"id":"c-1","name":"Cy"},"issue":{"id":"i-1","title":"Login fails","identifier":"ENG-7","url":"https://linear.app/acme/issue/ENG-7/login-fails","team":{"id":"t-1","key":"ENG","name":"Engineering"}}}`
}

func commentEvent(action, body, extra string) sdk.In {
	return webhook(`{"action":"` + action + `","type":"Comment","actor":{"id":"c-1","name":"Cy"},"url":"https://linear.app/acme/issue/ENG-7/login-fails#comment-cm1","data":` + commentJSON(body) + extra + `}`)
}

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

func TestTheSignatureIsChecked(t *testing.T) {
	in := issueEvent("create", "")
	in.Request.Body = []byte(strings.Replace(string(in.Request.Body), "Login", "Logout", 1))
	rejected(t, handle(in), "a body that does not match its signature")

	in = issueEvent("create", "")
	in.Request.Headers["linear-signature"] = []string{"sha256=" + in.Request.Headers["linear-signature"][0]}
	rejected(t, handle(in), "a signature with a prefix Linear never sends")

	in = issueEvent("create", "")
	delete(in.Request.Headers, "linear-signature")
	rejected(t, handle(in), "no signature")

	in = issueEvent("create", "")
	in.Inputs["webhookSecret"] = json.RawMessage(`"other"`)
	rejected(t, handle(in), "another secret")

	// An empty secret never matches, even a body signed with it.
	in = issueEvent("create", "")
	mac := hmac.New(sha256.New, nil)
	mac.Write(in.Request.Body)
	in.Request.Headers["linear-signature"] = []string{hex.EncodeToString(mac.Sum(nil))}
	in.Inputs["webhookSecret"] = json.RawMessage(`""`)
	rejected(t, handle(in), "an empty secret")

	if res := handle(webhook(`not json`)); res.Accept || res.Reason != "the body is not JSON" {
		t.Errorf("a body that is not JSON = %+v", res)
	}
	one(t, handle(issueEvent("create", "")))
}

// The server takes an empty list as set, so the hook refuses one: without
// assignees and actors, every issue of the team would pass.
func TestAssigneesAndActorsAreRequired(t *testing.T) {
	for _, input := range []string{"assignees", "actors"} {
		for _, value := range []string{`[]`, `[""]`, `null`, ``} {
			in := issueEvent("create", "")
			in.Inputs[input] = json.RawMessage(value)
			if value == `` {
				delete(in.Inputs, input)
			}
			res := handle(in)
			if res.Accept || res.Reason != "the registration's "+input+" is empty: give at least one Linear user id" {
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

func TestIssueCreated(t *testing.T) {
	e := one(t, handle(issueEvent("create", "")))
	want := "Linear issue ENG-7 created by Uma: Login fails\n" +
		"https://linear.app/acme/issue/ENG-7/login-fails\n" +
		"Team: Engineering · Status: In Progress · Priority: High · Project: Auth · Parent: ENG-1 (Sign-in epic) · Assignee: Ada · Labels: agent, Bug\n\n" +
		"Description:\nSteps:\n1. open"
	if e.Name != "linear.issue.created" || e.Payload != want || e.DedupKey != "d-1" {
		t.Errorf("event = %+v\nwant payload %q", e, want)
	}
	if want := "Linear issue ENG-7: Login fails"; e.Subject != want {
		t.Errorf("the hook gave the subject %q, want %q", e.Subject, want)
	}
	wantFAQ := []sdk.FAQ{
		{Q: "Which Linear issue?", A: "ENG-7"},
		{Q: "Where is it?", A: "https://linear.app/acme/issue/ENG-7/login-fails"},
		{Q: "Which Linear team?", A: "ENG"},
		{Q: "Which parent issue?", A: "ENG-1"},
		{Q: "What is its status?", A: "In Progress"},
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

// A bare issue, with no actor, link or details, still names itself.
func TestABareIssue(t *testing.T) {
	e := one(t, handle(webhook(`{"action":"create","type":"Issue","actor":{"id":"u-1"},"data":{"identifier":"OPS-2",`+mine+`,"title":"  ","description":"  "}}`)))
	if e.Payload != "Linear issue OPS-2 created" || e.Subject != "Linear issue OPS-2" ||
		len(e.FAQ) != 2 || e.FAQ[1] != (sdk.FAQ{Q: "Which Linear team?", A: "OPS"}) {
		t.Errorf("event = %+v", e)
	}
	e = one(t, handle(webhook(`{"action":"create","type":"Issue","actor":{"id":"u-1"},"data":{"identifier":"OPS-2",`+mine+`,"parent":{"identifier":"OPS-1"},"labels":[]}}`)))
	if p := e.Payload.(string); !strings.HasSuffix(p, "\nParent: OPS-1") {
		t.Errorf("a parent without a title = %q", p)
	}
}

func TestIssueDeleted(t *testing.T) {
	e := one(t, handle(issueEvent("remove", "")))
	if e.Name != "linear.issue.deleted" || !strings.HasPrefix(e.Payload.(string), "Linear issue ENG-7 deleted by Uma: Login fails\n") {
		t.Errorf("event = %+v", e)
	}
}

func TestIssueUpdatedSaysWhatChanged(t *testing.T) {
	updated := func(from string) sdk.In {
		return issueEvent("update", `,"updatedFrom":`+from)
	}
	e := one(t, handle(updated(`{"updatedAt":"2026-12-18T10:00:00.000Z","stateId":"s-1","assigneeId":null,"priority":4,"title":"Login broken","labelIds":["l-2"],"projectId":"p-0","parentId":null,"description":"old","cycleId":"c-1","dueDate":null,"estimate":2}`)))
	want := "Linear issue ENG-7 updated by Uma: Login fails\n" +
		"https://linear.app/acme/issue/ENG-7/login-fails\n" +
		"Team: Engineering · Status: In Progress · Priority: High · Project: Auth · Parent: ENG-1 (Sign-in epic) · Assignee: Ada · Labels: agent, Bug\n\n" +
		"Changed:\n" +
		"- assignee → Ada\n" +
		"- cycle\n" +
		"- description\n" +
		"- dueDate: (none) → (none)\n" +
		"- estimate: 2 → (none)\n" +
		"- labels → agent, Bug\n" +
		"- parent → ENG-1\n" +
		"- priority: Low → High\n" +
		"- project → Auth\n" +
		"- status → In Progress\n" +
		"- title: Login broken → Login fails\n\n" +
		"Description:\nSteps:\n1. open"
	if e.Name != "linear.issue.updated" || e.Payload != want {
		t.Errorf("event = %+v\nwant payload %q", e, want)
	}

	// A field the issue no longer names is (none).
	e = one(t, handle(webhook(`{"action":"update","type":"Issue",`+actor+`,"data":{"identifier":"ENG-1",`+mine+`,"priority":9,"completedAt":true},"updatedFrom":{"stateId":"s","assigneeId":"x","projectId":"p","parentId":"q","priority":"x","completedAt":false}}`)))
	if p := e.Payload.(string); !strings.HasSuffix(p, "\n\nChanged:\n- assignee → (none)\n- completedAt: false → true\n- parent → (none)\n- priority: x → 9\n- project → (none)\n- status → (none)") {
		t.Errorf("unnamed fields = %q", p)
	}

	var many []string
	for i := range maxChanges + 3 {
		many = append(many, `"f`+string(rune('a'+i))+`":"a"`)
	}
	e = one(t, handle(updated(`{`+strings.Join(many, ",")+`}`)))
	if p := e.Payload.(string); strings.Count(p, ": a → (none)") != maxChanges || !strings.Contains(p, "\n- and 3 more") {
		t.Errorf("long change list = %q", p)
	}

	// Linear sends no updatedFrom: still an update, with no list.
	e = one(t, handle(issueEvent("update", "")))
	if strings.Contains(e.Payload.(string), "Changed:") {
		t.Errorf("an update with no updatedFrom = %q", e.Payload)
	}
	// Only bookkeeping: nothing listed, and no event.
	none(t, handle(updated(`{"updatedAt":"x","sortOrder":1,"boardOrder":2,"subIssueSortOrder":3,"prioritySortOrder":4}`)))
	none(t, handle(updated(`{}`)))
}

func TestCommentCreated(t *testing.T) {
	e := one(t, handle(commentEvent("create", `"Can an agent take this?"`, "")))
	want := "Comment on Linear issue ENG-7 by Cy: Login fails\nhttps://linear.app/acme/issue/ENG-7/login-fails#comment-cm1\nTeam: Engineering\n\n" +
		"Comment:\nCan an agent take this?"
	if e.Name != "linear.comment.created" || e.Payload != want {
		t.Errorf("event = %+v\nwant payload %q", e, want)
	}
	if want := "Linear issue ENG-7: Login fails"; e.Subject != want {
		t.Errorf("a comment's event has the subject %q, want the issue's %q", e.Subject, want)
	}
	if e.FAQ[1] != (sdk.FAQ{Q: "Where is it?", A: "https://linear.app/acme/issue/ENG-7/login-fails#comment-cm1"}) {
		t.Errorf("faq = %+v", e.FAQ)
	}

	// The author named only by userId, an empty body and no comment link: the
	// issue's link, and the actor's name.
	e = one(t, handle(webhook(`{"action":"create","type":"Comment","actor":{"id":"z-9","name":"Zed"},"data":{"body":" ","userId":"c-1","issue":{"identifier":"ENG-7","title":"T","url":"https://linear.app/acme/issue/ENG-7/t"}}}`)))
	if e.Payload != "Comment on Linear issue ENG-7 by Zed: T\nhttps://linear.app/acme/issue/ENG-7/t" {
		t.Errorf("a bare comment = %q", e.Payload)
	}
}

// A comment's issue without an identifier takes it from the comment's link,
// as in Linear's own example.
func TestACommentsIssueFromItsLink(t *testing.T) {
	body := `{"action":"create","type":"Comment",` + actor + `,"url":"https://linear.app/issue/LIN-1778/foo-bar#comment-77ab","data":{"id":"cm-1","body":"hi","issueId":"i-1","userId":"u-1"}}`
	e := one(t, handle(webhook(body)))
	if e.Subject != "Linear issue LIN-1778" || !strings.HasPrefix(e.Payload.(string), "Comment on Linear issue LIN-1778 by Uma\nhttps://linear.app/issue/LIN-1778/foo-bar#comment-77ab") {
		t.Errorf("event = %+v", e)
	}
	one(t, handle(with(webhook(body), "teams", "lin")))
	none(t, handle(with(webhook(body), "teams", "ENG")))

	for _, link := range []string{"", "javascript:alert(1)", "https://linear.app/acme/team/ENG", "https://linear.app/acme/issue"} {
		none(t, handle(webhook(`{"action":"create","type":"Comment",`+actor+`,"url":"`+link+`","data":{"body":"hi","userId":"u-1"}}`)))
	}
}

func TestCommentUpdated(t *testing.T) {
	e := one(t, handle(commentEvent("update", `"now with steps"`, `,"updatedFrom":{"body":"x","editedAt":null,"updatedAt":"y"}`)))
	if want := "Comment on Linear issue ENG-7 edited by Cy: Login fails"; e.Name != "linear.comment.updated" || !strings.HasPrefix(e.Payload.(string), want) ||
		!strings.HasSuffix(e.Payload.(string), "\n\nComment:\nnow with steps") {
		t.Errorf("event = %+v", e)
	}
	one(t, handle(commentEvent("update", `"x"`, "")))
	// A thread resolved changes no body: no edit.
	none(t, handle(commentEvent("update", `"x"`, `,"updatedFrom":{"resolvedAt":null,"resolvingUserId":null}`)))
	// The author did not edit it: the actor did.
	in := webhook(`{"action":"update","type":"Comment","actor":{"id":"z-9"},"data":` + commentJSON(`"x"`) + `}`)
	none(t, handle(in))
}

func TestEventsOfNoInterest(t *testing.T) {
	none(t, handle(commentEvent("remove", `"x"`, "")))
	none(t, handle(webhook(`{"action":"create","type":"IssueLabel",`+actor+`,"data":{"id":"l","name":"agent"}}`)))
	none(t, handle(webhook(`{"action":"create","type":"Reaction",`+actor+`,"data":{"emoji":"+1"}}`)))
	none(t, handle(webhook(`{"action":"create","type":"Issue",`+actor+`,"data":{"title":"no identifier",`+mine+`}}`)))
	none(t, handle(webhook(`{"action":"create","type":"Issue",`+actor+`,"data":"not an object"}`)))
	none(t, handle(webhook(`{"action":"create","type":"Issue",`+actor+`}`)))
	none(t, handle(webhook(`{}`)))
}

func TestFilters(t *testing.T) {
	created := func() sdk.In { return issueEvent("create", "") }
	one(t, handle(with(created(), "teams", "OPS", "eng")))
	none(t, handle(with(created(), "teams", "OPS")))
	// Without a team, the identifier's prefix is the team.
	bare := func() sdk.In {
		return webhook(`{"action":"create","type":"Issue",` + actor + `,"data":{"identifier":"OPS-2",` + mine + `}}`)
	}
	one(t, handle(with(bare(), "teams", "OPS")))
	none(t, handle(with(bare(), "teams", "OP")))

	one(t, handle(with(created(), "labels", "ops", "bug")))
	one(t, handle(with(created(), "labels", "AGENT")))
	none(t, handle(with(created(), "labels", "agents")))
	none(t, handle(with(bare(), "labels", "agent")))
	// A comment's request names no labels, so they never hold it back.
	one(t, handle(with(commentEvent("create", `"hi"`, ""), "labels", "nope")))

	one(t, handle(with(created(), "assignees", "z-9", "a-1")))
	none(t, handle(with(created(), "assignees", "Ada"))) // never by name
	none(t, handle(with(created(), "assignees", "u-1"))) // who acted is not the assignee
	none(t, handle(webhook(`{"action":"create","type":"Issue",`+actor+`,"data":{"identifier":"ENG-1","assigneeId":null}}`)))
	// The assignee named only in its object counts.
	one(t, handle(webhook(`{"action":"create","type":"Issue",`+actor+`,"data":{"identifier":"ENG-1","assignee":{"id":"a-1"}}}`)))
	none(t, handle(webhook(`{"action":"create","type":"Issue",`+actor+`,"data":{"identifier":"ENG-1","assignee":{"name":"Ada"}}}`)))

	one(t, handle(with(created(), "actors", "u-1")))
	none(t, handle(with(created(), "actors", "Uma"))) // never by name
	none(t, handle(with(created(), "actors", "a-1"))) // the assignee did not act
	none(t, handle(webhook(`{"action":"create","type":"Issue","data":`+issueJSON+`}`)))

	in := with(with(with(created(), "teams", "ENG"), "labels", "bug"), "assignees", "a-1")
	one(t, handle(with(in, "actors", "u-1")))
	none(t, handle(with(in, "actors", "z-9")))
}

// A comment's issue names its assignee only sometimes: when it does, it must
// be one of the assignees; when not, Actors alone decides.
func TestACommentsAssignee(t *testing.T) {
	comment := func(issue string) sdk.In {
		return webhook(`{"action":"create","type":"Comment","actor":{"id":"c-1"},"data":{"body":"hi","userId":"c-1","issue":{"identifier":"ENG-7"` + issue + `}}}`)
	}
	one(t, handle(comment(``)))
	one(t, handle(comment(`,"assigneeId":"a-1"`)))
	none(t, handle(comment(`,"assigneeId":"z-9"`)))
	none(t, handle(comment(`,"assignee":{"id":"z-9"}`)))
	// Its author or its actor may be the one who acts.
	one(t, handle(with(comment(``), "actors", "c-1")))
	none(t, handle(with(comment(``), "actors", "u-1")))
	one(t, handle(with(webhook(`{"action":"create","type":"Comment","data":{"body":"hi","user":{"id":"c-1"},"issue":{"identifier":"ENG-7"}}}`), "actors", "c-1")))
}

// An agent working in Linear as one of the actors must not start a task with
// its own comment or change.
func TestIgnoredAccountsNeverFire(t *testing.T) {
	none(t, handle(with(commentEvent("create", `"done"`, ""), "ignore", "c-1")))
	none(t, handle(with(issueEvent("update", ""), "ignore", "u-1")))
	// A comment written by an ignored app, whatever the actor.
	none(t, handle(with(webhook(`{"action":"create","type":"Comment","actor":{"id":"u-1"},"data":{"body":"hi","userId":"bot-1","issue":{"identifier":"ENG-7"}}}`), "ignore", "bot-1")))
	one(t, handle(with(issueEvent("update", ""), "ignore", "a-1", "c-1")))
}

func TestChangedFields(t *testing.T) {
	updated := func(fields ...string) sdk.In {
		var from []string
		for _, f := range fields {
			from = append(from, `"`+f+`":"x"`)
		}
		return issueEvent("update", `,"updatedFrom":{`+strings.Join(from, ",")+`}`)
	}
	one(t, handle(with(updated("sortOrder", "stateId"), "fields", "assignee", "Status")))
	one(t, handle(with(updated("stateId"), "fields", "state")))
	one(t, handle(with(updated("stateId"), "fields", "stateId")))
	one(t, handle(with(updated("labelIds"), "fields", "labels")))
	one(t, handle(with(updated("assigneeId"), "fields", "assignee")))
	one(t, handle(with(updated("title"), "fields", "Title")))
	none(t, handle(with(updated("title", "priority"), "fields", "status")))
	none(t, handle(with(updated("labelIds"), "fields", "label")))
	// An update Linear sends without updatedFrom changes no field it names.
	none(t, handle(with(issueEvent("update", ""), "fields", "status")))
	// Only updates have changes to filter.
	one(t, handle(with(issueEvent("create", ""), "fields", "status")))
}

func TestCommentKeywords(t *testing.T) {
	one(t, handle(with(commentEvent("create", `"/Agent please look"`, ""), "commentKeywords", "", "/agent")))
	one(t, handle(with(commentEvent("update", `"ping @agent"`, ""), "commentKeywords", "/agent", "@AGENT")))
	none(t, handle(with(commentEvent("create", `"just a note"`, ""), "commentKeywords", "/agent")))
	none(t, handle(with(commentEvent("create", `"anything"`, ""), "commentKeywords", "")))
	// Only comments have words to look for.
	one(t, handle(with(issueEvent("create", ""), "commentKeywords", "/agent")))
}

func TestDedupKey(t *testing.T) {
	in := issueEvent("create", "")
	in.Request.Headers["linear-delivery"] = []string{strings.Repeat("x", 256)}
	if e := one(t, handle(in)); len(e.DedupKey) > sdk.MaxDedupKeyLength || !strings.HasPrefix(e.DedupKey, "sha256:") {
		t.Errorf("an over-long delivery id gave the key %q", e.DedupKey)
	}
	delete(in.Request.Headers, "linear-delivery")
	if e := one(t, handle(in)); e.DedupKey != "" {
		t.Errorf("no delivery id gave the key %q", e.DedupKey)
	}
}

func TestLinks(t *testing.T) {
	for _, tc := range []struct {
		top, issue string
		comment    bool
		want       string
	}{
		{"https://linear.app/a/issue/E-1/x", "https://linear.app/a/issue/E-1/y", false, "https://linear.app/a/issue/E-1/y"},
		{"https://linear.app/a/issue/E-1/x#comment-1", "https://linear.app/a/issue/E-1/y", true, "https://linear.app/a/issue/E-1/x#comment-1"},
		{"https://linear.app/a/issue/E-1/x", "javascript:alert(1)", false, "https://linear.app/a/issue/E-1/x"},
		{"/issue/E-1", "https://%zz", true, ""},
		{"", "", false, ""},
	} {
		if got := issueLink(payload{URL: tc.top}, &issue{URL: tc.issue}, tc.comment); got != tc.want {
			t.Errorf("issueLink(%q, %q, %v) = %q, want %q", tc.top, tc.issue, tc.comment, got, tc.want)
		}
	}
}

func TestLongTextIsCut(t *testing.T) {
	long := strings.Repeat("é", maxDescription) // two bytes each
	data, _ := json.Marshal(map[string]any{"identifier": "ENG-1", "assigneeId": "a-1", "title": strings.Repeat("s", 600), "description": long})
	p := one(t, handle(webhook(`{"action":"create","type":"Issue",`+actor+`,"data":`+string(data)+`}`))).Payload.(string)
	desc := p[strings.Index(p, "Description:\n")+len("Description:\n"):]
	if !strings.HasSuffix(desc, "\n… (cut; the rest is in Linear)") || len(desc) > maxDescription+64 ||
		!strings.Contains(p, strings.Repeat("s", 512)+"\n") || strings.Contains(p, strings.Repeat("s", 513)) {
		t.Errorf("cut payload is %d bytes, description %d", len(p), len(desc))
	}
	data, _ = json.Marshal(map[string]any{"body": strings.Repeat("c", maxComment+1), "userId": "c-1", "issue": map[string]any{"identifier": "ENG-1"}})
	p = one(t, handle(webhook(`{"action":"create","type":"Comment","data":`+string(data)+`}`))).Payload.(string)
	if !strings.HasSuffix(p, strings.Repeat("c", maxComment)+"\n… (cut; the rest is in Linear)") {
		t.Errorf("a long comment = %q", p[len(p)-60:])
	}
	if got := cut("aé", 2, "…"); got != "a…" {
		t.Errorf("cut on a rune = %q", got)
	}
	v := strings.Repeat("v", maxValue+1)
	e := one(t, handle(webhook(`{"action":"update","type":"Issue",`+actor+`,"data":{"identifier":"ENG-1",`+mine+`,"state":{"name":"`+v+`"},"f":""},"updatedFrom":{"f":"`+v+`"}}`)))
	if p := e.Payload.(string); !strings.Contains(p, "Status: "+v[:maxValue]+"…") || !strings.Contains(p, "- f: "+v[:maxValue]+"… → (none)") {
		t.Errorf("long values = %q", p)
	}
	if got := subject(&issue{Identifier: "ENG-1", Title: strings.Repeat("t", 100)}); len([]rune(got)) != sdk.MaxSubjectLength {
		t.Errorf("a long subject = %q", got)
	}
}

func TestScalar(t *testing.T) {
	for raw, want := range map[string]string{`"a"`: "a", `2`: "2", `1.5`: "1.5", `true`: "true", `null`: "", `{}`: "", `[1]`: "", ``: "", `x`: ""} {
		if got := scalar(json.RawMessage(raw)); got != want {
			t.Errorf("scalar(%s) = %q, want %q", raw, got, want)
		}
	}
	if got := priorityName("7"); got != "7" {
		t.Errorf("priorityName(7) = %q", got)
	}
	if got := priorityName("0"); got != "No priority" {
		t.Errorf("priorityName(0) = %q", got)
	}
}

// The dedup key comes from the signed body, so a body sent again with a
// Linear-Delivery header of its own is still a duplicate.
func TestTheDedupKeyComesFromTheSignedBody(t *testing.T) {
	body := `{"action":"update","type":"Issue",` + actor + `,"data":{"id":"i-1","updatedAt":"2026-12-19T05:00:00.000Z","identifier":"ENG-7",` + mine + `}}`
	want := "Issue:update:i-1:2026-12-19T05:00:00.000Z"
	for _, delivery := range []string{"d-1", "replayed", strings.Repeat("x", 300), ""} {
		in := webhook(body)
		in.Request.Headers["linear-delivery"] = []string{delivery}
		if e := one(t, handle(in)); e.DedupKey != want {
			t.Errorf("Linear-Delivery %.10q gave the key %q, want %q", delivery, e.DedupKey, want)
		}
	}
	// Another change to the same issue is another key.
	if e := one(t, handle(webhook(strings.Replace(body, "05:00:00", "05:00:01", 1)))); e.DedupKey == want {
		t.Errorf("a later change shares the key %q", e.DedupKey)
	}
	// So is a comment's edit, and its action.
	comment := `{"action":"update","type":"Comment","actor":{"id":"c-1"},"data":{"id":"cm-1","updatedAt":"u","body":"x","userId":"c-1","issue":{"identifier":"ENG-7"}}}`
	if e := one(t, handle(webhook(comment))); e.DedupKey != "Comment:update:cm-1:u" {
		t.Errorf("a comment's key = %q", e.DedupKey)
	}
	// A body naming no change falls back to the header.
	if e := one(t, handle(webhook(`{"action":"create","type":"Issue",`+actor+`,"data":{"id":"i-1","identifier":"ENG-7",`+mine+`}}`))); e.DedupKey != "d-1" {
		t.Errorf("no updatedAt gave the key %q", e.DedupKey)
	}
	long := strings.Replace(body, `"id":"i-1"`, `"id":"`+strings.Repeat("i", 300)+`"`, 1)
	if e := one(t, handle(webhook(long))); len(e.DedupKey) > sdk.MaxDedupKeyLength || !strings.HasPrefix(e.DedupKey, "sha256:") {
		t.Errorf("a long id made the key %q", e.DedupKey)
	}
}

// With Labels agent and Changed fields labels, as LINEAR.md sets them up, only
// adding agent fires: another label added to an issue already labelled for
// the agent starts no second task.
func TestOnlyAddingALabelFires(t *testing.T) {
	updated := func(before string, labels string) sdk.In {
		in := webhook(`{"action":"update","type":"Issue",` + actor + `,"data":{"identifier":"ENG-7",` + mine + `,"labels":` + labels + `},"updatedFrom":{"labelIds":` + before + `}}`)
		return with(with(in, "labels", "agent"), "fields", "labels")
	}
	both := `[{"id":"l-1","name":"agent"},{"id":"l-2","name":"bug"}]`
	one(t, handle(updated(`["l-2"]`, both)))
	one(t, handle(updated(`null`, both)))
	none(t, handle(updated(`["l-1"]`, both)))                                  // bug added
	none(t, handle(updated(`["l-1","l-2"]`, `[{"id":"l-1","name":"agent"}]`))) // bug removed
	// Labels it cannot tell apart count as added.
	one(t, handle(updated(`"l-1"`, both)))
	one(t, handle(updated(`["l-1"]`, `[{"name":"agent"}]`)))
	// A change to anything else, on an issue labelled agent, is not held back.
	in := with(issueEvent("update", `,"updatedFrom":{"stateId":"s-1"}`), "labels", "agent")
	one(t, handle(in))
	one(t, handle(with(issueEvent("create", ""), "labels", "agent")))
}

// With Labels agent and Changed fields status, a move to another state that
// also adds an unrelated label is still the change asked for: the label only
// picks the issue. Bookkeeping beside a label change does not count.
func TestALabelAddedWithAnotherChangeStillFires(t *testing.T) {
	both := `[{"id":"l-1","name":"agent"},{"id":"l-2","name":"bug"}]`
	updated := func(from string) sdk.In {
		return webhook(`{"action":"update","type":"Issue",` + actor + `,"data":{"identifier":"ENG-7",` + mine + `,"labels":` + both + `},"updatedFrom":` + from + `}`)
	}
	one(t, handle(with(with(updated(`{"stateId":"s-1","labelIds":["l-1"]}`), "labels", "agent"), "fields", "status")))
	one(t, handle(with(updated(`{"title":"old","labelIds":["l-1"]}`), "labels", "agent")))
	none(t, handle(with(updated(`{"updatedAt":"2026-12-18T10:00:00.000Z","labelIds":["l-1"]}`), "labels", "agent")))
}
