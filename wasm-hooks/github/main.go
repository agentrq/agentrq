// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: Apache-2.0

// Command github is the built-in hook for a GitHub repository or
// organisation webhook. It checks X-Hub-Signature-256 and writes events an
// agent can act on, not GitHub's payloads as they come.
package main

import (
	"cmp"
	_ "embed"
	"encoding/json"
	"fmt"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/agentrq/agentrq/wasm-hooks/sdk"
)

//go:embed icon.svg
var icon string

var manifest = sdk.Manifest{
	Name:        "github",
	Version:     "1.5.0",
	Icon:        sdk.SVGIcon(icon),
	Description: "CI runs, pull requests, issues, releases, pushes and Dependabot alerts. Checks X-Hub-Signature-256.",
	Inputs: []sdk.Input{
		{Name: "webhookSecret", Label: "Webhook secret", Type: "string", Secret: true, Required: true},
		{Name: "branches", Label: "Branches, as globs such as release/* (empty is every branch)", Placeholder: "main, release/*", Type: "array", Items: "string"},
		{Name: "repositories", Label: "Repositories, as globs such as agentrq/* (empty is all)", Placeholder: "agentrq/agentrq", Type: "array", Items: "string"},
		{Name: "labels", Label: "Labels for pr.labeled (empty is any label)", Placeholder: "code-review", Type: "array", Items: "string"},
		{Name: "authors", Label: "Authors for pr.labeled, as GitHub logins (empty is anyone)", Placeholder: "octocat", Type: "array", Items: "string"},
	},
	Events: []sdk.Event{
		{Name: "ci.failed", Description: "A GitHub Actions workflow run finished with failure or timed out"},
		{Name: "ci.succeeded", Description: "A GitHub Actions workflow run finished with success"},
		{Name: "pr.opened", Description: "A pull request was opened"},
		{Name: "pr.review_requested", Description: "A review was requested on a pull request"},
		{Name: "pr.labeled", Description: "A label was added to a pull request"},
		{Name: "issue.opened", Description: "An issue was opened"},
		{Name: "release.published", Description: "A release was published"},
		{Name: "push", Description: "Commits were pushed to a branch"},
		{Name: "dependabot.alert", Description: "A Dependabot alert was opened, reopened or reintroduced"},
	},
}

func main() { sdk.Main(manifest, handle) }

type repo struct {
	FullName string `json:"full_name"`
}

type user struct {
	Login string `json:"login"`
}

type payload struct {
	Action      string `json:"action"`
	Repository  repo   `json:"repository"`
	WorkflowRun *struct {
		ID         int64  `json:"id"`
		RunAttempt int    `json:"run_attempt"`
		Name       string `json:"name"`
		HeadBranch string `json:"head_branch"`
		HeadSHA    string `json:"head_sha"`
		Conclusion string `json:"conclusion"`
		HTMLURL    string `json:"html_url"`
		HeadCommit struct {
			Message string `json:"message"`
			Author  struct {
				Name string `json:"name"`
			} `json:"author"`
		} `json:"head_commit"`
	} `json:"workflow_run"`
	PullRequest *struct {
		Number    int    `json:"number"`
		Title     string `json:"title"`
		HTMLURL   string `json:"html_url"`
		UpdatedAt string `json:"updated_at"`
		User      user   `json:"user"`
		Base      struct {
			Ref string `json:"ref"`
		} `json:"base"`
		Head struct {
			Ref string `json:"ref"`
		} `json:"head"`
	} `json:"pull_request"`
	RequestedReviewer *user `json:"requested_reviewer"`
	RequestedTeam     *struct {
		Slug string `json:"slug"`
	} `json:"requested_team"`
	Label struct {
		Name string `json:"name"`
	} `json:"label"`
	Issue *struct {
		Number  int    `json:"number"`
		Title   string `json:"title"`
		HTMLURL string `json:"html_url"`
		User    user   `json:"user"`
	} `json:"issue"`
	Release *struct {
		ID      int64  `json:"id"`
		TagName string `json:"tag_name"`
		Name    string `json:"name"`
		HTMLURL string `json:"html_url"`
	} `json:"release"`
	Ref     string `json:"ref"`
	Before  string `json:"before"`
	After   string `json:"after"`
	Compare string `json:"compare"`
	Pusher  struct {
		Name string `json:"name"`
	} `json:"pusher"`
	Commits []struct {
		ID      string `json:"id"`
		Message string `json:"message"`
	} `json:"commits"`
	Alert *struct {
		Number     int    `json:"number"`
		HTMLURL    string `json:"html_url"`
		UpdatedAt  string `json:"updated_at"`
		Dependency struct {
			Package struct {
				Ecosystem string `json:"ecosystem"`
				Name      string `json:"name"`
			} `json:"package"`
			ManifestPath string `json:"manifest_path"`
		} `json:"dependency"`
		SecurityAdvisory struct {
			GHSAID  string `json:"ghsa_id"`
			CVEID   string `json:"cve_id"`
			Summary string `json:"summary"`
		} `json:"security_advisory"`
		SecurityVulnerability struct {
			Severity               string `json:"severity"`
			VulnerableVersionRange string `json:"vulnerable_version_range"`
			FirstPatchedVersion    *struct {
				Identifier string `json:"identifier"`
			} `json:"first_patched_version"`
		} `json:"security_vulnerability"`
	} `json:"alert"`
}

