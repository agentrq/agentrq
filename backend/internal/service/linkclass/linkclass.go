// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Package linkclass tells what one link points at, as a task's Links panel
// does (classifyLink in frontend/src/composables/useTaskLinks.js): a pull or
// merge request, an issue, a run, one of this server's tasks, issues or Pano
// docs, or anywhere else; with the key the panel dedupes on and a label. The
// cases in testdata/classify.json are read by a vitest against the panel too,
// so the two cannot drift.
package linkclass

import (
	"net/url"
	"regexp"
	"strings"
	"unicode"

	"github.com/cespare/xxhash/v2"
)

// MaxURL is the longest URL stored, in bytes.
const MaxURL = 2048

// Kind is what a link points at, named as the panel's groups are.
type Kind string

const (
	KindPullRequest Kind = "pr"
	KindIssue       Kind = "issue"
	KindRun         Kind = "run"
	KindPano        Kind = "pano"
	KindTask        Kind = "task"
	KindExternal    Kind = "external"
)

// Provider is where a link points.
type Provider string

const (
	ProviderAgentRQ Provider = "agentrq"
	ProviderGitHub  Provider = "github"
	ProviderGitLab  Provider = "gitlab"
	ProviderOther   Provider = "other"
)

// Link is what one link points at. Key identifies it: `owner/repo#12`, a
// doc's id, `workspace/task`, `team/ENG-42` or the URL. ID is the task's,
// doc's or issue's identifier on this server, for those kinds.
type Link struct {
	Kind     Kind
	Provider Provider
	Key      string
	Label    string
	ID       string
}

// KeyHash is the stored identity of a link with key: xxhash64, as int64.
func KeyHash(key string) int64 {
	return int64(xxhash.Sum64String(key))
}

// IssueKey is the key of a link to a team's issue on this server: the
// team's id, base62, and the issue's identifier (ENG-42).
func IssueKey(teamID, identifier string) string {
	return teamID + "/" + identifier
}

// Valid is whether raw may be stored as a link: an absolute http or https
// URL with a host, at most MaxURL bytes.
func Valid(raw string) bool {
	if raw == "" || len(raw) > MaxURL || strings.ContainsAny(raw, " \t\r\n") {
		return false
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return false
	}
	s := strings.ToLower(u.Scheme)
	return s == "http" || s == "https"
}

var (
	githubItem  = regexp.MustCompile(`^/([^/]+)/([^/]+)/(pull|issues|actions/runs)/(\d+)(?:/|$)`)
	githubKinds = map[string]Kind{"pull": KindPullRequest, "issues": KindIssue, "actions/runs": KindRun}
	// GitLab's own `/-/` marks a project's page on any host, so a
	// self-hosted GitLab is recognised too; the namespace may hold subgroups.
	gitlabItem  = regexp.MustCompile(`^/(.+)/([^/]+)/-/(merge_requests|issues|work_items|pipelines)/(\d+)(?:/|$)`)
	gitlabKinds = map[string]Kind{"merge_requests": KindPullRequest, "issues": KindIssue, "work_items": KindIssue, "pipelines": KindRun}
	taskPaths   = []*regexp.Regexp{
		regexp.MustCompile(`^/workspaces/([^/]+)/tasks/([^/]+)/?$`),
		regexp.MustCompile(`^/tasks/[^/]+/([^/]+)/([^/]+)/?$`),
	}
	// A page under a team (`/teams/<id>/pano/<doc>`) is the same page as
	// without it.
	teamPrefix    = regexp.MustCompile(`^/teams/[^/]+/`)
	issuePath     = regexp.MustCompile(`^/teams/([^/]+)/issues/([A-Z]{3}-\d+)/?$`)
	panoPath      = regexp.MustCompile(`^/pano/([^/]+)/?$`)
	pageExtension = regexp.MustCompile(`(?i)\.(?:html?|php|aspx?|jsp)$`)
	uuid          = regexp.MustCompile(`(?i)^[\da-f]{8}(?:-[\da-f]{4}){3}-[\da-f]{12}$`)
	digits        = regexp.MustCompile(`^\d+$`)
	scheme        = regexp.MustCompile(`(?i)^https?://`)
)

