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

func delivery(kind, body string, branches ...string) sdk.In {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(body))
	in := sdk.In{
		Inputs: map[string]json.RawMessage{"webhookSecret": json.RawMessage(`"` + secret + `"`)},
		Request: sdk.Request{Body: []byte(body), Headers: map[string][]string{
			"x-github-event":      {kind},
			"x-github-delivery":   {"d-1"},
			"x-hub-signature-256": {"sha256=" + hex.EncodeToString(mac.Sum(nil))},
		}},
	}
	if branches != nil {
		in.Inputs["branches"], _ = json.Marshal(branches)
	}
	return in
}

const workflowRun = `{"action":"completed","repository":{"full_name":"agentrq/agentrq"},"workflow_run":{"name":"test","head_branch":"%s","head_sha":"5c9201cf0000","conclusion":"%s","html_url":"https://github.com/agentrq/agentrq/actions/runs/1","head_commit":{"message":"fix: it\nbody","author":{"name":"Ada"}}}}`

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
	in := delivery("ping", `{}`)
	in.Request.Body = []byte(`{"changed":true}`)
	if res := handle(in); res.Accept {
		t.Error("a body that does not match its signature was accepted")
	}
	in = delivery("ping", `{}`)
	in.Request.Headers["x-hub-signature-256"] = []string{"sha1=abc"}
	if res := handle(in); res.Accept {
		t.Error("a signature without sha256= was accepted")
	}
	in = delivery("ping", `{}`)
	in.Inputs["webhookSecret"] = json.RawMessage(`"other"`)
	if res := handle(in); res.Accept {
		t.Error("another secret was accepted")
	}
	if res := handle(delivery("ping", `not json`)); res.Accept {
		t.Error("a body that is not JSON was accepted")
	}
	none(t, handle(delivery("ping", `{"zen":"Keep it simple."}`)))
}

func TestWorkflowRuns(t *testing.T) {
	e := one(t, handle(delivery("workflow_run", fmt.Sprintf(workflowRun, "main", "failure"))))
	want := "Workflow `test` failed on `main` @ 5c9201c in agentrq/agentrq\nRun: https://github.com/agentrq/agentrq/actions/runs/1\nCommit: fix: it (Ada)"
	if e.Name != "ci.failed" || e.Payload != want || e.DedupKey != "d-1" || len(e.FAQ) != 4 {
		t.Errorf("event = %+v", e)
	}
	if want := "CI failed on main: test"; e.Subject != want {
		t.Errorf("a failed run has the subject %q, want %q", e.Subject, want)
	}
	if e := one(t, handle(delivery("workflow_run", fmt.Sprintf(workflowRun, "main", "timed_out")))); e.Name != "ci.failed" || !strings.Contains(e.Payload.(string), "timed out") {
		t.Errorf("timed out = %+v", e)
	}
	if e := one(t, handle(delivery("workflow_run", fmt.Sprintf(workflowRun, "main", "success")))); e.Name != "ci.succeeded" {
		t.Errorf("success = %+v", e)
	}
	none(t, handle(delivery("workflow_run", fmt.Sprintf(workflowRun, "main", "cancelled"))))
	none(t, handle(delivery("workflow_run", strings.Replace(fmt.Sprintf(workflowRun, "main", "failure"), "completed", "requested", 1))))
}

func TestBranchesFilter(t *testing.T) {
	failed := func(branch string, globs ...string) sdk.Result {
		return handle(delivery("workflow_run", fmt.Sprintf(workflowRun, branch, "failure"), globs...))
	}
	one(t, failed("release/1.2", "main", "release/*"))
	none(t, failed("feature/x", "main", "release/*"))
	one(t, failed("anything"))
}

func TestRepositoriesFilter(t *testing.T) {
	failed := func(repos ...string) sdk.Result {
		in := delivery("workflow_run", fmt.Sprintf(workflowRun, "main", "failure"))
		if repos != nil {
			in.Inputs["repositories"], _ = json.Marshal(repos)
		}
		return handle(in)
	}
	one(t, failed())
	one(t, failed("agentrq/agentrq"))
	one(t, failed("other/x", "AgentRQ/*"))
	none(t, failed("agentrq/agentrq-landing", "other/*"))
}

