// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Package gitsync pushes a workspace's skills and memory to a branch of a
// GitHub repository or GitLab project, as one commit, through the host's API:
// no clone, and nothing on disk.
//
// A push writes only under the Folder of the branch, so the branch can be
// anything, the repository's main branch included. Several syncs can share a
// branch: each writes its claim, Folder/syncs/<id>.json, a manifest of the
// skill folders and memory files it pushes, and deletes only a file its last
// claim covered and no other claim covers. Folder/plugin.json lists what every
// claim does.
package gitsync

import (
	"bytes"
	"context"
	"crypto/sha1"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	// Folder is the part of the branch a push writes.
	Folder = ".agentrq"
	// ManifestPath is the manifest of every sync on the branch, and
	// claimDir holds each sync's own.
	ManifestPath = Folder + "/plugin.json"
	claimDir     = Folder + "/syncs/"

	// ProviderGitHub and ProviderGitLab are the hosts a push goes to.
	ProviderGitHub = "github"
	ProviderGitLab = "gitlab"

	requestTimeout = 30 * time.Second
	// attempts is how often a push starts again when the branch moved
	// under it.
	attempts = 2
	// maxTreePages caps the pages of a GitLab tree read, 100 to a page.
	maxTreePages = 50
)

const (
	// ErrInvalidTarget is a repository or branch name a push refuses.
	ErrInvalidTarget err = "invalid repository or branch"
	// ErrNotFound is a repository the token cannot see.
	ErrNotFound err = "the repository was not found, or the connection cannot see it"
	// ErrDenied is a repository the token cannot write to.
	ErrDenied err = "the connection cannot write to this repository"
	// errEmpty is a GitHub repository with no commit yet, which its git
	// data API refuses until a first commit is made another way.
	errEmpty err = "the repository has no commits yet"
	// errMoved is a branch another push moved meanwhile.
	errMoved err = "the branch moved during the push"
)