func handle(in sdk.In) sdk.Result {
	sig, ok := strings.CutPrefix(in.Request.Header("X-Hub-Signature-256"), "sha256=")
	if !ok || !sdk.ValidHMACSHA256(in.String("webhookSecret"), in.Request.Body, sig) {
		return sdk.Reject("X-Hub-Signature-256 does not match the webhook secret")
	}
	var p payload
	if err := json.Unmarshal(in.Request.Body, &p); err != nil {
		return sdk.Reject("the body is not JSON")
	}
	// GitHub repository names are case-insensitive.
	if !watched(strings.ToLower(p.Repository.FullName), lower(in.Strings("repositories"))) {
		return sdk.Accept()
	}
	ev := event(in.Request.Header("X-GitHub-Event"), p, filters{
		branches: in.Strings("branches"),
		labels:   in.Strings("labels"),
		authors:  in.Strings("authors"),
	})
	if ev == nil {
		// ping, an action of no interest, or a branch, label or author not
		// watched.
		return sdk.Accept()
	}
	ev.DedupKey = cmp.Or(dedupKey(ev.Name, p), sdk.DedupKey(in.Request.Header("X-GitHub-Delivery")))
	return sdk.Accept(*ev)
}

// dedupKey names what an event is about from the signed body, which GitHub
// sends again unchanged when it redelivers: X-GitHub-Delivery is not signed,
// so a body sent again under a new one would otherwise fire again. What may
// happen twice, a run re-run or a review re-requested, is told apart by its
// attempt or the time it changed the pull request. "" when the body does not
// say.
func dedupKey(name string, p payload) string {
	repo := strings.ToLower(p.Repository.FullName)
	switch name {
	case "ci.failed", "ci.succeeded":
		r := p.WorkflowRun
		return sdk.DedupKey("run", repo, id(r.ID), id(int64(r.RunAttempt)))
	case "pr.opened":
		return sdk.DedupKey("pr", repo, id(int64(p.PullRequest.Number)), "opened")
	case "pr.review_requested":
		who := ""
		if p.RequestedReviewer != nil {
			who = p.RequestedReviewer.Login
		} else if p.RequestedTeam != nil {
			who = "team/" + p.RequestedTeam.Slug
		}
		return sdk.DedupKey("pr", repo, id(int64(p.PullRequest.Number)), "review_requested", who, p.PullRequest.UpdatedAt)
	case "pr.labeled":
		return sdk.DedupKey("pr", repo, id(int64(p.PullRequest.Number)), "labeled", p.Label.Name, p.PullRequest.UpdatedAt)
	case "issue.opened":
		return sdk.DedupKey("issue", repo, id(int64(p.Issue.Number)), "opened")
	case "release.published":
		return sdk.DedupKey("release", repo, id(p.Release.ID), "published")
	case "push":
		return sdk.DedupKey("push", repo, p.Ref, p.Before, p.After)
	default: // dependabot.alert
		return sdk.DedupKey("alert", repo, id(int64(p.Alert.Number)), p.Action, p.Alert.UpdatedAt)
	}
}