func TestPullRequests(t *testing.T) {
	const pr = `{"action":"%s","repository":{"full_name":"o/r"},"pull_request":{"number":7,"title":"Add hooks","html_url":"https://github.com/o/r/pull/7","user":{"login":"ada"},"base":{"ref":"main"},"head":{"ref":"feat/hooks"}}%s}`
	e := one(t, handle(delivery("pull_request", fmt.Sprintf(pr, "opened", ""))))
	if want := "Pull request #7 opened by ada in o/r: Add hooks\n`feat/hooks` → `main`\nhttps://github.com/o/r/pull/7"; e.Name != "pr.opened" || e.Payload != want {
		t.Errorf("opened = %+v", e)
	}
	if want := "GH P#7: Add hooks"; e.Subject != want {
		t.Errorf("a pull request has the subject %q, want %q", e.Subject, want)
	}
	e = one(t, handle(delivery("pull_request", fmt.Sprintf(pr, "review_requested", `,"requested_reviewer":{"login":"bob"}`))))
	if e.Name != "pr.review_requested" || !strings.Contains(e.Payload.(string), "review requested from bob") {
		t.Errorf("review requested = %+v", e)
	}
	e = one(t, handle(delivery("pull_request", fmt.Sprintf(pr, "review_requested", ""))))
	if !strings.Contains(e.Payload.(string), "#7 review requested in") {
		t.Errorf("a team review = %+v", e)
	}
	long := strings.Replace(fmt.Sprintf(pr, "opened", ""), "Add hooks", strings.Repeat("x", 100), 1)
	if s := one(t, handle(delivery("pull_request", long))).Subject; !strings.HasPrefix(s, "GH P#7: xxx") || !strings.HasSuffix(s, "…") || utf8.RuneCountInString(s) != sdk.MaxSubjectLength {
		t.Errorf("a long title is cropped to %q", s)
	}
	none(t, handle(delivery("pull_request", fmt.Sprintf(pr, "closed", ""))))
	none(t, handle(delivery("pull_request", fmt.Sprintf(pr, "opened", ""), "release/*")))
}

func TestPullRequestLabels(t *testing.T) {
	const pr = `{"action":"labeled","label":{"name":"%s"},"repository":{"full_name":"o/r"},"pull_request":{"number":7,"title":"Add hooks","html_url":"https://github.com/o/r/pull/7","user":{"login":"%s"},"base":{"ref":"main"},"head":{"ref":"feat/hooks"}}}`
	labeled := func(label, author string, labels, authors []string, branches ...string) sdk.Result {
		in := delivery("pull_request", fmt.Sprintf(pr, label, author), branches...)
		if labels != nil {
			in.Inputs["labels"], _ = json.Marshal(labels)
		}
		if authors != nil {
			in.Inputs["authors"], _ = json.Marshal(authors)
		}
		return handle(in)
	}
	e := one(t, labeled("code-review", "mustafaturan", []string{"code-review"}, []string{"mustafaturan"}))
	if want := "Pull request #7 by mustafaturan labeled `code-review` in o/r: Add hooks\n`feat/hooks` → `main`\nhttps://github.com/o/r/pull/7"; e.Name != "pr.labeled" || e.Payload != want || len(e.FAQ) != 3 {
		t.Errorf("labeled = %+v", e)
	}
	if want := "GH P#7: Add hooks"; e.Subject != want {
		t.Errorf("a labeled pull request has the subject %q, want %q", e.Subject, want)
	}
	one(t, labeled("Code-Review", "MustafaTuran", []string{"bug", "code-review"}, []string{"ada", "mustafaturan"}))
	one(t, labeled("anything", "anyone", nil, nil))
	none(t, labeled("bug", "mustafaturan", []string{"code-review"}, nil))
	none(t, labeled("code-review", "ada", nil, []string{"mustafaturan"}))
	none(t, labeled("code-review", "mustafaturan", nil, nil, "release/*"))
	none(t, handle(delivery("pull_request", strings.Replace(fmt.Sprintf(pr, "code-review", "ada"), "labeled", "unlabeled", 1))))
}

func TestIssuesAndReleases(t *testing.T) {
	e := one(t, handle(delivery("issues", `{"action":"opened","repository":{"full_name":"o/r"},"issue":{"number":3,"title":"Bug","html_url":"https://github.com/o/r/issues/3","user":{"login":"ada"}}}`)))
	if e.Name != "issue.opened" || e.Payload != "Issue #3 opened by ada in o/r: Bug\nhttps://github.com/o/r/issues/3" {
		t.Errorf("issue = %+v", e)
	}
	if want := "GH I#3: Bug"; e.Subject != want {
		t.Errorf("an issue has the subject %q, want %q", e.Subject, want)
	}
	e = one(t, handle(delivery("release", `{"action":"published","repository":{"full_name":"o/r"},"release":{"tag_name":"v1.0.0","name":"One","html_url":"https://github.com/o/r/releases/tag/v1.0.0"}}`)))
	if e.Name != "release.published" || e.Payload != "Release v1.0.0 (One) published in o/r\nhttps://github.com/o/r/releases/tag/v1.0.0" {
		t.Errorf("release = %+v", e)
	}
	if want := "GitHub release v1.0.0"; e.Subject != want {
		t.Errorf("a release has the subject %q, want %q", e.Subject, want)
	}
	none(t, handle(delivery("issues", `{"action":"closed","issue":{"number":3}}`)))
}