var (
	idPattern     = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
	repoPattern   = regexp.MustCompile(`^[A-Za-z0-9_.-]+(/[A-Za-z0-9_.-]+)+$`)
	branchPattern = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_./-]*$`)
)

type (
	// Target is where a push goes. Repo is owner/name on GitHub and the
	// project's whole path on GitLab, whose Host the push is sent to.
	Target struct {
		Provider string
		Host     string
		Repo     string
		Branch   string
		Token    string
	}

	// Result is a push's commit, and whether it made one: a snapshot the
	// branch already holds makes none, and Commit is then empty.
	Result struct {
		Changed bool
		Commit  string
		URL     string
	}

	// Entry is a skill's folder or a memory's file, as a manifest lists it.
	// By names the add-on that contributed it, in a sync's claim only; empty
	// for the server's own, and in a claim pushed before add-ons named theirs
	// (see Snapshot's Own).
	Entry struct {
		ID   string `json:"id"`
		Path string `json:"path"`
		By   string `json:"by,omitempty"`
	}

	// Capabilities are a manifest's skills, in the format a skill import
	// reads, and the memories beside them.
	Capabilities struct {
		Skills []Entry `json:"skills"`
		Memory []Entry `json:"memory"`
	}

	// Manifest is a plugin.json: a sync's claim, or the branch's whole list.
	Manifest struct {
		Name         string       `json:"name"`
		Description  string       `json:"description"`
		Capabilities Capabilities `json:"capabilities"`
	}

	// Snapshot is what one sync pushes. ID names its claim, and Files maps
	// each path, under Folder, to its content; Skills and Memory are the
	// entries the claim lists, which cover every file. Contributors are the
	// add-ons that are on: an entry of the sync's last claim By one that is
	// not is carried over, listed again and its files left as they are, so
	// a branch never loses an add-on's content because the add-on is off.
	//
	// Own are the folders of the server's own content in the sync, no
	// add-on's: its owner's skills and its workspace's memory. An entry of
	// the last claim with no By outside them was pushed before add-ons named
	// theirs, and is an add-on's: Legacy's, the add-on that gives that
	// content now, whose entry it is taken to be; or, with Legacy empty, an
	// unknown add-on's, carried over as one that is off is. With Own nil,
	// every entry with no By is the server's own, as an add-on's own sync,
	// pushed only while the add-on is on, has it.
	Snapshot struct {
		ID           string
		Description  string
		Files        map[string][]byte
		Skills       []Entry
		Memory       []Entry
		Contributors []string
		Own          []string
		Legacy       string
	}

	// Service pushes snapshots.
	Service interface {
		Push(ctx context.Context, t Target, snap Snapshot, message string) (Result, error)
	}

	service struct {
		client     *http.Client
		githubAPI  string
		githubWeb  string
		gitlabBase func(host string) string
	}
)

// New is the service, talking to github.com and to whichever GitLab a
// target names.
func New() Service {
	return &service{
		client:     &http.Client{Timeout: requestTimeout},
		githubAPI:  "https://api.github.com",
		githubWeb:  "https://github.com",
		gitlabBase: func(host string) string { return "https://" + host },
	}
}

// ValidRepo reports whether repo is a repository path a push accepts.
func ValidRepo(repo string) bool {
	return len(repo) <= 255 && repoPattern.MatchString(repo) && !strings.Contains(repo, "..")
}

// ValidBranch reports whether branch is a branch name a push accepts.
func ValidBranch(branch string) bool {
	return len(branch) <= 100 && branchPattern.MatchString(branch) &&
		!strings.Contains(branch, "..") && !strings.Contains(branch, "//") &&
		!strings.HasSuffix(branch, "/") && !strings.HasSuffix(branch, ".lock") && !strings.HasSuffix(branch, ".")
}

// BlobSHA is git's id of a file holding content.
func BlobSHA(content []byte) string {
	h := sha1.New()
	fmt.Fprintf(h, "blob %d\x00", len(content))
	h.Write(content)
	return hex.EncodeToString(h.Sum(nil))
}

func (s *service) Push(ctx context.Context, t Target, snap Snapshot, message string) (Result, error) {
	if !ValidRepo(t.Repo) || !ValidBranch(t.Branch) || !idPattern.MatchString(snap.ID) {
		return Result{}, ErrInvalidTarget
	}
	for p := range snap.Files {
		switch {
		case !strings.HasPrefix(p, Folder+"/"):
			return Result{}, fmt.Errorf("%s is outside %s", p, Folder)
		case p == ManifestPath || strings.HasPrefix(p, claimDir):
			return Result{}, fmt.Errorf("%s is a manifest, which the push writes", p)
		}
	}
	push := s.pushGitHub
	switch t.Provider {
	case ProviderGitHub:
	case ProviderGitLab:
		if t.Host == "" {
			return Result{}, ErrInvalidTarget
		}
		push = s.pushGitLab
	default:
		return Result{}, ErrInvalidTarget
	}
	var err error
	for range attempts {
		var res Result
		if res, err = push(ctx, t, snap, message); !errors.Is(err, errMoved) {
			return res, err
		}
	}
	return Result{}, err
}

// plan is what a push of snap does to a branch holding have, each path under
// Folder to its blob id: the files it writes, the snapshot's and the two
// manifests, and the paths it deletes. read is a blob's content, for the
// claims.
func plan(snap Snapshot, have map[string]string, read func(sha string) ([]byte, error)) (map[string][]byte, []string, error) {
	mine := claimDir + snap.ID + ".json"
	var others, last Capabilities
	// An unreadable claim could cover anything: nothing is deleted.
	guarded := false
	paths := make([]string, 0, len(have))
	for p := range have {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	for _, p := range paths {
		if !strings.HasPrefix(p, claimDir) || p == mine {
			continue
		}
		m, err := readManifest(read, have[p])
		if err != nil {
			return nil, nil, err
		}
		if m == nil {
			guarded = true
			continue
		}
		others.Skills = append(others.Skills, m.Capabilities.Skills...)
		others.Memory = append(others.Memory, m.Capabilities.Memory...)
	}
	// Before claims, the manifest was the last push's own: this sync's last
	// claim when it names it.
	lastSHA, legacy := have[mine], false
	if lastSHA == "" {
		lastSHA, legacy = have[ManifestPath], true
	}
	if lastSHA != "" {
		m, err := readManifest(read, lastSHA)
		if err != nil {
			return nil, nil, err
		}
		if m != nil && (!legacy || m.Name == snap.ID) {
			last = m.Capabilities
		}
	}
	old := append(append([]Entry{}, last.Skills...), last.Memory...)
	// What an add-on that is off contributed last stays: listed, not deleted.
	var carried Capabilities
	carried.Skills = carriedOver(last.Skills, snap)
	carried.Memory = carriedOver(last.Memory, snap)
	kept := append(append([]Entry{}, carried.Skills...), carried.Memory...)

	files := make(map[string][]byte, len(snap.Files)+2)
	for p, c := range snap.Files {
		files[p] = c
	}
	theirs := append(append([]Entry{}, others.Skills...), others.Memory...)
	var gone []string
	for _, p := range paths {
		if _, ok := files[p]; ok || guarded || strings.HasPrefix(p, claimDir) || p == ManifestPath {
			continue
		}
		if covers(old, p) && !covers(theirs, p) && !covers(kept, p) {
			gone = append(gone, p)
		}
	}

	own := Manifest{Name: snap.ID, Description: snap.Description, Capabilities: Capabilities{
		Skills: entries(append(append([]Entry{}, snap.Skills...), carried.Skills...), nil),
		Memory: entries(append(append([]Entry{}, snap.Memory...), carried.Memory...), nil),
	}}
	files[mine] = manifestJSON(own)
	// The whole list holds what is on the branch after the push.
	final := map[string]bool{}
	for _, p := range paths {
		final[p] = true
	}
	for _, p := range gone {
		delete(final, p)
	}
	for p := range files {
		final[p] = true
	}
	all := own
	all.Capabilities = Capabilities{
		Skills: unattributed(entries(append(append([]Entry{}, own.Capabilities.Skills...), others.Skills...), final)),
		Memory: unattributed(entries(append(append([]Entry{}, own.Capabilities.Memory...), others.Memory...), final)),
	}
	files[ManifestPath] = manifestJSON(all)
	return files, gone, nil
}

// carriedOver are the entries of the last claim an add-on that is not on
// contributed, which snap does not list itself. An entry with no By outside
// snap's own folders is Legacy's, and named so from then on; with no
// Legacy, it is carried over as it is: an add-on's that cannot be named,
// whose content is kept rather than lost.
func carriedOver(last []Entry, snap Snapshot) []Entry {
	var out []Entry
	for _, e := range last {
		if covers(snap.Skills, e.Path) || covers(snap.Memory, e.Path) {
			continue
		}
		legacy := e.By == "" && snap.Own != nil && !within(snap.Own, e.Path)
		if legacy {
			e.By = snap.Legacy
		}
		if !legacy && e.By == "" || e.By != "" && slices.Contains(snap.Contributors, e.By) {
			continue
		}
		out = append(out, e)
	}
	return out
}

// within reports whether p is one of folders, or in one.
func within(folders []string, p string) bool {
	for _, f := range folders {
		if p == f || strings.HasPrefix(p, f+"/") {
			return true
		}
	}
	return false
}

// unattributed are es with no By: the branch's whole list names no
// contributor, as it read before add-ons contributed.
func unattributed(es []Entry) []Entry {
	for i := range es {
		es[i].By = ""
	}
	return es
}

// readManifest is the manifest in blob sha; nil when it is not one.
func readManifest(read func(sha string) ([]byte, error), sha string) (*Manifest, error) {
	c, err := read(sha)
	if err != nil {
		return nil, err
	}
	var m Manifest
	if json.Unmarshal(c, &m) != nil {
		return nil, nil
	}
	return &m, nil
}

// covers reports whether p is an entry's file, or in an entry's folder.
func covers(es []Entry, p string) bool {
	for _, e := range es {
		if e.Path != "" && (p == e.Path || strings.HasPrefix(p, e.Path+"/")) {
			return true
		}
	}
	return false
}

// entries are es sorted by path, each path once, and, when final is given,
// only those covering a path in it.
func entries(es []Entry, final map[string]bool) []Entry {
	out := []Entry{}
	seen := map[string]bool{}
	for _, e := range es {
		if seen[e.Path] || final != nil && !coversAny(e, final) {
			continue
		}
		seen[e.Path] = true
		out = append(out, e)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out
}

func coversAny(e Entry, paths map[string]bool) bool {
	if paths[e.Path] {
		return true
	}
	for p := range paths {
		if strings.HasPrefix(p, e.Path+"/") {
			return true
		}
	}
	return false
}

func manifestJSON(m Manifest) []byte {
	b, _ := json.MarshalIndent(m, "", "  ")
	return append(b, '\n')
}

// modified are the paths of files whose content differs from what the branch
// holds, sorted.
func modified(files map[string][]byte, have map[string]string) []string {
	var out []string
	for p, c := range files {
		if have[p] != BlobSHA(c) {
			out = append(out, p)
		}
	}
	sort.Strings(out)
	return out
}

// call sends one request and decodes a 2xx answer into out, when given; a
// *[]byte gets the answer as it is.
func (s *service) call(ctx context.Context, method, u string, header http.Header, body, out any) (int, http.Header, error) {
	var r io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return 0, nil, err
		}
		r = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, u, r)
	if err != nil {
		return 0, nil, err
	}
	for k, v := range header {
		req.Header[k] = v
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := s.client.Do(req)
	if err != nil {
		return 0, nil, fmt.Errorf("reach %s: %w", req.URL.Host, err)
	}
	defer resp.Body.Close()
	if wait, limited := rateLimit(resp, time.Now()); limited {
		return resp.StatusCode, resp.Header, &RateLimitedError{RetryAfter: wait}
	}
	if raw, ok := out.(*[]byte); ok && resp.StatusCode/100 == 2 {
		if *raw, err = io.ReadAll(io.LimitReader(resp.Body, 32<<20)); err != nil {
			return 0, nil, fmt.Errorf("%s sent an answer that could not be read: %w", req.URL.Host, err)
		}
	} else if resp.StatusCode/100 == 2 && out != nil {
		if err := json.NewDecoder(io.LimitReader(resp.Body, 32<<20)).Decode(out); err != nil {
			return 0, nil, fmt.Errorf("%s sent an answer that could not be read: %w", req.URL.Host, err)
		}
	}
	return resp.StatusCode, resp.Header, nil
}

// RateLimitedError is a host refusing requests for now, under its rate
// limit. RetryAfter is how long it asked to wait, 0 when it did not say.
type RateLimitedError struct {
	RetryAfter time.Duration
}

func (e *RateLimitedError) Error() string {
	if e.RetryAfter > 0 {
		return fmt.Sprintf("the host is rate limiting pushes; it asked to wait %s", e.RetryAfter)
	}
	return "the host is rate limiting pushes"
}

// rateLimit is how long resp asks to wait, when it is a rate limit: a 429,
// or GitHub's 403 with a Retry-After or no requests left.
func rateLimit(resp *http.Response, now time.Time) (time.Duration, bool) {
	switch {
	case resp.StatusCode == http.StatusTooManyRequests:
	case resp.StatusCode == http.StatusForbidden && (resp.Header.Get("Retry-After") != "" || resp.Header.Get("X-RateLimit-Remaining") == "0"):
	default:
		return 0, false
	}
	if s, err := strconv.Atoi(resp.Header.Get("Retry-After")); err == nil && s > 0 {
		return time.Duration(s) * time.Second, true
	}
	// GitHub's and GitLab's reset, a Unix time.
	for _, k := range []string{"X-RateLimit-Reset", "RateLimit-Reset"} {
		if at, err := strconv.ParseInt(resp.Header.Get(k), 10, 64); err == nil && at > now.Unix() {
			return time.Unix(at, 0).Sub(now), true
		}
	}
	return 0, true
}

// refused is the error for a status no step expected.
func refused(status int, step string) error {
	switch status {
	case http.StatusUnauthorized, http.StatusForbidden:
		return ErrDenied
	case http.StatusNotFound:
		return ErrNotFound
	}
	return fmt.Errorf("the host answered %d to %s", status, step)
}

// escapePath escapes each segment of a slash-separated name.
func escapePath(p string) string {
	parts := strings.Split(p, "/")
	for i, s := range parts {
		parts[i] = url.PathEscape(s)
	}
	return strings.Join(parts, "/")
}

// --- GitHub ---

func (s *service) pushGitHub(ctx context.Context, t Target, snap Snapshot, message string) (Result, error) {
	h := http.Header{
		"Accept":               {"application/vnd.github+json"},
		"Authorization":        {"Bearer " + t.Token},
		"User-Agent":           {"agentrq-git-sync"},
		"X-Github-Api-Version": {"2022-11-28"},
	}
	repo := s.githubAPI + "/repos/" + escapePath(t.Repo)
	call := func(method, p string, body, out any) (int, error) {
		status, _, err := s.call(ctx, method, repo+p, h, body, out)
		return status, err
	}

	head, exists, err := s.githubHead(call, t.Branch)
	var seeded Result
	if errors.Is(err, errEmpty) {
		if len(snap.Files) == 0 {
			return Result{}, nil
		}
		// Nothing on the branch to read: the first commit is one of the files.
		first, _, _ := plan(snap, nil, nil)
		seeded, err = s.githubSeed(call, t, first, message)
		head, exists = seeded.Commit, true
	}
	if err != nil {
		return Result{}, err
	}
	var commit struct {
		Tree struct {
			SHA string `json:"sha"`
		} `json:"tree"`
	}
	if status, err := call(http.MethodGet, "/git/commits/"+head, nil, &commit); err != nil {
		return Result{}, err
	} else if status != http.StatusOK {
		return Result{}, refused(status, "reading the branch's commit")
	}
	have, err := s.githubFolder(call, commit.Tree.SHA)
	if err != nil {
		return Result{}, err
	}
	files, gone, err := plan(snap, have, func(sha string) ([]byte, error) {
		var blob struct {
			Content string `json:"content"`
		}
		if status, err := call(http.MethodGet, "/git/blobs/"+sha, nil, &blob); err != nil {
			return nil, err
		} else if status != http.StatusOK {
			return nil, refused(status, "reading a sync's manifest")
		}
		// Content that is not base64 is no manifest, and reads as none.
		c, _ := base64.StdEncoding.DecodeString(strings.ReplaceAll(blob.Content, "\n", ""))
		return c, nil
	})
	if err != nil {
		return Result{}, err
	}
	changed := modified(files, have)
	if len(changed) == 0 && len(gone) == 0 {
		return seeded, nil
	}

	entries := make([]map[string]any, 0, len(changed)+len(gone))
	for _, p := range changed {
		e := map[string]any{"path": p, "mode": "100644", "type": "blob"}
		if c := files[p]; utf8.Valid(c) {
			e["content"] = string(c)
		} else {
			var blob struct {
				SHA string `json:"sha"`
			}
			status, err := call(http.MethodPost, "/git/blobs", map[string]string{"content": base64.StdEncoding.EncodeToString(c), "encoding": "base64"}, &blob)
			if err != nil {
				return Result{}, err
			}
			if status != http.StatusCreated {
				return Result{}, refused(status, "storing a file")
			}
			e["sha"] = blob.SHA
		}
		entries = append(entries, e)
	}
	for _, p := range gone {
		entries = append(entries, map[string]any{"path": p, "mode": "100644", "type": "blob", "sha": nil})
	}
	var tree, made struct {
		SHA string `json:"sha"`
	}
	if status, err := call(http.MethodPost, "/git/trees", map[string]any{"base_tree": commit.Tree.SHA, "tree": entries}, &tree); err != nil {
		return Result{}, err
	} else if status != http.StatusCreated {
		return Result{}, refused(status, "storing the folder")
	}
	if status, err := call(http.MethodPost, "/git/commits", map[string]any{"message": message, "tree": tree.SHA, "parents": []string{head}}, &made); err != nil {
		return Result{}, err
	} else if status != http.StatusCreated {
		return Result{}, refused(status, "making the commit")
	}

	var status int
	if exists {
		status, err = call(http.MethodPatch, "/git/refs/heads/"+escapePath(t.Branch), map[string]any{"sha": made.SHA, "force": false}, nil)
	} else {
		status, err = call(http.MethodPost, "/git/refs", map[string]any{"ref": "refs/heads/" + t.Branch, "sha": made.SHA}, nil)
	}
	switch {
	case err != nil:
		return Result{}, err
	case status == http.StatusUnprocessableEntity:
		// Not a fast-forward, or the branch was made meanwhile.
		return Result{}, errMoved
	case status/100 != 2:
		return Result{}, refused(status, "moving the branch")
	}
	return Result{Changed: true, Commit: made.SHA, URL: s.githubWeb + "/" + t.Repo + "/commit/" + made.SHA}, nil
}

type githubCall func(method, p string, body, out any) (int, error)

// githubHead is the commit a push builds on: the branch's, or, when there is
// no such branch yet, the default branch's, which the new one starts from.
func (s *service) githubHead(call githubCall, branch string) (string, bool, error) {
	var ref struct {
		Object struct {
			SHA string `json:"sha"`
		} `json:"object"`
	}
	status, err := call(http.MethodGet, "/git/ref/heads/"+escapePath(branch), nil, &ref)
	switch {
	case err != nil:
		return "", false, err
	case status == http.StatusOK:
		return ref.Object.SHA, true, nil
	case status == http.StatusConflict:
		return "", false, errEmpty
	case status != http.StatusNotFound:
		return "", false, refused(status, "reading the branch")
	}
	var repo struct {
		DefaultBranch string `json:"default_branch"`
	}
	if status, err := call(http.MethodGet, "", nil, &repo); err != nil {
		return "", false, err
	} else if status != http.StatusOK {
		return "", false, refused(status, "reading the repository")
	}
	status, err = call(http.MethodGet, "/git/ref/heads/"+escapePath(repo.DefaultBranch), nil, &ref)
	switch {
	case err != nil:
		return "", false, err
	case status == http.StatusOK:
		return ref.Object.SHA, false, nil
	case status == http.StatusNotFound || status == http.StatusConflict:
		return "", false, errEmpty
	}
	return "", false, refused(status, "reading the default branch")
}

// githubSeed makes an empty repository's first commit, on the branch, out of
// one file of the snapshot: the contents API is the one GitHub takes before
// a repository has a commit, and it writes a file a commit.
func (s *service) githubSeed(call githubCall, t Target, files map[string][]byte, message string) (Result, error) {
	paths := make([]string, 0, len(files))
	for p := range files {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	var made struct {
		Commit struct {
			SHA string `json:"sha"`
		} `json:"commit"`
	}
	body := map[string]string{"message": message, "content": base64.StdEncoding.EncodeToString(files[paths[0]]), "branch": t.Branch}
	status, err := call(http.MethodPut, "/contents/"+escapePath(paths[0]), body, &made)
	switch {
	case err != nil:
		return Result{}, err
	case status == http.StatusConflict || status == http.StatusUnprocessableEntity:
		// Another push made the first commit meanwhile.
		return Result{}, errMoved
	case status != http.StatusCreated:
		return Result{}, refused(status, "making the first commit")
	}
	return Result{Changed: true, Commit: made.Commit.SHA, URL: s.githubWeb + "/" + t.Repo + "/commit/" + made.Commit.SHA}, nil
}

// githubFolder is the files under Folder in tree, each path to its blob id.
// It reads the root without recursion and then Folder alone, so a large
// repository's tree, which GitHub would cut short, is never read whole.
func (s *service) githubFolder(call githubCall, tree string) (map[string]string, error) {
	type entries struct {
		Tree []struct {
			Path string `json:"path"`
			Type string `json:"type"`
			SHA  string `json:"sha"`
		} `json:"tree"`
		Truncated bool `json:"truncated"`
	}
	var root entries
	if status, err := call(http.MethodGet, "/git/trees/"+tree, nil, &root); err != nil {
		return nil, err
	} else if status != http.StatusOK {
		return nil, refused(status, "reading the branch's files")
	}
	have := map[string]string{}
	for _, e := range root.Tree {
		if e.Path != Folder || e.Type != "tree" {
			continue
		}
		var folder entries
		if status, err := call(http.MethodGet, "/git/trees/"+e.SHA+"?recursive=1", nil, &folder); err != nil {
			return nil, err
		} else if status != http.StatusOK {
			return nil, refused(status, "reading the branch's files")
		}
		if folder.Truncated {
			return nil, fmt.Errorf("%s on the branch holds more files than GitHub lists at once", Folder)
		}
		for _, f := range folder.Tree {
			if f.Type == "blob" {
				have[Folder+"/"+f.Path] = f.SHA
			}
		}
	}
	return have, nil
}

// --- GitLab ---

func (s *service) pushGitLab(ctx context.Context, t Target, snap Snapshot, message string) (Result, error) {
	h := http.Header{
		"Authorization": {"Bearer " + t.Token},
		"User-Agent":    {"agentrq-git-sync"},
	}
	project := s.gitlabBase(t.Host) + "/api/v4/projects/" + url.PathEscape(t.Repo)
	call := func(method, p string, body, out any) (int, http.Header, error) {
		return s.call(ctx, method, project+p, h, body, out)
	}

	ref, start := t.Branch, ""
	var branch struct {
		Commit struct {
			ID string `json:"id"`
		} `json:"commit"`
	}
	status, _, err := call(http.MethodGet, "/repository/branches/"+url.PathEscape(t.Branch), nil, &branch)
	switch {
	case err != nil:
		return Result{}, err
	case status == http.StatusNotFound:
		var p struct {
			DefaultBranch string `json:"default_branch"`
			EmptyRepo     bool   `json:"empty_repo"`
		}
		if status, _, err := call(http.MethodGet, "", nil, &p); err != nil {
			return Result{}, err
		} else if status != http.StatusOK {
			return Result{}, refused(status, "reading the project")
		}
		// An empty project has no branch to start from: the commit is its
		// first, and makes the branch.
		if !p.EmptyRepo && p.DefaultBranch != "" {
			ref, start = p.DefaultBranch, p.DefaultBranch
		}
	case status != http.StatusOK:
		return Result{}, refused(status, "reading the branch")
	}

	have := map[string]string{}
	for page := 1; page > 0; {
		if page > maxTreePages {
			return Result{}, fmt.Errorf("%s on the branch holds more files than a push reads", Folder)
		}
		var tree []struct {
			ID   string `json:"id"`
			Path string `json:"path"`
			Type string `json:"type"`
		}
		q := url.Values{"path": {Folder}, "recursive": {"true"}, "ref": {ref}, "per_page": {"100"}, "page": {strconv.Itoa(page)}}
		status, header, err := call(http.MethodGet, "/repository/tree?"+q.Encode(), nil, &tree)
		if err != nil {
			return Result{}, err
		}
		if status == http.StatusNotFound {
			// No such folder on the branch yet.
			break
		}
		if status != http.StatusOK {
			return Result{}, refused(status, "reading the branch's files")
		}
		for _, e := range tree {
			if e.Type == "blob" {
				have[e.Path] = e.ID
			}
		}
		page, _ = strconv.Atoi(header.Get("X-Next-Page"))
	}

	files, gone, err := plan(snap, have, func(sha string) ([]byte, error) {
		var c []byte
		if status, _, err := call(http.MethodGet, "/repository/blobs/"+sha+"/raw", nil, &c); err != nil {
			return nil, err
		} else if status != http.StatusOK {
			return nil, refused(status, "reading a sync's manifest")
		}
		return c, nil
	})
	if err != nil {
		return Result{}, err
	}
	changed := modified(files, have)
	if len(changed) == 0 && len(gone) == 0 {
		return Result{}, nil
	}
	actions := make([]map[string]string, 0, len(changed)+len(gone))
	for _, p := range changed {
		action := "update"
		if _, ok := have[p]; !ok {
			action = "create"
		}
		actions = append(actions, map[string]string{"action": action, "file_path": p, "encoding": "base64", "content": base64.StdEncoding.EncodeToString(files[p])})
	}
	for _, p := range gone {
		actions = append(actions, map[string]string{"action": "delete", "file_path": p})
	}
	body := map[string]any{"branch": t.Branch, "commit_message": message, "actions": actions}
	if start != "" {
		body["start_branch"] = start
	}
	var made struct {
		ID     string `json:"id"`
		WebURL string `json:"web_url"`
	}
	status, _, err = call(http.MethodPost, "/repository/commits", body, &made)
	switch {
	case err != nil:
		return Result{}, err
	case status == http.StatusBadRequest:
		// A file made or deleted by another push meanwhile, or the
		// branch made by one.
		return Result{}, errMoved
	case status != http.StatusCreated:
		return Result{}, refused(status, "making the commit")
	}
	return Result{Changed: true, Commit: made.ID, URL: made.WebURL}, nil
}