// id is a positive id as text, or "" for none.
func id(n int64) string {
	if n <= 0 {
		return ""
	}
	return strconv.FormatInt(n, 10)
}

// filters are the registration's inputs that narrow what fires.
type filters struct {
	branches, labels, authors []string
}

func event(kind string, p payload, f filters) *sdk.Out {
	repo, branches := p.Repository.FullName, f.branches
	switch {
	case kind == "workflow_run" && p.Action == "completed" && p.WorkflowRun != nil:
		r := p.WorkflowRun
		if !watched(r.HeadBranch, branches) {
			return nil
		}
		name, verb := "ci.failed", "failed"
		switch r.Conclusion {
		case "failure":
		case "timed_out":
			verb = "timed out"
		case "success":
			name, verb = "ci.succeeded", "succeeded"
		default:
			return nil
		}
		return &sdk.Out{
			Name:    name,
			Subject: sdk.Subject(fmt.Sprintf("CI %s on %s: %s", verb, r.HeadBranch, r.Name)),
			Payload: fmt.Sprintf("Workflow `%s` %s on `%s` @ %s in %s\nRun: %s\nCommit: %s (%s)",
				r.Name, verb, r.HeadBranch, short(r.HeadSHA), repo, r.HTMLURL, firstLine(r.HeadCommit.Message), r.HeadCommit.Author.Name),
			FAQ: []sdk.FAQ{
				{Q: "Which repository?", A: repo},
				{Q: "Which branch?", A: r.HeadBranch},
				{Q: "Which commit?", A: r.HeadSHA},
				{Q: "Where are the logs?", A: r.HTMLURL},
			},
		}
	case kind == "pull_request" && p.PullRequest != nil && (p.Action == "opened" || p.Action == "review_requested"):
		pr := p.PullRequest
		if !watched(pr.Base.Ref, branches) {
			return nil
		}
		name, what := "pr.opened", "opened by "+pr.User.Login
		if p.Action == "review_requested" {
			name, what = "pr.review_requested", "review requested"
			if p.RequestedReviewer != nil {
				what += " from " + p.RequestedReviewer.Login
			}
		}
		return &sdk.Out{
			Name:    name,
			Subject: sdk.Subject(fmt.Sprintf("GH P#%d: %s", pr.Number, pr.Title)),
			Payload: fmt.Sprintf("Pull request #%d %s in %s: %s\n`%s` → `%s`\n%s",
				pr.Number, what, repo, pr.Title, pr.Head.Ref, pr.Base.Ref, pr.HTMLURL),
			FAQ: []sdk.FAQ{{Q: "Which repository?", A: repo}, {Q: "Which pull request?", A: pr.HTMLURL}},
		}
	case kind == "pull_request" && p.PullRequest != nil && p.Action == "labeled":
		pr := p.PullRequest
		if !watched(pr.Base.Ref, branches) || !anyOrFold(f.labels, p.Label.Name) || !anyOrFold(f.authors, pr.User.Login) {
			return nil
		}
		return &sdk.Out{
			Name:    "pr.labeled",
			Subject: sdk.Subject(fmt.Sprintf("GH P#%d: %s", pr.Number, pr.Title)),
			Payload: fmt.Sprintf("Pull request #%d by %s labeled `%s` in %s: %s\n`%s` → `%s`\n%s",
				pr.Number, pr.User.Login, p.Label.Name, repo, pr.Title, pr.Head.Ref, pr.Base.Ref, pr.HTMLURL),
			FAQ: []sdk.FAQ{{Q: "Which repository?", A: repo}, {Q: "Which pull request?", A: pr.HTMLURL}, {Q: "Which label?", A: p.Label.Name}},
		}
	case kind == "issues" && p.Action == "opened" && p.Issue != nil:
		is := p.Issue
		return &sdk.Out{
			Name:    "issue.opened",
			Subject: sdk.Subject(fmt.Sprintf("GH I#%d: %s", is.Number, is.Title)),
			Payload: fmt.Sprintf("Issue #%d opened by %s in %s: %s\n%s", is.Number, is.User.Login, repo, is.Title, is.HTMLURL),
			FAQ:     []sdk.FAQ{{Q: "Which repository?", A: repo}, {Q: "Which issue?", A: is.HTMLURL}},
		}
	case kind == "release" && p.Action == "published" && p.Release != nil:
		rel := p.Release
		return &sdk.Out{
			Name:    "release.published",
			Subject: sdk.Subject("GitHub release " + rel.TagName),
			Payload: fmt.Sprintf("Release %s (%s) published in %s\n%s", rel.TagName, rel.Name, repo, rel.HTMLURL),
			FAQ:     []sdk.FAQ{{Q: "Which repository?", A: repo}, {Q: "Which tag?", A: rel.TagName}},
		}
	case kind == "push":
		branch, ok := strings.CutPrefix(p.Ref, "refs/heads/")
		if !ok || len(p.Commits) == 0 || !watched(branch, branches) {
			return nil
		}
		var b strings.Builder
		fmt.Fprintf(&b, "%s pushed %d commit(s) to `%s` in %s\n%s", p.Pusher.Name, len(p.Commits), branch, repo, p.Compare)
		for _, c := range p.Commits {
			fmt.Fprintf(&b, "\n- %s %s", short(c.ID), firstLine(c.Message))
		}
		return &sdk.Out{
			Name:    "push",
			Subject: sdk.Subject(fmt.Sprintf("Push to %s in %s", branch, repo)),
			Payload: b.String(),
			FAQ:     []sdk.FAQ{{Q: "Which repository?", A: repo}, {Q: "Which branch?", A: branch}},
		}
	case kind == "dependabot_alert" && p.Alert != nil && slices.Contains([]string{"created", "reopened", "auto_reopened", "reintroduced"}, p.Action):
		return dependabotAlert(repo, p)
	}
	return nil
}