func TestPushes(t *testing.T) {
	const push = `{"ref":"%s","compare":"https://github.com/o/r/compare/a...b","repository":{"full_name":"o/r"},"pusher":{"name":"ada"},"commits":%s}`
	e := one(t, handle(delivery("push", fmt.Sprintf(push, "refs/heads/main", `[{"id":"aaaaaaaaaa","message":"one\nmore"},{"id":"bbb","message":"two"}]`))))
	want := "ada pushed 2 commit(s) to `main` in o/r\nhttps://github.com/o/r/compare/a...b\n- aaaaaaa one\n- bbb two"
	if e.Name != "push" || e.Payload != want {
		t.Errorf("push = %q", e.Payload)
	}
	if want := "Push to main in o/r"; e.Subject != want {
		t.Errorf("a push has the subject %q, want %q", e.Subject, want)
	}
	none(t, handle(delivery("push", fmt.Sprintf(push, "refs/tags/v1", `[{"id":"a","message":"m"}]`))))
	none(t, handle(delivery("push", fmt.Sprintf(push, "refs/heads/main", `[]`))))
	none(t, handle(delivery("push", fmt.Sprintf(push, "refs/heads/main", `[{"id":"a","message":"m"}]`), "release/*")))
}

func TestDependabotAlerts(t *testing.T) {
	const alert = `{"action":"%s","repository":{"full_name":"o/r"},"alert":{"number":4,"state":"open","html_url":"https://github.com/o/r/security/dependabot/4",` +
		`"dependency":{"package":{"ecosystem":"npm","name":"lodash"},"manifest_path":"frontend/package-lock.json","scope":"runtime"},` +
		`"security_advisory":{"ghsa_id":"GHSA-xxxx-yyyy-zzzz","cve_id":%s,"summary":"Prototype pollution in lodash","severity":"high"},` +
		`"security_vulnerability":{"severity":"high","vulnerable_version_range":"< 4.17.21","first_patched_version":%s}}}`
	e := one(t, handle(delivery("dependabot_alert", fmt.Sprintf(alert, "created", `"CVE-2021-23337"`, `{"identifier":"4.17.21"}`))))
	want := "Dependabot alert #4 opened in o/r: Prototype pollution in lodash\nSeverity: high\nPackage: lodash (npm) in frontend/package-lock.json\n" +
		"Vulnerable: < 4.17.21; patched in 4.17.21\nAdvisory: GHSA-xxxx-yyyy-zzzz, CVE-2021-23337\nhttps://github.com/o/r/security/dependabot/4"
	if e.Name != "dependabot.alert" || e.Payload != want || e.DedupKey != "d-1" || len(e.FAQ) != 4 {
		t.Errorf("alert = %+v", e)
	}
	if want := "GH D#4: Prototype pollution in lodash"; e.Subject != want {
		t.Errorf("an alert has the subject %q, want %q", e.Subject, want)
	}
	e = one(t, handle(delivery("dependabot_alert", fmt.Sprintf(alert, "auto_reopened", `null`, `null`))))
	if p := e.Payload.(string); !strings.Contains(p, "#4 auto reopened") || !strings.Contains(p, "patched in none yet") || !strings.Contains(p, "Advisory: GHSA-xxxx-yyyy-zzzz\n") {
		t.Errorf("an alert with no CVE or patch = %q", p)
	}
	for _, action := range []string{"reopened", "reintroduced"} {
		one(t, handle(delivery("dependabot_alert", fmt.Sprintf(alert, action, `null`, `null`))))
	}
	for _, action := range []string{"fixed", "dismissed", "auto_dismissed", "assignees_changed", "withdrawn"} {
		none(t, handle(delivery("dependabot_alert", fmt.Sprintf(alert, action, `null`, `null`))))
	}
	in := delivery("dependabot_alert", fmt.Sprintf(alert, "created", `null`, `null`))
	in.Inputs["repositories"], _ = json.Marshal([]string{"other/*"})
	none(t, handle(in))
	none(t, handle(delivery("dependabot_alert", `{"action":"created","repository":{"full_name":"o/r"}}`)))
}