// Classify tells what href, a link with text, points at; origin is this
// server's, which a relative link is resolved against. false for a link the
// panel does not list: one that is not http or https, or does not parse.
func Classify(href, text, origin string) (Link, bool) {
	u, ok := resolve(href, origin)
	if !ok {
		return Link{}, false
	}
	title := readableText(href, text)
	host := hostOf(u)
	path := u.EscapedPath()
	if path == "" {
		path = "/"
	}

	if h := strings.ToLower(u.Hostname()); h == "github.com" || h == "www.github.com" {
		if m := githubItem.FindStringSubmatch(path); m != nil {
			return Link{Kind: githubKinds[m[3]], Provider: ProviderGitHub, Key: m[1] + "/" + m[2] + "#" + m[4], Label: m[2] + "#" + m[4]}, true
		}
	}
	// GitLab writes a merge request `!12`, and an issue or pipeline `#12`.
	if m := gitlabItem.FindStringSubmatch(path); m != nil {
		kind, sigil := gitlabKinds[m[3]], "#"
		if kind == KindPullRequest {
			sigil = "!"
		}
		return Link{Kind: kind, Provider: ProviderGitLab, Key: host + "/" + m[1] + "/" + m[2] + sigil + m[4], Label: m[2] + sigil + m[4]}, true
	}

	if o, ok := resolve(origin, ""); ok && strings.ToLower(u.Scheme)+"://"+host == strings.ToLower(o.Scheme)+"://"+hostOf(o) {
		page := teamPrefix.ReplaceAllLiteralString(path, "/")
		for _, p := range taskPaths {
			if m := p.FindStringSubmatch(page); m != nil && m[2] != "new" {
				return Link{Kind: KindTask, Provider: ProviderAgentRQ, Key: m[1] + "/" + m[2], Label: or(title, m[2]), ID: m[2]}, true
			}
		}
		if m := issuePath.FindStringSubmatch(path); m != nil {
			return Link{Kind: KindIssue, Provider: ProviderAgentRQ, Key: IssueKey(m[1], m[2]), Label: or(title, m[2]), ID: m[2]}, true
		}
		if m := panoPath.FindStringSubmatch(page); m != nil && m[1] != "new" && m[1] != "chat" {
			return Link{Kind: KindPano, Provider: ProviderAgentRQ, Key: m[1], Label: or(title, m[1]), ID: m[1]}, true
		}
	}

	// The site is shown beside the name, so a title alone never hides where
	// it goes.
	site := strings.TrimPrefix(host, "www.")
	return Link{Kind: KindExternal, Provider: ProviderOther, Key: href0(u, path, host), Label: or(title, PathTitle(path), site)}, true
}

// resolve parses href against origin, as `new URL(href, origin)` does, for
// http and https only.
func resolve(href, origin string) (*url.URL, bool) {
	ref, err := url.Parse(strings.TrimSpace(href))
	if err != nil {
		return nil, false
	}
	if !ref.IsAbs() {
		base, err := url.Parse(origin)
		if err != nil || origin == "" {
			return nil, false
		}
		ref = base.ResolveReference(ref)
	}
	s := strings.ToLower(ref.Scheme)
	if (s != "http" && s != "https") || ref.Host == "" {
		return nil, false
	}
	return ref, true
}

// hostOf is u's host as a browser writes it: lowercased, without its
// scheme's default port.
func hostOf(u *url.URL) string {
	h := strings.ToLower(u.Host)
	switch s := strings.ToLower(u.Scheme); {
	case s == "https" && strings.HasSuffix(h, ":443"):
		h = strings.TrimSuffix(h, ":443")
	case s == "http" && strings.HasSuffix(h, ":80"):
		h = strings.TrimSuffix(h, ":80")
	}
	return h
}

// href0 is u written out as a browser's URL.href writes it.
func href0(u *url.URL, path, host string) string {
	var b strings.Builder
	b.WriteString(strings.ToLower(u.Scheme) + "://")
	if u.User != nil {
		b.WriteString(u.User.String() + "@")
	}
	b.WriteString(host + path)
	if u.ForceQuery || u.RawQuery != "" {
		b.WriteString("?" + u.RawQuery)
	}
	if u.Fragment != "" {
		b.WriteString("#" + u.EscapedFragment())
	}
	return b.String()
}

// readableText is link text worth showing in place of the URL: not empty,
// and not the URL again.
func readableText(href, text string) string {
	t := strings.TrimSpace(text)
	if t == "" || t == href || scheme.MatchString(t) {
		return ""
	}
	return t
}

func or(s ...string) string {
	for _, v := range s {
		if v != "" {
			return v
		}
	}
	return ""
}

// longID is a long id or hash: 12 or more letters and digits, a digit among
// them.
func longID(s string) bool {
	if len(s) < 12 {
		return false
	}
	digit := false
	for _, r := range s {
		switch {
		case r >= '0' && r <= '9':
			digit = true
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z':
		default:
			return false
		}
	}
	return digit
}

// isID is a segment that names nothing by itself: a number, a UUID, or a
// long id or hash.
func isID(s string) bool {
	return digits.MatchString(s) || uuid.MatchString(s) || longID(s)
}

func decoded(segment string) string {
	if d, err := url.PathUnescape(segment); err == nil {
		return d
	}
	return segment
}

// words is a slug in words, without the id some sites end it with.
func words(segment string) string {
	s := pageExtension.ReplaceAllString(decoded(segment), "")
	parts := strings.FieldsFunc(s, func(r rune) bool { return r == '-' || r == '_' || r == '+' || unicode.IsSpace(r) })
	if len(parts) > 1 && longID(parts[len(parts)-1]) {
		parts = parts[:len(parts)-1]
	}
	return strings.Join(parts, " ")
}

// PathTitle is a short name for a link that has no title: the last part of
// its path in words, after the part before it when the last is only an id.
// Empty for a site's root.
func PathTitle(path string) string {
	var segments []string
	for _, s := range strings.Split(path, "/") {
		if s != "" {
			segments = append(segments, s)
		}
	}
	if len(segments) == 0 {
		return ""
	}
	last := segments[len(segments)-1]
	segments = segments[:len(segments)-1]
	if !isID(last) {
		return or(words(last), decoded(last))
	}
	before := ""
	if len(segments) > 0 {
		before = words(segments[len(segments)-1])
	}
	return strings.TrimSpace(strings.Join([]string{before, last}, " "))
}