// dependabotAlert is an alert that became open: fixed, dismissed, withdrawn
// and reassigned ones need no action.
func dependabotAlert(repo string, p payload) *sdk.Out {
	a, verb := p.Alert, strings.ReplaceAll(p.Action, "_", " ")
	if verb == "created" {
		verb = "opened"
	}
	pkg, adv, vuln := a.Dependency.Package, a.SecurityAdvisory, a.SecurityVulnerability
	advisory, patched := adv.GHSAID, "none yet"
	if adv.CVEID != "" {
		advisory += ", " + adv.CVEID
	}
	if vuln.FirstPatchedVersion != nil && vuln.FirstPatchedVersion.Identifier != "" {
		patched = vuln.FirstPatchedVersion.Identifier
	}
	return &sdk.Out{
		Name:    "dependabot.alert",
		Subject: sdk.Subject(fmt.Sprintf("GH D#%d: %s", a.Number, adv.Summary)),
		Payload: fmt.Sprintf("Dependabot alert #%d %s in %s: %s\nSeverity: %s\nPackage: %s (%s) in %s\nVulnerable: %s; patched in %s\nAdvisory: %s\n%s",
			a.Number, verb, repo, adv.Summary, vuln.Severity, pkg.Name, pkg.Ecosystem, a.Dependency.ManifestPath,
			vuln.VulnerableVersionRange, patched, advisory, a.HTMLURL),
		FAQ: []sdk.FAQ{
			{Q: "Which repository?", A: repo},
			{Q: "Which package?", A: pkg.Name},
			{Q: "Which advisory?", A: adv.GHSAID},
			{Q: "Where is the alert?", A: a.HTMLURL},
		},
	}
}

// watched reports whether a branch matches one of the globs; none watches
// every branch.
func watched(branch string, globs []string) bool {
	if len(globs) == 0 {
		return true
	}
	for _, g := range globs {
		if ok, _ := path.Match(g, branch); ok {
			return true
		}
	}
	return false
}

// anyOrFold reports whether s is in list, ignoring case; an empty list
// matches anything. GitHub logins and label names are case-insensitive.
func anyOrFold(list []string, s string) bool {
	return len(list) == 0 || slices.ContainsFunc(list, func(v string) bool { return strings.EqualFold(v, s) })
}

func lower(list []string) []string {
	out := make([]string, len(list))
	for i, s := range list {
		out[i] = strings.ToLower(s)
	}
	return out
}

func short(sha string) string { return sha[:min(7, len(sha))] }

func firstLine(s string) string {
	line, _, _ := strings.Cut(s, "\n")
	return line
}