// The dedup key comes from the signed body, so a body sent again under
// another X-GitHub-Delivery is still a duplicate, while what may happen twice
// (a re-run, a review re-requested, a label added again) is told apart.
func TestTheDedupKeyComesFromTheSignedBody(t *testing.T) {
	const repo = `"repository":{"full_name":"Agentrq/Agentrq"}`
	pr := func(action, extra string) string {
		return `{"action":"` + action + `",` + repo + `,"pull_request":{"number":7,"title":"T","updated_at":"2026-12-19T05:00:00Z","user":{"login":"octocat"},"base":{"ref":"main"},"head":{"ref":"f"}}` + extra + `}`
	}
	for _, c := range []struct{ kind, body, want string }{
		{"workflow_run", `{"action":"completed",` + repo + `,"workflow_run":{"id":99,"run_attempt":2,"name":"test","head_branch":"main","conclusion":"failure"}}`, "run:agentrq/agentrq:99:2"},
		{"workflow_run", `{"action":"completed",` + repo + `,"workflow_run":{"id":99,"run_attempt":1,"name":"test","head_branch":"main","conclusion":"success"}}`, "run:agentrq/agentrq:99:1"},
		{"pull_request", pr("opened", ""), "pr:agentrq/agentrq:7:opened"},
		{"pull_request", pr("review_requested", `,"requested_reviewer":{"login":"ada"}`), "pr:agentrq/agentrq:7:review_requested:ada:2026-12-19T05:00:00Z"},
		{"pull_request", pr("review_requested", `,"requested_team":{"slug":"core"}`), "pr:agentrq/agentrq:7:review_requested:team/core:2026-12-19T05:00:00Z"},
		{"pull_request", pr("labeled", `,"label":{"name":"code-review"}`), "pr:agentrq/agentrq:7:labeled:code-review:2026-12-19T05:00:00Z"},
		{"issues", `{"action":"opened",` + repo + `,"issue":{"number":12,"title":"T","user":{"login":"o"}}}`, "issue:agentrq/agentrq:12:opened"},
		{"release", `{"action":"published",` + repo + `,"release":{"id":5,"tag_name":"v1"}}`, "release:agentrq/agentrq:5:published"},
		{"push", `{` + repo + `,"ref":"refs/heads/main","before":"aaa","after":"bbb","commits":[{"id":"bbb","message":"m"}]}`, "push:agentrq/agentrq:refs/heads/main:aaa:bbb"},
		{"dependabot_alert", `{"action":"reopened",` + repo + `,"alert":{"number":3,"updated_at":"2026-12-19T06:00:00Z"}}`, "alert:agentrq/agentrq:3:reopened:2026-12-19T06:00:00Z"},
	} {
		for _, header := range []string{"d-1", "replayed", ""} {
			in := delivery(c.kind, c.body)
			in.Request.Headers["x-github-delivery"] = []string{header}
			if e := one(t, handle(in)); e.DedupKey != c.want {
				t.Errorf("%s with X-GitHub-Delivery %q: key %q, want %q", c.kind, header, e.DedupKey, c.want)
			}
		}
	}
	// A body that does not say falls back to X-GitHub-Delivery, cut to what
	// the server takes.
	for kind, body := range map[string]string{
		"workflow_run":     `{"action":"completed",` + repo + `,"workflow_run":{"run_attempt":1,"name":"test","head_branch":"main","conclusion":"failure"}}`,
		"pull_request":     pr("review_requested", ""),
		"release":          `{"action":"published",` + repo + `,"release":{"tag_name":"v1"}}`,
		"dependabot_alert": `{"action":"created",` + repo + `,"alert":{"number":3}}`,
	} {
		if e := one(t, handle(delivery(kind, body))); e.DedupKey != "d-1" {
			t.Errorf("%s without its ids: key %q, want the header's", kind, e.DedupKey)
		}
	}
	in := delivery("pull_request", pr("review_requested", ""))
	in.Request.Headers["x-github-delivery"] = []string{strings.Repeat("x", 300)}
	if e := one(t, handle(in)); len(e.DedupKey) > sdk.MaxDedupKeyLength {
		t.Errorf("a long header gave a %d-byte key", len(e.DedupKey))
	}
}
